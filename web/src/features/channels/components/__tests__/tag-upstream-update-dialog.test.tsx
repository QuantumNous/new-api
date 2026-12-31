/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { CHANNEL_STATUS } from '../../constants'
import { channelsQueryKeys } from '../../lib'
import { ChannelsProvider } from '../channels-provider'
import { TagUpstreamUpdateDialog } from '../dialogs/tag-upstream-update-dialog'

let client: QueryClient
const listKey = channelsQueryKeys.list({ tag_mode: true })

function makeChannel(overrides: {
  id: number
  name: string
  type?: number
  status?: number
  tag?: string
}) {
  return {
    id: overrides.id,
    type: overrides.type ?? 1,
    name: overrides.name,
    status: overrides.status ?? CHANNEL_STATUS.ENABLED,
    tag: overrides.tag ?? 'openai-pool',
    group: 'default',
    models: 'gpt-4o,gpt-4-0314',
    priority: 0,
    weight: 0,
    balance: 0,
    used_quota: 0,
    response_time: 0,
    test_time: 0,
    created_time: 0,
    balance_updated_time: 0,
    base_url: '',
    other: '',
    model_mapping: '',
    status_code_mapping: '',
    auto_ban: 1,
    other_info: '',
    tag_order: 0,
    setting: '',
    param_override: '',
    header_override: '',
    remark: '',
    channel_info: {
      is_multi_key: false,
      multi_key_size: 0,
      multi_key_status_list: null,
      multi_key_polling_index: 0,
      multi_key_mode: '',
    },
  }
}

function renderUpstreamDialog(onClose?: () => void) {
  function Wrapper() {
    const [open, setOpen] = useState(true)
    if (!open) return null
    return (
      <TagUpstreamUpdateDialog
        tag='openai-pool'
        onOpenChange={(next) => {
          if (!next) {
            setOpen(false)
            onClose?.()
          }
        }}
      />
    )
  }

  return render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <Wrapper />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

function mockTagChannels(items: ReturnType<typeof makeChannel>[]) {
  return vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url.startsWith('/api/channel')) {
      return {
        data: {
          success: true,
          data: {
            items,
            total: items.length,
          },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
}

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(listKey, { items: [] })
  vi.spyOn(toast, 'success').mockImplementation(() => '')
  vi.spyOn(toast, 'warning').mockImplementation(() => '')
  vi.spyOn(toast, 'error').mockImplementation(() => '')
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

test('detects supported channels, skips unsupported types, pre-selects additions, and applies directly', async () => {
  const user = userEvent.setup()
  mockTagChannels([
    makeChannel({ id: 100, name: 'oai-main-01', type: 1 }),
    makeChannel({ id: 101, name: 'oai-up-to-date', type: 1 }),
    makeChannel({ id: 102, name: 'azure-unsupported', type: 3 }),
    makeChannel({
      id: 103,
      name: 'oai-failed',
      type: 1,
      status: CHANNEL_STATUS.AUTO_DISABLED,
    }),
  ])

  const postSpy = vi
    .spyOn(api, 'post')
    .mockImplementation(async (url: string, body: unknown) => {
      const payload = body as {
        id: number
        add_models?: string[]
        remove_models?: string[]
      }
      if (url === '/api/channel/upstream_updates/detect') {
        if (payload.id === 100) {
          return {
            data: {
              success: true,
              data: {
                add_models: ['gpt-5.2', 'o4-mini'],
                remove_models: ['gpt-4-0314'],
              },
            },
          }
        }
        if (payload.id === 101) {
          return {
            data: {
              success: true,
              data: { add_models: [], remove_models: [] },
            },
          }
        }
        if (payload.id === 103) {
          return {
            data: { success: false, message: 'HTTP 504 Gateway Timeout' },
          }
        }
      }
      if (url === '/api/channel/upstream_updates/apply') {
        return {
          data: {
            success: true,
            data: {
              added_models: payload.add_models ?? [],
              removed_models: payload.remove_models ?? [],
              remaining_models: [],
              remaining_remove_models: [],
            },
          },
        }
      }
      throw new Error(`Unexpected POST ${url}`)
    })

  const invalidateSpy = vi.spyOn(client, 'invalidateQueries')
  const onClose = vi.fn()
  renderUpstreamDialog(onClose)

  const dialog = await screen.findByRole('dialog')

  // Only supported channels (100, 101, 103) are detected; Azure (102) is skipped.
  await waitFor(() => {
    expect(within(dialog).getByText('2/2')).toBeInTheDocument()
  })
  const detectIds = postSpy.mock.calls
    .filter(([url]) => url === '/api/channel/upstream_updates/detect')
    .map(([, body]) => (body as { id: number }).id)
  expect(detectIds.sort((a, b) => a - b)).toEqual([100, 101, 103])

  // Left pane shows only channel #100 with updates, 2/2 add and 0/1 remove, and Checked 3 / 4 trigger.
  expect(within(dialog).getByText('0/1')).toBeInTheDocument()
  expect(within(dialog).getByText('Checked 3 / 4')).toBeInTheDocument()

  // Switch to Remove Models tab and explicitly select gpt-4-0314.
  await user.click(
    within(dialog).getByRole('tab', { name: /Remove Models \(1\)/ })
  )
  expect(
    within(dialog).getByText(
      'Removed models will no longer be available through this channel. Select removals explicitly.'
    )
  ).toBeInTheDocument()
  await user.click(within(dialog).getByText('gpt-4-0314'))
  expect(within(dialog).getByText('1/1')).toBeInTheDocument()

  // Uncheck and re-check channel #100 on the left: remembers custom 2/2 + 1/1.
  const rowCheckbox = within(dialog).getByRole('checkbox', {
    name: 'oai-main-01',
  })
  await user.click(rowCheckbox)
  expect(within(dialog).getByText('0/2')).toBeInTheDocument()
  expect(within(dialog).getByText('0/1')).toBeInTheDocument()
  expect(
    within(dialog).getByRole('button', { name: 'Apply updates' })
  ).toBeDisabled()

  await user.click(rowCheckbox)
  expect(within(dialog).getByText('2/2')).toBeInTheDocument()
  expect(within(dialog).getByText('1/1')).toBeInTheDocument()

  // Click Apply directly (no second ConfirmDialog).
  await user.click(
    within(dialog).getByRole('button', { name: 'Apply to 1 channels' })
  )

  await waitFor(() => {
    expect(onClose).toHaveBeenCalledTimes(1)
  })
  expect(postSpy).toHaveBeenLastCalledWith(
    '/api/channel/upstream_updates/apply',
    {
      id: 100,
      add_models: ['gpt-5.2', 'o4-mini'],
      ignore_models: [],
      remove_models: ['gpt-4-0314'],
    },
    expect.objectContaining({
      skipBusinessError: true,
      skipErrorHandler: true,
    })
  )
  expect(invalidateSpy).toHaveBeenCalledWith({
    queryKey: channelsQueryKeys.lists(),
  })
  expect(toast.success).toHaveBeenCalled()
})

test('Detection details popover expands failed errors and scoped Re-detect preserves existing selections', async () => {
  const user = userEvent.setup()
  mockTagChannels([
    makeChannel({ id: 200, name: 'oai-primary', type: 1 }),
    makeChannel({ id: 201, name: 'oai-flaky', type: 1 }),
    makeChannel({ id: 202, name: 'oai-stable', type: 1 }),
    makeChannel({ id: 203, name: 'azure-skip', type: 3 }),
  ])

  let flakyAttempts = 0
  const postSpy = vi
    .spyOn(api, 'post')
    .mockImplementation(async (url: string, body: unknown) => {
      const payload = body as { id: number }
      if (url === '/api/channel/upstream_updates/detect') {
        if (payload.id === 200) {
          return {
            data: {
              success: true,
              data: {
                add_models: ['gpt-5.2', 'gpt-5.2-mini'],
                remove_models: [],
              },
            },
          }
        }
        if (payload.id === 201) {
          flakyAttempts += 1
          if (flakyAttempts === 1) {
            return { data: { success: false, message: 'HTTP 504 Timeout' } }
          }
          return {
            data: {
              success: true,
              data: { add_models: ['o4-mini'], remove_models: [] },
            },
          }
        }
        if (payload.id === 202) {
          return {
            data: {
              success: true,
              data: { add_models: [], remove_models: [] },
            },
          }
        }
      }
      throw new Error(`Unexpected POST ${url}`)
    })

  renderUpstreamDialog()
  const dialog = await screen.findByRole('dialog')
  await waitFor(() => {
    expect(within(dialog).getByText('2/2')).toBeInTheDocument()
  })

  // Uncheck one model on #200 -> 1/2 (must stay 1/2 after scoped Re-detect).
  await user.click(within(dialog).getByText('gpt-5.2-mini'))
  expect(within(dialog).getByText('1/2')).toBeInTheDocument()

  // Open Detection details popover.
  await user.click(within(dialog).getByText('Checked 3 / 4'))
  expect(await screen.findByText('Detection details')).toBeInTheDocument()
  expect(screen.getByText('oai-flaky')).toBeInTheDocument()
  expect(screen.getByText('oai-stable')).toBeInTheDocument()
  expect(screen.getByText('azure-skip')).toBeInTheDocument()

  // Expand error details inline.
  await user.click(screen.getByRole('button', { name: 'Details' }))
  expect(screen.getByText('HTTP 504 Timeout')).toBeInTheDocument()

  // Scoped Re-detect inside popover only retries 201 & 202 (not 200 or 203).
  postSpy.mockClear()
  const redetectButtons = screen.getAllByRole('button', { name: 'Re-detect' })
  const popoverRedetect = redetectButtons.at(-1)
  expect(popoverRedetect).toBeDefined()
  if (popoverRedetect) {
    await user.click(popoverRedetect)
  }

  await waitFor(() => {
    expect(within(dialog).getByText('1/1')).toBeInTheDocument()
  })
  const retriedIds = postSpy.mock.calls.map(
    ([, body]) => (body as { id: number }).id
  )
  expect(retriedIds.sort((a, b) => a - b)).toEqual([201, 202])
  // Custom selection on #200 is untouched!
  expect(within(dialog).getByText('1/2')).toBeInTheDocument()
  expect(
    within(dialog).getByRole('button', { name: 'Apply to 2 channels' })
  ).toBeEnabled()
})

test('keeps dialog open on partial apply failure and preserves failed channel selection for retry', async () => {
  const user = userEvent.setup()
  mockTagChannels([
    makeChannel({ id: 300, name: 'oai-ok', type: 1 }),
    makeChannel({ id: 301, name: 'oai-err', type: 1 }),
  ])

  vi.spyOn(api, 'post').mockImplementation(
    async (url: string, body: unknown) => {
      const payload = body as { id: number; add_models?: string[] }
      if (url === '/api/channel/upstream_updates/detect') {
        return {
          data: {
            success: true,
            data: { add_models: ['gpt-5.2'], remove_models: [] },
          },
        }
      }
      if (url === '/api/channel/upstream_updates/apply') {
        if (payload.id === 300) {
          return {
            data: {
              success: true,
              data: {
                added_models: payload.add_models ?? [],
                removed_models: [],
                remaining_models: [],
                remaining_remove_models: [],
              },
            },
          }
        }
        return {
          data: { success: false, message: 'Database write conflict' },
        }
      }
      throw new Error(`Unexpected POST ${url}`)
    }
  )

  const onClose = vi.fn()
  renderUpstreamDialog(onClose)
  const dialog = await screen.findByRole('dialog')

  await waitFor(() => {
    expect(
      within(dialog).getByRole('button', { name: 'Apply to 2 channels' })
    ).toBeEnabled()
  })

  await user.click(
    within(dialog).getByRole('button', { name: 'Apply to 2 channels' })
  )

  await waitFor(() => {
    expect(
      within(dialog).getByText('Database write conflict')
    ).toBeInTheDocument()
  })
  expect(onClose).not.toHaveBeenCalled()
  expect(toast.warning).toHaveBeenCalled()
  // Only the failed channel #301 remains selectable for retry.
  expect(
    within(dialog).getByRole('button', { name: 'Apply to 1 channels' })
  ).toBeEnabled()
})

test('handles all-unsupported tags and remove-only channels cleanly', async () => {
  const user = userEvent.setup()

  // Case 1: all unsupported
  mockTagChannels([makeChannel({ id: 400, name: 'azure-only', type: 3 })])
  const postSpy = vi.spyOn(api, 'post')
  renderUpstreamDialog()

  const dialog1 = await screen.findByRole('dialog')
  await waitFor(() => {
    expect(
      within(dialog1).getByText('No channels support upstream model detection')
    ).toBeInTheDocument()
  })
  expect(postSpy).not.toHaveBeenCalled()
  cleanup()
  vi.restoreAllMocks()

  // Case 2: remove-only channel defaults to Remove Models tab and starts unchecked
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  mockTagChannels([makeChannel({ id: 401, name: 'oai-legacy', type: 1 })])
  vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: { add_models: [], remove_models: ['gpt-4-0314', 'davinci-003'] },
    },
  })

  renderUpstreamDialog()
  const dialog2 = await screen.findByRole('dialog')
  await waitFor(() => {
    expect(within(dialog2).getByText('0/2')).toBeInTheDocument()
  })
  expect(
    within(dialog2).getByRole('button', { name: 'Apply updates' })
  ).toBeDisabled()
  // Checking the remove-only channel on the left selects all removals (2/2).
  await user.click(
    within(dialog2).getByRole('checkbox', { name: 'oai-legacy' })
  )
  expect(within(dialog2).getByText('2/2')).toBeInTheDocument()
  expect(
    within(dialog2).getByRole('button', { name: 'Apply to 1 channels' })
  ).toBeEnabled()
})

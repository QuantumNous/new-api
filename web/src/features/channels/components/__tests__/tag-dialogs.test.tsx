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
import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { channelsQueryKeys } from '../../lib'
import { CHANNEL_TYPE_ADVANCED_CUSTOM } from '../../lib/advanced-custom'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { TagMembersDialog } from '../dialogs/tag-members-dialog'
import { TagPriorityDialog } from '../dialogs/tag-priority-dialog'
import { TagRenameDialog } from '../dialogs/tag-rename-dialog'

let client: QueryClient
const listKey = channelsQueryKeys.list({ tag_mode: true })

function TagDialog(props: {
  mode: 'priority' | 'rename' | 'members'
  visible: boolean
}) {
  const { setSensitiveVisible } = useChannels()
  const [open, setOpen] = useState(true)
  useEffect(
    () => setSensitiveVisible(props.visible),
    [props.visible, setSensitiveVisible]
  )
  if (!open) return null
  if (props.mode === 'priority') {
    return (
      <TagPriorityDialog
        tag='pool'
        onOpenChange={(v) => !v && setOpen(false)}
      />
    )
  }
  if (props.mode === 'rename') {
    return (
      <TagRenameDialog tag='pool' onOpenChange={(v) => !v && setOpen(false)} />
    )
  }
  return (
    <TagMembersDialog tag='pool' onOpenChange={(v) => !v && setOpen(false)} />
  )
}

function renderDialog(
  mode: 'priority' | 'rename' | 'members',
  visible = false
) {
  render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <TagDialog mode={mode} visible={visible} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(listKey, [])
  const channel = { tag: 'pool', type: 1, status: 1, balance_updated_time: 0 }
  const items = [
    // A partial response without settings does not establish a missing route.
    {
      ...channel,
      type: CHANNEL_TYPE_ADVANCED_CUSTOM,
      id: 401,
      name: 'private-a',
    },
    { ...channel, id: 402, name: 'private-b' },
    {
      ...channel,
      id: 403,
      name: 'private-c',
      channel_info: { is_multi_key: true },
    },
    {
      ...channel,
      type: CHANNEL_TYPE_ADVANCED_CUSTOM,
      id: 404,
      name: 'private-d',
      settings: '{}',
    },
  ]
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel') {
      return { data: { success: true, data: { items, total: 1 } } }
    }
    if (url === '/api/channel/update_balance/401') {
      return { data: { success: true, balance: 42.5 } }
    }
    return { data: { success: false, message: 'private upstream error' } }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

test('priority dialog edits rows, restores single fields and rows, supports batch mode, and handles partial-failure retry and uniform fast-path', async () => {
  const user = userEvent.setup()
  const putSpy = vi.spyOn(api, 'put').mockImplementation(async (url, body) => {
    if (url === '/api/channel/tag') {
      return { data: { success: true } }
    }
    const payload = body as { id: number }
    if (payload.id === 402) {
      return { data: { success: false, message: 'upstream 504' } }
    }
    return { data: { success: true } }
  })
  const success = vi.spyOn(toast, 'success')
  const error = vi.spyOn(toast, 'error')

  renderDialog('priority', false)

  const table = await screen.findByRole('table')
  // Edit dialog displays plaintext channel names and IDs (aligned with other channel edit dialogs)
  expect(within(table).getByText('private-a')).toBeVisible()
  expect(within(table).getByText('#401')).toBeVisible()

  // Checkboxes are hidden until batch mode is turned on
  expect(within(table).queryAllByRole('checkbox')).toHaveLength(0)

  // Increment channel 401 priority (0 -> 1) and verify single-field restore button + pending changes panel
  const incButtons = await within(table).findAllByRole('button', {
    name: 'Increment',
  })
  await user.click(incButtons[0])

  const aside = screen.getByRole('complementary')
  expect(within(aside).getByText('private-a')).toBeVisible()
  // Right panel diff values are read-only (only the row restore button is interactive inside each item)
  const listItems = within(aside).getAllByRole('listitem')
  expect(listItems).toHaveLength(1)
  expect(within(listItems[0]).getAllByRole('button')).toHaveLength(1)

  // Restore via left-table single-field button
  await user.click(
    within(table).getByRole('button', { name: 'Restore Priority to 0' })
  )
  expect(within(aside).getByText('No pending changes')).toBeVisible()

  // Enter batch mode -> checkboxes appear at 0 selected, floating toolbar stays visible
  const batchBtn = screen.getByRole('button', { name: 'Batch mode' })
  await user.click(batchBtn)
  expect(batchBtn).toHaveAttribute('aria-pressed', 'true')
  const toolbar = screen.getByRole('toolbar', { name: 'Batch mode toolbar' })
  expect(toolbar).toBeVisible()

  // Select two channels (#401, #402) and apply priority=5, weight=10
  await user.click(within(table).getByRole('checkbox', { name: 'private-a' }))
  await user.click(within(table).getByRole('checkbox', { name: 'private-b' }))
  const priorityInput = within(toolbar).getByLabelText('Priority')
  const weightInput = within(toolbar).getByLabelText('Weight')
  await user.type(priorityInput, '5')
  await user.type(weightInput, '10')
  await user.click(
    within(toolbar).getByRole('button', { name: 'Apply to list' })
  )

  // Inputs and selection clear while remaining in batch mode
  expect(priorityInput).toHaveValue('')
  expect(weightInput).toHaveValue('')
  expect(batchBtn).toHaveAttribute('aria-pressed', 'true')
  expect(within(aside).getAllByRole('listitem')).toHaveLength(2)

  // Save triggers per-channel updates: #401 succeeds (draft cleared), #402 fails (draft + error kept)
  await user.click(screen.getByRole('button', { name: 'Save changes (2)' }))
  await waitFor(() =>
    expect(error).toHaveBeenCalledWith(
      'Saved 1 channels, 1 failed (unsaved drafts kept)'
    )
  )
  expect(within(aside).getAllByRole('listitem')).toHaveLength(1)
  expect(within(aside).getByText('private-b')).toBeVisible()
  expect(screen.getByText('1 failed to save')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Retry save (1)' })).toBeVisible()

  // Retry succeeds on second attempt -> dialog closes
  putSpy.mockResolvedValueOnce({ data: { success: true } })
  await user.click(screen.getByRole('button', { name: 'Retry save (1)' }))
  await waitFor(() =>
    expect(success).toHaveBeenCalledWith(
      'Priority and weight updated for 1 channels'
    )
  )
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

test('priority dialog uses editTagChannels fast-path when all channels share identical values and guards unsaved close', async () => {
  const user = userEvent.setup()
  const putSpy = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const success = vi.spyOn(toast, 'success')

  renderDialog('priority', true)
  await screen.findByRole('table')

  // Select all via batch mode floating toolbar and set uniform priority=7, weight=3
  await user.click(screen.getByRole('button', { name: 'Batch mode' }))
  const toolbar = screen.getByRole('toolbar', { name: 'Batch mode toolbar' })
  await user.click(within(toolbar).getByRole('button', { name: 'Select all' }))
  await user.type(within(toolbar).getByLabelText('Priority'), '7')
  await user.type(within(toolbar).getByLabelText('Weight'), '3')
  await user.click(
    within(toolbar).getByRole('button', { name: 'Apply to list' })
  )

  // Clicking Cancel with unsaved drafts opens discard confirmation
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(await screen.findByText('Discard unsaved changes?')).toBeVisible()
  // Dismiss confirm dialog and stay to save
  const alertDialog = screen.getByRole('alertdialog')
  await user.click(within(alertDialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )

  await user.click(screen.getByRole('button', { name: 'Save changes (4)' }))
  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith(
      '/api/channel/tag',
      { tag: 'pool', priority: 7, weight: 3 },
      expect.anything()
    )
  )
  expect(success).toHaveBeenCalledWith(
    'Priority and weight updated for 4 channels'
  )
})

test('rename tag dialog validates input, restores original name, detects merge conflicts, and submits trimmed tag', async () => {
  const user = userEvent.setup()
  // Include an additional existing tag ('other-pool', 2 channels) alongside 'pool' (4 channels)
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/channel') {
      return {
        data: {
          success: true,
          data: {
            items: [
              { tag: 'pool', type: 1, status: 1, id: 1, name: 'a' },
              { tag: 'pool', type: 1, status: 1, id: 2, name: 'b' },
              { tag: 'pool', type: 1, status: 1, id: 3, name: 'c' },
              { tag: 'pool', type: 1, status: 1, id: 4, name: 'd' },
              { tag: 'other-pool', type: 1, status: 1, id: 5, name: 'e' },
              { tag: 'other-pool', type: 1, status: 1, id: 6, name: 'f' },
            ],
            total: 2,
          },
        },
      }
    }
    return { data: { success: true } }
  })
  const putSpy = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const success = vi.spyOn(toast, 'success')

  renderDialog('rename', true)

  const input = await screen.findByLabelText('Tag Name')
  expect(input).toHaveValue('pool')
  expect(screen.getByRole('button', { name: 'Rename' })).toBeDisabled()
  expect(
    screen.queryByRole('button', { name: 'Restore original name' })
  ).not.toBeInTheDocument()

  // Clear input -> shows required validation & restore icon button
  await user.clear(input)
  expect(screen.getByText('Please enter a tag name')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Rename' })).toBeDisabled()
  const restoreBtn = screen.getByRole('button', {
    name: 'Restore original name',
  })
  await user.click(restoreBtn)
  expect(input).toHaveValue('pool')
  expect(
    screen.queryByRole('button', { name: 'Restore original name' })
  ).not.toBeInTheDocument()

  // Type an existing tag name -> shows merge warning and switches primary button to "Merge tag"
  await user.clear(input)
  await user.type(input, 'other-pool')
  expect(
    await screen.findByText(
      'This tag already exists and will be merged on save: current 4 channels will merge into "other-pool" (2 existing, 6 total).'
    )
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Merge tag' })).toBeEnabled()

  // Type a fresh tag with leading/trailing spaces -> shows trim notice and submits trimmed value
  await user.clear(input)
  await user.type(input, '  pool-v2  ')
  expect(
    screen.getByText(
      'Leading and trailing spaces will be trimmed; saving as "pool-v2".'
    )
  ).toBeVisible()
  const renameBtn = screen.getByRole('button', { name: 'Rename' })
  expect(renameBtn).toBeEnabled()
  await user.click(renameBtn)

  await waitFor(() =>
    expect(putSpy).toHaveBeenCalledWith(
      '/api/channel/tag',
      { tag: 'pool', new_tag: 'pool-v2' },
      expect.anything()
    )
  )
  expect(success).toHaveBeenCalledWith('Renamed tag "pool" to "pool-v2"')
  expect(client.getQueryState(listKey)?.isInvalidated).toBe(true)
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

test('members dialog guards last remaining member, filters changes-only and filter-hidden banner, confirms cross-tag transfer, and saves additions before removals', async () => {
  const user = userEvent.setup()
  const allChannels = [
    {
      id: 10,
      name: 'pool-a',
      tag: 'pool',
      type: 1,
      status: 1,
      group: 'default',
    },
    {
      id: 11,
      name: 'pool-b',
      tag: 'pool',
      type: 1,
      status: 1,
      group: 'default',
    },
    { id: 20, name: 'free-1', tag: null, type: 1, status: 1, group: 'default' },
    {
      id: 30,
      name: 'other-1',
      tag: 'claude-prod',
      type: 14,
      status: 1,
      group: 'vip',
    },
  ]
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/channel') {
      return {
        data: { success: true, data: { items: allChannels, total: 4 } },
      }
    }
    return { data: { success: true } }
  })
  const postSpy = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: 1 } })
  const success = vi.spyOn(toast, 'success')

  renderDialog('members', true)

  expect(await screen.findByText('pool-a')).toBeVisible()
  expect(screen.getByText('pool-b')).toBeVisible()

  // Remove pool-a -> only 1 member (pool-b) remains, so pool-b's remove button is disabled (C2 guard)
  await user.click(screen.getByRole('button', { name: 'Remove pool-a' }))
  expect(
    screen.getByRole('button', {
      name: 'A tag must keep at least 1 member. Use "Remove tag" to disband it.',
    })
  ).toBeDisabled()

  // Switch right pane to "Other tags" -> pool-a (now removed/untagged) is filtered out, other-1 is shown
  await user.click(screen.getByRole('button', { name: 'Other tags' }))
  expect(screen.queryByText('free-1')).not.toBeInTheDocument()
  expect(screen.getByText('other-1')).toBeVisible()

  // Filter left pane to "nonexistent", then add other-1 -> left filter-hidden banner appears
  const [leftSearchInput] = screen.getAllByPlaceholderText(
    'Filter by channel name or ID'
  )
  await user.type(leftSearchInput, 'zzz-nomatch')
  await user.click(screen.getByRole('button', { name: 'Add other-1' }))
  expect(
    screen.getByText('Added "other-1" (hidden by current filter)')
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Clear filter' }))
  expect(screen.getByText('other-1')).toBeVisible()

  // Toggle changes-only filter in footer -> left shows only newly added (other-1), right shows only removed (pool-a after scope reset)
  await user.click(screen.getByRole('button', { name: 'All' }))
  const changesFilterBtn = screen.getByRole('button', { name: /Added 1/ })
  await user.click(changesFilterBtn)
  expect(changesFilterBtn).toHaveAttribute('aria-pressed', 'true')
  expect(screen.queryByText('pool-b')).not.toBeInTheDocument()
  expect(screen.queryByText('free-1')).not.toBeInTheDocument()

  // Save triggers cross-tag transfer confirmation before calling API
  await user.click(screen.getByRole('button', { name: 'Save changes (2)' }))
  const confirmDialog = await screen.findByRole('alertdialog')
  expect(
    within(confirmDialog).getByText('Confirm member changes?')
  ).toBeVisible()
  expect(
    within(confirmDialog).getByText(
      '1 channel(s) will leave their current tag (claude-prod) and move to this tag on save.'
    )
  ).toBeVisible()
  await user.click(
    within(confirmDialog).getByRole('button', { name: 'Confirm save' })
  )

  // Additions execute BEFORE removals
  await waitFor(() => expect(postSpy).toHaveBeenCalledTimes(2))
  expect(postSpy.mock.calls[0]).toEqual([
    '/api/channel/batch/tag',
    { ids: [30], tag: 'pool' },
    expect.anything(),
  ])
  expect(postSpy.mock.calls[1]).toEqual([
    '/api/channel/batch/tag',
    { ids: [10], tag: null },
    expect.anything(),
  ])
  expect(success).toHaveBeenCalledWith('Tag members saved: 1 added, 1 removed')
  expect(client.getQueryState(listKey)?.isInvalidated).toBe(true)
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

test('members dialog keeps unsaved removal draft on partial failure and guards unsaved close', async () => {
  const user = userEvent.setup()
  const allChannels = [
    {
      id: 10,
      name: 'pool-a',
      tag: 'pool',
      type: 1,
      status: 1,
      group: 'default',
    },
    {
      id: 11,
      name: 'pool-b',
      tag: 'pool',
      type: 1,
      status: 1,
      group: 'default',
    },
    { id: 20, name: 'free-1', tag: null, type: 1, status: 1, group: 'default' },
  ]
  vi.mocked(api.get).mockResolvedValue({
    data: { success: true, data: { items: allChannels, total: 3 } },
  })
  const postSpy = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce({ data: { success: true, data: 1 } })
    .mockResolvedValueOnce({ data: { success: false, message: 'db locked' } })
  const error = vi.spyOn(toast, 'error')

  renderDialog('members', true)

  expect(await screen.findByText('pool-a')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Add free-1' }))
  await user.click(screen.getByRole('button', { name: 'Remove pool-a' }))

  // Reset button clears both changes
  await user.click(screen.getByRole('button', { name: 'Reset' }))
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()

  // Re-apply and test partial failure (add succeeds, remove fails)
  await user.click(screen.getByRole('button', { name: 'Add free-1' }))
  await user.click(screen.getByRole('button', { name: 'Remove pool-a' }))
  await user.click(screen.getByRole('button', { name: 'Save changes (2)' }))

  await waitFor(() =>
    expect(error).toHaveBeenCalledWith(
      'Added 1 channels, but failed to remove 1 (unsaved changes kept for retry)'
    )
  )
  // Dialog stays open with only the failed removal draft remaining (Save changes (1))
  expect(screen.getByRole('button', { name: 'Save changes (1)' })).toBeVisible()
  expect(postSpy).toHaveBeenCalledTimes(2)

  // Clicking Cancel opens discard confirmation
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  const alertDialog = await screen.findByRole('alertdialog')
  expect(
    within(alertDialog).getByText('Discard unsaved changes?')
  ).toBeVisible()
  await user.click(
    within(alertDialog).getByRole('button', { name: 'Discard changes' })
  )
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

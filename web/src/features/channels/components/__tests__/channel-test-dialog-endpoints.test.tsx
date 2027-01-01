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
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect } from 'react'
import { Toaster, toast } from 'sonner'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { TaskPluginOption } from '../../api'
import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { ChannelTestDialog } from '../dialogs/channel-test-dialog'

const originalAuth = useAuthStore.getState().auth
const pluginOptions: TaskPluginOption[] = [
  {
    key: 'relay-x',
    name: 'Relay X',
    models: ['model-a'],
    provider: true,
    relayPaths: ['/v1/responses', '/v1/messages'],
  },
]

function OpenDialog(props: { channel: Channel }) {
  const { setCurrentRow } = useChannels()
  useEffect(() => {
    setCurrentRow(props.channel)
  }, [props.channel, setCurrentRow])
  return <ChannelTestDialog open onOpenChange={() => {}} />
}

function channel(type: number, setting = '') {
  return channelSchema.parse({
    id: 9,
    name: 'Test channel',
    type,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    models: 'model-a',
    setting,
  })
}

beforeEach(() => {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/task_plugin_options') {
      return { data: { success: true, data: pluginOptions } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  vi.restoreAllMocks()
})

async function endpointOptions() {
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('combobox', { name: 'Endpoint Type' })
  )
  return within(await screen.findByRole('listbox'))
    .getAllByRole('option')
    .map((option) => option.textContent)
}

test('a plugin channel offers only the endpoints its plugin relays', async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel(61, '{"task_plugin_key":"relay-x"}')} />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  await vi.waitFor(() =>
    expect(api.get).toHaveBeenCalledWith('/api/task_plugin_options')
  )
  expect(await endpointOptions()).toEqual([
    'Auto detect (default)',
    'OpenAI Responses (/v1/responses)',
    'Anthropic (/v1/messages)',
  ])
})

test('the channel models table uses the shared panel radius', async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel(1)} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  expect(
    await screen.findByRole('region', { name: 'Channel models' })
  ).toHaveClass('rounded-xl')
})

test('a built-in channel offers every endpoint', async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel(1)} />
      </ChannelsProvider>
    </QueryClientProvider>
  )

  const options = await endpointOptions()
  expect(options).toHaveLength(9)
  expect(options).toContain('OpenAI (/v1/chat/completions)')
  expect(api.get).not.toHaveBeenCalledWith('/api/task_plugin_options')
})

test('a mixed plugin offers image generation even though it is a task protocol', async () => {
  vi.mocked(api.get).mockResolvedValue({
    data: {
      success: true,
      data: [
        {
          ...pluginOptions[0],
          task: true,
          relayPaths: ['/v1/chat/completions'],
          imageGenerationModels: ['model-a'],
        },
      ],
    },
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <OpenDialog channel={channel(61, '{"task_plugin_key":"relay-x"}')} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('switch', { name: 'Stream Mode' }))
  expect(await endpointOptions()).toEqual([
    'Auto detect (default)',
    'OpenAI (/v1/chat/completions)',
    'Image Generation (/v1/images/generations)',
  ])
  await user.click(screen.getByRole('option', { name: /Image Generation/ }))
  expect(screen.getByRole('switch', { name: 'Stream Mode' })).not.toBeChecked()
  expect(screen.getByRole('switch', { name: 'Stream Mode' })).toHaveAttribute(
    'data-disabled'
  )
})

test('an unsupported plugin task is skipped and cannot be deleted as a failed model', async () => {
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url === '/api/task_plugin_options') {
      return {
        data: {
          success: true,
          data: [{ ...pluginOptions[0], imageGenerationModels: ['model-a'] }],
        },
      }
    }
    if (url === '/api/channel/test/9') {
      return {
        data: {
          success: false,
          error_code: 'channel_test_unsupported',
          message_key:
            'Channel tests only support synchronous image generation for task endpoints',
        },
      }
    }
    throw new Error('Unexpected channel request')
  })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Toaster />
      <ChannelsProvider>
        <OpenDialog channel={channel(61, '{"task_plugin_key":"relay-x"}')} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
  await user.click(
    await screen.findByRole('button', { name: /Test all 1 models/ })
  )
  expect(await screen.findByText('Skipped')).toBeVisible()
  expect(
    screen.getByText(
      'Channel tests only support synchronous image generation for task endpoints'
    )
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /Delete failed models/ })
  ).toBeNull()
  expect(
    await screen.findByText('0 succeeded, 0 failed, 1 skipped')
  ).toBeVisible()
  expect(screen.queryByText('Batch testing models...')).toBeNull()
  await endpointOptions()
  await user.click(screen.getByRole('option', { name: /Image Generation/ }))
  expect(screen.queryByText('Skipped')).toBeNull()
  expect(screen.getByText('Not tested')).toBeVisible()
  const notice = vi.spyOn(toast, 'info')
  await user.click(screen.getByRole('button', { name: 'Test Connection' }))
  await screen.findByText('Skipped')
  expect(notice).toHaveBeenCalledWith(
    'Channel tests only support synchronous image generation for task endpoints'
  )
})

test.each([
  { configured: null, expected: 'first-model' },
  { configured: 'other-model', expected: 'other-model' },
])(
  'marks $expected as the health check model when the configured value is $configured',
  async ({ configured, expected }) => {
    const data = {
      ...channel(1),
      models: 'first-model,other-model',
      test_model: configured,
    }
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <OpenDialog channel={data} />
        </ChannelsProvider>
      </QueryClientProvider>
    )
    const row = await screen.findByRole('row', { name: new RegExp(expected) })
    expect(within(row).getByText('Test Model')).toBeVisible()
    expect(screen.getAllByText('Test Model')).toHaveLength(1)
  }
)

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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect } from 'react'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { channelSchema } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { OllamaModelsDialog } from '../dialogs/ollama-models-dialog'
import { TagBatchEditDialog } from '../dialogs/tag-batch-edit-dialog'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function ChannelDialog(props: { kind: 'tag' | 'ollama' }) {
  const { setCurrentRow, setCurrentTag } = useChannels()
  useEffect(() => {
    if (props.kind === 'tag') {
      setCurrentTag('primary')
      return
    }
    setCurrentRow(
      channelSchema.parse({
        id: 7,
        type: 4,
        name: 'local',
        key: '',
        status: 1,
        created_time: 1,
        test_time: 0,
        response_time: 0,
        balance_updated_time: 0,
      })
    )
  }, [props.kind, setCurrentRow, setCurrentTag])

  const Dialog = props.kind === 'tag' ? TagBatchEditDialog : OllamaModelsDialog
  return <Dialog open onOpenChange={() => {}} />
}

function renderDialog(kind: 'tag' | 'ollama') {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ChannelsProvider>
        <ChannelDialog kind={kind} />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

test('tag editing waits for the current models before showing the form', async () => {
  let finish!: () => void
  const pending = new Promise<void>((resolve) => {
    finish = resolve
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/tag/models') {
      await pending
      return { data: { success: true, data: 'model-one' } }
    }
    return { data: { success: true, data: [] } }
  })
  renderDialog('tag')
  expect(await screen.findByText('Loading...')).toBeVisible()
  expect(screen.queryByLabelText('Tag Name')).not.toBeInTheDocument()
  finish()
  expect(await screen.findByLabelText('Models')).toHaveValue('model-one')
  expect(screen.getByLabelText('Tag Name')).toHaveValue('primary')
  expect(screen.queryByText('Loading...')).not.toBeInTheDocument()
})

test('clearing an empty Ollama search restores the selected model', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: ['llama3'] },
  })
  renderDialog('ollama')
  const model = { name: 'Select model llama3' }
  expect(await screen.findByRole('checkbox', model)).toBeChecked()
  const search = screen.getByPlaceholderText('Search models...')
  await user.type(search, 'absent')
  expect(screen.getByText('No models found.')).toBeVisible()
  expect(screen.queryByRole('checkbox', model)).not.toBeInTheDocument()
  await user.clear(search)
  expect(screen.getByRole('checkbox', model)).toBeChecked()
  expect(screen.queryByText('No models found.')).not.toBeInTheDocument()
})

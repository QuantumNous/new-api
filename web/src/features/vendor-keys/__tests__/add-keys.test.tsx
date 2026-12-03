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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { AddKeysDialog } from '../components/add-keys-dialog'
import { VENDOR_CHANNEL_TYPE } from '../constants'
import {
  type AddKeysFormValues,
  buildAddKeysRequest,
  countUploadKeys,
  exceedsUploadLimit,
} from '../lib/add-keys'

const baseValues: AddKeysFormValues = {
  type: VENDOR_CHANNEL_TYPE.AWS,
  batch: true,
  name: 'batch',
  key: '',
  models: 'claude-opus-5',
  remark: '',
  quotaGroupId: 0,
  awsApiType: '',
  azureResource: '',
  apiVersion: '',
  vertexKeyType: 'json',
  vertexRegion: '',
}

function renderDialog() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const onAdded = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <AddKeysDialog open onOpenChange={vi.fn()} onAdded={onAdded} />
    </QueryClientProvider>
  )
  return { onAdded }
}

async function submitKeys(text: string) {
  const user = userEvent.setup()
  await user.click(screen.getByRole('switch', { name: /Batch upload/ }))
  const keyInput = screen.getByLabelText('Key')
  await user.click(keyInput)
  await user.paste(text)
  await user.click(screen.getByRole('button', { name: 'Submit' }))
}

describe('add keys request', () => {
  it('counts one key per non-empty line in batch mode', () => {
    expect(countUploadKeys({ ...baseValues, key: 'a\n\nb\n c \n' })).toBe(3)
  })

  it('refuses more than 500 keys before sending', () => {
    const key = Array.from({ length: 501 }, (_, i) => `k${i}`).join('\n')
    expect(exceedsUploadLimit({ ...baseValues, key })).toBe(true)
  })

  it('counts Vertex JSON keys by array entries', () => {
    const values: AddKeysFormValues = {
      ...baseValues,
      type: VENDOR_CHANNEL_TYPE.VERTEX,
      key: '[{"a":1},{"b":2}]',
    }
    expect(countUploadKeys(values)).toBe(2)
  })

  it('sends only the settings of the chosen type', () => {
    const request = buildAddKeysRequest({
      ...baseValues,
      type: VENDOR_CHANNEL_TYPE.AZURE,
      azureResource: 'my-res',
      awsApiType: 'mantle',
      quotaGroupId: 4,
    })
    expect(request.mode).toBe('batch')
    expect(request.channel.quota_group_id).toBe(4)
    expect(JSON.parse(request.channel.settings ?? '{}')).toEqual({
      azure_resource: 'my-res',
    })
  })
})

describe('add keys dialog', () => {
  beforeEach(() => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: [] },
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('prefills the models that the gateway pool candidates request', () => {
    renderDialog()

    expect(screen.getByLabelText('Models')).toHaveValue(
      'claude-opus-5-5,claude-sonnet-5-5'
    )
  })

  it('shows the created count and every rejected key with its reason', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          ids: [11],
          rejected: [
            { input_index: 1, reason: 'invalid_format' },
            { input_index: 2, reason: 'quota_group_mismatch' },
          ],
        },
      },
    })
    const { onAdded } = renderDialog()

    await submitKeys('AK1|SK1|us-east-1\nbad\nAK3|SK3|eu-west-1')

    const result = await screen.findByTestId('add-keys-result')
    expect(within(result).getByText('1 added, 2 rejected')).toBeInTheDocument()
    expect(within(result).getByText('(invalid_format)')).toBeInTheDocument()
    expect(
      within(result).getByText('(quota_group_mismatch)')
    ).toBeInTheDocument()
    expect(within(result).getByText(/Entry #2/)).toBeInTheDocument()
    expect(within(result).getByText(/Entry #3/)).toBeInTheDocument()
    expect(onAdded).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith(
      '/api/channel/',
      expect.objectContaining({ mode: 'batch' })
    )
  })

  it('shows the reasons when every key was rejected', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message: 'no key was added; see data.rejected',
        data: {
          ids: [],
          rejected: [{ input_index: 0, reason: 'credential_unavailable' }],
        },
      },
    })
    const { onAdded } = renderDialog()

    await submitKeys('AK1|SK1|us-east-1')

    const result = await screen.findByTestId('add-keys-result')
    expect(within(result).getByText('0 added, 1 rejected')).toBeInTheDocument()
    expect(
      within(result).getByText('(credential_unavailable)')
    ).toBeInTheDocument()
    expect(onAdded).not.toHaveBeenCalled()
  })

  it('clears the key text after it was sent', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { ids: [1], rejected: [] } },
    })
    renderDialog()

    await submitKeys('AK1|SK1|us-east-1')

    await screen.findByTestId('add-keys-result')
    expect(screen.getByLabelText('Key')).toHaveValue('')
  })
})

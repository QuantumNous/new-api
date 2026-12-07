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
import { render, screen, waitFor, within } from '@testing-library/react'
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
  invalidAzureBaseUrl,
  missingAzureTarget,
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
  azureBaseUrl: '',
  apiVersion: '',
  vertexKeyType: 'json',
  vertexRegion: '',
}

/**
 * `/api/status` as the dialogs read it: the Azure APIM switch on or off, both
 * in the cached snapshot (first render) and in the response.
 */
function mockStatus(apimEnabled: boolean) {
  const status = { vendor_azure_apim_enabled: apimEnabled }
  window.localStorage.setItem('status', JSON.stringify(status))
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => ({
    data: { success: true, data: url === '/api/status' ? status : [] },
  }))
}

function renderDialog() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const onAdded = vi.fn()
  const onLocate = vi.fn()
  const onOpenChange = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <AddKeysDialog
        open
        onOpenChange={onOpenChange}
        onAdded={onAdded}
        onLocate={onLocate}
      />
    </QueryClientProvider>
  )
  return { onAdded, onLocate, onOpenChange }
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
    expect(request.channel).not.toHaveProperty('base_url')
  })

  const APIM_URL = 'https://my-apim.azure-api.net/cloud/v1/messages'

  it('sends the trimmed Base URL of an Azure key and no resource name', () => {
    const request = buildAddKeysRequest({
      ...baseValues,
      type: VENDOR_CHANNEL_TYPE.AZURE,
      azureBaseUrl: `  ${APIM_URL}/  `,
      azureResource: 'ignored',
      apiVersion: '2024-10-21',
    })
    expect(request.channel.base_url).toBe(APIM_URL)
    expect(JSON.parse(request.channel.settings ?? '{}')).toEqual({
      api_version: '2024-10-21',
    })
  })

  it('checks the Base URL against the one supported format', () => {
    const azure = { ...baseValues, type: VENDOR_CHANNEL_TYPE.AZURE }
    for (const ok of [
      APIM_URL,
      `${APIM_URL}/`,
      ' https://a1.azure-api.net/cloud/v1/messages ',
    ]) {
      expect(invalidAzureBaseUrl({ ...azure, azureBaseUrl: ok })).toBe(false)
    }
    for (const bad of [
      'http://my-apim.azure-api.net/cloud/v1/messages',
      'https://My-Apim.azure-api.net/cloud/v1/messages',
      'https://a.azure-api.net/cloud/v1/messages',
      'https://-ab.azure-api.net/cloud/v1/messages',
      'https://my-apim.azure-api.net/openai/v1/messages',
      `${APIM_URL}//`,
      `${APIM_URL}?x=1`,
      'https://evil.com/my-apim.azure-api.net/cloud/v1/messages',
    ]) {
      expect(invalidAzureBaseUrl({ ...azure, azureBaseUrl: bad })).toBe(true)
    }
  })

  it('needs a Base URL or a resource name only for Azure', () => {
    const azure = { ...baseValues, type: VENDOR_CHANNEL_TYPE.AZURE }
    expect(missingAzureTarget(azure)).toBe(true)
    expect(missingAzureTarget({ ...azure, azureResource: 'r' })).toBe(false)
    expect(missingAzureTarget({ ...azure, azureBaseUrl: APIM_URL })).toBe(false)
    expect(missingAzureTarget(baseValues)).toBe(false)
  })

  it('never sends base_url for a type other than Azure', () => {
    for (const type of [
      VENDOR_CHANNEL_TYPE.AWS,
      VENDOR_CHANNEL_TYPE.ANTHROPIC,
      VENDOR_CHANNEL_TYPE.VERTEX,
    ]) {
      const request = buildAddKeysRequest({
        ...baseValues,
        type,
        azureBaseUrl: APIM_URL,
      })
      expect(request.channel).not.toHaveProperty('base_url')
      expect(
        invalidAzureBaseUrl({ ...baseValues, type, azureBaseUrl: 'x' })
      ).toBe(false)
    }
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

    expect(screen.getByText('claude-opus-5-5')).toBeInTheDocument()
    expect(screen.getByText('claude-sonnet-5-5')).toBeInTheDocument()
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

  it('names the existing key of a duplicate and shows it in the list', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message: 'no key was added; see data.rejected',
        data: {
          ids: [],
          rejected: [
            {
              input_index: 0,
              reason: 'credential_unavailable',
              existing_channel_id: 2301,
              existing_name: 'first-upload',
            },
            { input_index: 1, reason: 'invalid_format' },
          ],
        },
      },
    })
    const { onLocate, onOpenChange } = renderDialog()

    await submitKeys('AK1|SK1|us-east-1')

    const result = await screen.findByTestId('add-keys-result')
    const existing = within(result).getAllByTestId('add-keys-existing')
    expect(existing).toHaveLength(1)
    expect(existing[0]).toHaveTextContent(
      'Existing key: first-upload (ID 2301)'
    )

    await userEvent
      .setup()
      .click(within(existing[0]).getByRole('button', { name: 'Show in list' }))
    expect(onLocate).toHaveBeenCalledWith(2301)
    expect(onOpenChange).toHaveBeenCalledWith(false)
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

describe('add keys dialog, Azure', () => {
  const APIM_URL = 'https://my-apim.azure-api.net/cloud/v1/messages'

  beforeEach(() => {
    mockStatus(true)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    window.localStorage.clear()
  })

  it('has no Base URL field when Azure APIM is off and still takes a resource name', async () => {
    vi.restoreAllMocks()
    mockStatus(false)
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    expect(screen.queryByLabelText('Base URL')).not.toBeInTheDocument()
    expect(screen.queryByText(/Azure APIM/)).not.toBeInTheDocument()
    const resource = screen.getByLabelText('Azure resource name')
    expect(resource).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Submit' })).toBeDisabled()

    await user.type(resource, 'my-res')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    const channel = sentChannel(post)
    expect(channel).not.toHaveProperty('base_url')
    expect(JSON.parse(channel.settings as string)).toEqual({
      azure_resource: 'my-res',
    })
  })

  it('has no Base URL field when the status does not say (old backend)', async () => {
    vi.restoreAllMocks()
    window.localStorage.clear()
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: [] },
    })
    renderDialog()
    await chooseAzureWithKey()

    expect(screen.queryByLabelText('Base URL')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Azure resource name')).toBeEnabled()
  })

  async function chooseAzureWithKey() {
    const user = userEvent.setup()
    await user.selectOptions(
      screen.getByLabelText('Type'),
      String(VENDOR_CHANNEL_TYPE.AZURE)
    )
    await user.click(screen.getByLabelText('Key'))
    await user.paste('azure-key-1')
    return user
  }

  function mockPost() {
    return vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { id: 5, ids: [5] } },
    })
  }

  function sentChannel(post: ReturnType<typeof mockPost>) {
    expect(post).toHaveBeenCalledTimes(1)
    const body = post.mock.calls[0][1] as { channel: Record<string, unknown> }
    return body.channel
  }

  it.each([
    'My-Res',
    'my-res.services.ai.azure.com',
    'https://my-res.services.ai.azure.com',
    'my_res',
    '-my-res',
    'a',
  ])('refuses the resource name %j before it is sent', async (name) => {
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    const resource = screen.getByLabelText('Azure resource name')
    await user.click(resource)
    await user.paste(name)

    expect(resource).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByText(/Enter only the resource name/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Submit' })).toBeDisabled()
    expect(post).not.toHaveBeenCalled()
  })

  it('takes a resource name of lower-case letters, digits and hyphens', async () => {
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    const resource = screen.getByLabelText('Azure resource name')
    await user.click(resource)
    await user.paste('  my-res-01  ')

    expect(resource).toHaveAttribute('aria-invalid', 'false')
    expect(screen.queryByText(/Enter only the resource name/)).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    expect(JSON.parse(sentChannel(post).settings as string)).toEqual({
      azure_resource: 'my-res-01',
    })
  })

  it('sends a valid Base URL and no resource name', async () => {
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    await user.type(screen.getByLabelText('Base URL'), `${APIM_URL}/`)
    expect(screen.getByLabelText('Azure resource name')).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    const channel = sentChannel(post)
    expect(channel.base_url).toBe(APIM_URL)
    expect(channel.type).toBe(VENDOR_CHANNEL_TYPE.AZURE)
    expect(channel).not.toHaveProperty('settings')
  })

  it('shows an error and blocks submit for an invalid Base URL', async () => {
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    const input = screen.getByLabelText('Base URL')
    await user.type(input, 'https://my-apim.openai.azure.com/cloud/v1/messages')

    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('alert')).toHaveTextContent(
      'The Base URL must have this format: https://<name>.azure-api.net/cloud/v1/messages'
    )
    const submit = screen.getByRole('button', { name: 'Submit' })
    expect(submit).toBeDisabled()
    await user.click(submit)
    expect(post).not.toHaveBeenCalled()
  })

  it('blocks submit when neither a Base URL nor a resource name is given', async () => {
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    const submit = screen.getByRole('button', { name: 'Submit' })
    expect(submit).toBeDisabled()
    await user.click(submit)
    expect(post).not.toHaveBeenCalled()
  })

  it('treats a Base URL of only blanks and a slash as no address', async () => {
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    const baseUrl = screen.getByLabelText('Base URL')
    await user.type(baseUrl, ' / ')
    expect(baseUrl).toHaveAttribute('aria-invalid', 'false')
    expect(screen.queryByText(/must have this format/)).not.toBeInTheDocument()
    const resource = screen.getByLabelText('Azure resource name')
    expect(resource).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Submit' })).toBeDisabled()

    await user.type(resource, 'my-res')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    const channel = sentChannel(post)
    expect(channel).not.toHaveProperty('base_url')
    expect(JSON.parse(channel.settings as string)).toEqual({
      azure_resource: 'my-res',
    })
  })

  it('keeps the resource name flow and sends no base_url', async () => {
    const post = mockPost()
    renderDialog()
    const user = await chooseAzureWithKey()

    await user.type(screen.getByLabelText('Azure resource name'), 'my-res')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    const channel = sentChannel(post)
    expect(channel).not.toHaveProperty('base_url')
    expect(JSON.parse(channel.settings as string)).toEqual({
      azure_resource: 'my-res',
    })
  })

  it('sends no base_url for a non-Azure key', async () => {
    const post = mockPost()
    renderDialog()
    const user = userEvent.setup()

    expect(screen.queryByLabelText('Base URL')).not.toBeInTheDocument()
    await user.click(screen.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    expect(sentChannel(post)).not.toHaveProperty('base_url')
  })
})

describe('add keys dialog, Vercel', () => {
  beforeEach(() => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: [] },
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('does not offer Vercel AI Gateway while the type is held back', () => {
    renderDialog()

    expect(screen.getByRole('option', { name: 'AWS Bedrock' })).toBeVisible()
    expect(
      screen.queryByRole('option', { name: 'Vercel AI Gateway' })
    ).not.toBeInTheDocument()
    // The type is still known, for keys that already exist.
    expect(VENDOR_CHANNEL_TYPE.VERCEL).toBe(1001)
  })

  it('does not offer OpenRouter to a vendor', () => {
    renderDialog()

    expect(
      screen.queryByRole('option', { name: 'OpenRouter' })
    ).not.toBeInTheDocument()
    expect(VENDOR_CHANNEL_TYPE.OPENROUTER).toBe(20)
  })

  it('offers a vendor no supplier, and sends no proxy when none is entered', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { id: 5, ids: [5] } },
    })
    renderDialog()
    const user = userEvent.setup()

    expect(screen.queryByLabelText('Supplier')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Egress proxy URL')).toHaveValue('')
    await user.click(screen.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    const body = post.mock.calls[0][1] as { channel: Record<string, unknown> }
    expect(body.channel).not.toHaveProperty('egress')
    expect(body.channel).not.toHaveProperty('supplier_id')
  })

  it('lets a vendor enter an egress proxy URL, masked, and clears it once sent', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { id: 5, ids: [5] } },
    })
    renderDialog()
    const user = userEvent.setup()

    const egress = screen.getByLabelText('Egress proxy URL')
    expect(egress).toHaveAttribute('type', 'password')
    await user.click(egress)
    await user.paste(' socks5://user:password@proxy.example:1080 ')
    await user.click(screen.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    await user.click(screen.getByRole('button', { name: 'Submit' }))

    const body = post.mock.calls[0][1] as { channel: Record<string, unknown> }
    expect(body.channel.egress).toBe(
      'socks5://user:password@proxy.example:1080'
    )
    await waitFor(() =>
      expect(screen.getByLabelText('Egress proxy URL')).toHaveValue('')
    )
  })

  it('blocks an egress proxy URL the backend would refuse', async () => {
    const post = vi.spyOn(api, 'post')
    renderDialog()
    const user = userEvent.setup()
    await user.click(screen.getByLabelText('Key'))
    await user.paste('AK1|SK1|us-east-1')
    const egress = screen.getByLabelText('Egress proxy URL')
    for (const bad of [
      'proxy.example:8080',
      '1.2.3.4:8080:user:password',
      'ftp://proxy.example',
      'http://proxy.example:8080/path',
    ]) {
      await user.clear(egress)
      await user.click(egress)
      await user.paste(bad)
      expect(egress).toHaveAttribute('aria-invalid', 'true')
      expect(screen.getByRole('button', { name: 'Submit' })).toBeDisabled()
    }
    expect(post).not.toHaveBeenCalled()
  })
})

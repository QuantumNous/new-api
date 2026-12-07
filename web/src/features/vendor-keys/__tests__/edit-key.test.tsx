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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { EditKeyDialog } from '../components/edit-key-dialog'
import type { VendorKey } from '../types'
import { vendorKey } from './fixtures'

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

function renderEdit(overrides: Partial<VendorKey> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const onSaved = vi.fn()
  render(
    <QueryClientProvider client={client}>
      <EditKeyDialog
        vendorKey={vendorKey({
          id: 9,
          name: 'edit-me',
          tpm_limit: 1000,
          ...overrides,
        })}
        onOpenChange={vi.fn()}
        onSaved={onSaved}
      />
    </QueryClientProvider>
  )
  return { onSaved }
}

describe('edit key dialog', () => {
  beforeEach(() => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: [] },
    })
  })

  it('has no key or type input and says how to replace a key', () => {
    renderEdit()
    expect(screen.queryByLabelText(/^Key$/)).not.toBeInTheDocument()
    expect(screen.queryByLabelText(/^Type$/)).not.toBeInTheDocument()
    expect(document.querySelector('textarea')).toBeNull()
    expect(
      screen.getByText(/remove it and upload the new one/)
    ).toBeInTheDocument()
  })

  it('sends only the fields a vendor may change', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: {} } })
    const { onSaved } = renderEdit()
    const user = userEvent.setup()

    const tpm = screen.getByLabelText('TPM limit')
    await user.clear(tpm)
    await user.type(tpm, '2000')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(put).toHaveBeenCalledTimes(1)
    const body = put.mock.calls[0][1] as Record<string, unknown>
    expect(body).toMatchObject({ id: 9, name: 'edit-me', tpm_limit: 2000 })
    expect(Object.keys(body).sort()).toEqual(
      [
        'daily_usd_limit',
        'id',
        'models',
        'name',
        'quota_group_id',
        'remark',
        'rpm_limit',
        'tag',
        'tpm_limit',
        'tpm_start',
      ].sort()
    )
    expect(onSaved).toHaveBeenCalledTimes(1)
  })

  describe('Base URL', () => {
    const baseUrl = 'https://my-apim.azure-api.net/cloud/v1/messages'
    const otherUrl = 'https://other-apim.azure-api.net/cloud/v1/messages'
    const apimKey = { type: 3, cloud_type: 'azure', base_url: baseUrl }

    function mockPut() {
      return vi
        .spyOn(api, 'put')
        .mockResolvedValue({ data: { success: true, data: {} } })
    }

    beforeEach(() => {
      vi.restoreAllMocks()
      mockStatus(true)
    })

    afterEach(() => {
      window.localStorage.clear()
    })

    it('shows the address read only and never sends it when Azure APIM is off', async () => {
      vi.restoreAllMocks()
      mockStatus(false)
      const put = mockPut()
      renderEdit(apimKey)
      const user = userEvent.setup()

      const input = screen.getByLabelText('Base URL')
      expect(input).toHaveValue(baseUrl)
      expect(input).toHaveAttribute('readonly')
      expect(input).toHaveAttribute('aria-invalid', 'false')
      expect(screen.getByText(/no longer accepted/)).toBeInTheDocument()
      expect(
        screen.queryByText(/After the address changes/)
      ).not.toBeInTheDocument()
      await user.type(input, 'x')
      expect(input).toHaveValue(baseUrl)

      const name = screen.getByLabelText('Name')
      await user.clear(name)
      await user.type(name, 'renamed')
      await user.click(screen.getByRole('button', { name: 'Save' }))

      expect(put).toHaveBeenCalledTimes(1)
      expect(put.mock.calls[0][1]).toMatchObject({ id: 9, name: 'renamed' })
      expect(put.mock.calls[0][1]).not.toHaveProperty('base_url')
    })

    it('sends the new normalized base_url when it changed', async () => {
      const put = mockPut()
      renderEdit(apimKey)
      const user = userEvent.setup()

      const input = screen.getByLabelText('Base URL')
      expect(input).toHaveValue(baseUrl)
      expect(input).not.toHaveAttribute('readonly')
      expect(screen.getByText(/After the address changes/)).toBeInTheDocument()
      await user.clear(input)
      await user.type(input, ` ${otherUrl}/ `)
      await user.click(screen.getByRole('button', { name: 'Save' }))

      expect(put).toHaveBeenCalledTimes(1)
      expect(put.mock.calls[0][1]).toMatchObject({ id: 9, base_url: otherUrl })
    })

    it('sends no base_url when it did not change', async () => {
      const put = mockPut()
      renderEdit(apimKey)
      const user = userEvent.setup()

      // Only a trailing '/' added: the same address once normalized.
      await user.type(screen.getByLabelText('Base URL'), '/')
      await user.click(screen.getByRole('button', { name: 'Save' }))

      expect(put).toHaveBeenCalledTimes(1)
      expect(put.mock.calls[0][1]).not.toHaveProperty('base_url')
    })

    it.each([
      [
        'an invalid address',
        'https://my-apim.openai.azure.com/cloud/v1/messages',
      ],
      ['an empty value', ''],
      ['only a slash', ' / '],
    ])('blocks saving %s', async (_label, text) => {
      const put = mockPut()
      renderEdit(apimKey)
      const user = userEvent.setup()

      const input = screen.getByLabelText('Base URL')
      await user.clear(input)
      if (text) await user.type(input, text)

      expect(input).toHaveAttribute('aria-invalid', 'true')
      expect(screen.getByText(/must have this format/)).toHaveTextContent(
        'The Base URL must have this format: https://<name>.azure-api.net/cloud/v1/messages'
      )
      const save = screen.getByRole('button', { name: 'Save' })
      expect(save).toBeDisabled()
      await user.click(save)
      expect(put).not.toHaveBeenCalled()
    })

    it.each([
      [
        'a resource-name Azure key',
        { type: 3, cloud_type: 'azure', base_url: '' },
      ],
      ['a non-Azure key', {}],
    ])(
      'has no Base URL input for %s and sends none',
      async (_label, overrides) => {
        const put = mockPut()
        renderEdit(overrides)
        const user = userEvent.setup()

        expect(screen.queryByLabelText('Base URL')).not.toBeInTheDocument()
        await user.click(screen.getByRole('button', { name: 'Save' }))

        expect(put).toHaveBeenCalledTimes(1)
        expect(put.mock.calls[0][1]).not.toHaveProperty('base_url')
      }
    )
  })

  it('shows the host of the stored proxy and keeps it when left empty', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: {} } })
    renderEdit({ has_egress: true, egress_host: 'http://proxy.example:8080' })
    const user = userEvent.setup()

    const egress = screen.getByLabelText('Egress proxy URL')
    expect(egress).toHaveAttribute('type', 'password')
    expect(egress).toHaveValue('')
    expect(screen.getByText('http://proxy.example:8080')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(put).toHaveBeenCalledTimes(1)
    expect(put.mock.calls[0][1]).not.toHaveProperty('egress')
  })

  it('sends a new proxy, and an empty one to remove it', async () => {
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: {} } })
    renderEdit({ has_egress: true, egress_host: 'http://proxy.example:8080' })
    const user = userEvent.setup()

    await user.click(screen.getByLabelText('Egress proxy URL'))
    await user.paste('socks5://user:password@proxy-b.example:1080')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(put.mock.calls[0][1]).toMatchObject({
      id: 9,
      egress: 'socks5://user:password@proxy-b.example:1080',
    })

    await user.click(
      screen.getByRole('checkbox', {
        name: 'Remove the egress proxy of this key',
      })
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(put.mock.calls[1][1]).toMatchObject({ id: 9, egress: '' })
  })

  it('blocks an invalid proxy URL and offers no removal for a key without one', async () => {
    const put = vi.spyOn(api, 'put')
    renderEdit()
    const user = userEvent.setup()

    expect(screen.getByText(/No egress proxy of its own\./)).toBeInTheDocument()
    expect(
      screen.queryByRole('checkbox', {
        name: 'Remove the egress proxy of this key',
      })
    ).not.toBeInTheDocument()
    const egress = screen.getByLabelText('Egress proxy URL')
    await user.click(egress)
    await user.paste('proxy.example:8080')
    expect(egress).toHaveAttribute('aria-invalid', 'true')
    expect(egress).toHaveAccessibleDescription(/Enter an http, https/)
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(put).not.toHaveBeenCalled()
  })

  it('blocks saving a negative limit', async () => {
    renderEdit()
    const user = userEvent.setup()
    const rpm = screen.getByLabelText('RPM limit')
    await user.clear(rpm)
    await user.type(rpm, '-1')
    expect(rpm).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })
})

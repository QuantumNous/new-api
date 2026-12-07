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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import dayjs from 'dayjs'
import { describe, expect, it, vi } from 'vitest'

import { VendorKeysTable } from '../components/vendor-keys-table'
import type { VendorKey } from '../types'
import { vendorKey } from './fixtures'

function renderTable(keys: VendorKey[], overrides = {}) {
  const props = {
    keys,
    selectedIds: new Set<number>(),
    onSelectedIdsChange: vi.fn(),
    onToggleStatus: vi.fn(),
    onEdit: vi.fn(),
    onRemove: vi.fn(),
    ...overrides,
  }
  render(<VendorKeysTable {...props} />)
  return props
}

function rowOf(name: string): HTMLElement {
  const row = screen.getByText(name).closest('tr')
  if (!row) throw new Error(`no row for ${name}`)
  return row
}

describe('vendor keys table', () => {
  it('shows where a key leaves from: its proxy host, a warning, or the default', () => {
    renderTable([
      vendorKey({
        id: 1,
        name: 'own',
        has_egress: true,
        egress_host: 'http://proxy.example:8080',
      }),
      vendorKey({ id: 2, name: 'default' }),
      vendorKey({ id: 3, name: 'broken', has_egress: true }),
    ])
    expect(
      screen.getByRole('columnheader', { name: 'Egress' })
    ).toBeInTheDocument()
    expect(
      within(rowOf('own')).getByText('http://proxy.example:8080')
    ).toBeInTheDocument()
    expect(
      within(rowOf('default')).queryByText('No egress proxy')
    ).not.toBeInTheDocument()
    expect(
      within(rowOf('broken')).getByText('Egress proxy unreadable')
    ).toBeInTheDocument()
  })

  it('shows an empty pool status as pending', () => {
    renderTable([vendorKey({ name: 'fresh', pool_status: '' })])
    expect(
      within(rowOf('fresh')).getByText('Pending', { selector: 'span' })
    ).toBeInTheDocument()
  })

  it('shows a switched off key as disabled, keeping the gateway status on hover', () => {
    renderTable([
      vendorKey({ id: 1, name: 'off', status: 2, pool_status: 'active' }),
      vendorKey({ id: 2, name: 'gone', status: 2, pool_status: 'removed' }),
    ])
    const off = rowOf('off')
    expect(off.querySelector('[data-pool-status]')).toHaveAttribute(
      'data-pool-status',
      'disabled'
    )
    expect(within(off).getByText(/Gateway status/)).toBeInTheDocument()
    expect(rowOf('gone').querySelector('[data-pool-status]')).toHaveAttribute(
      'data-pool-status',
      'removed'
    )
  })

  it('shows each pool status with its own badge', () => {
    renderTable([
      vendorKey({ id: 1, name: 'a', pool_status: 'active' }),
      vendorKey({ id: 2, name: 'd', pool_status: 'dead', pool_reason: 'auth' }),
    ])
    const active = rowOf('a').querySelector('[data-pool-status]')
    const dead = rowOf('d').querySelector('[data-pool-status]')
    expect(active).toHaveAttribute('data-pool-status', 'active')
    expect(dead).toHaveAttribute('data-pool-status', 'dead')
    expect(within(rowOf('d')).getByText('auth')).toBeInTheDocument()
  })

  it('shows the reason and end time of a cooling key', () => {
    renderTable([
      vendorKey({
        name: 'hot',
        pool_status: 'cooling',
        pool_reason: 'rate_limited',
        cooling_until: 1_700_000_600,
      }),
    ])
    const row = rowOf('hot')
    expect(row.querySelector('[data-pool-status]')).toHaveAttribute(
      'data-pool-status',
      'cooling'
    )
    expect(within(row).getByText(/rate_limited/)).toBeInTheDocument()
    expect(within(row).getByText(/^Until /)).toBeInTheDocument()
  })

  it('toggles a key off through its status switch', async () => {
    const props = renderTable([vendorKey({ id: 5, name: 'on', status: 1 })])
    await userEvent.click(screen.getByRole('switch', { name: 'Enable on' }))
    expect(props.onToggleStatus).toHaveBeenCalledWith(
      expect.objectContaining({ id: 5 }),
      false
    )
  })

  it('disables editing, removing and toggling of a removed key', () => {
    renderTable([vendorKey({ name: 'gone', pool_status: 'removed' })])
    expect(screen.getByRole('switch', { name: 'Enable gone' })).toHaveAttribute(
      'aria-disabled',
      'true'
    )
    expect(screen.getByRole('button', { name: 'Edit gone' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Remove gone' })).toBeDisabled()
  })

  it('shows the upstream words behind a dead key on hover of its status', () => {
    renderTable([
      vendorKey({
        name: 'banned',
        pool_status: 'dead',
        pool_reason: 'banned',
        state_detail: '{"message":"This organization has been disabled."}',
      }),
    ])
    expect(
      within(rowOf('banned')).getByText(/This organization has been disabled/)
    ).toBeInTheDocument()
  })

  it('tags each model paused on a key with its local end time and the upstream words on hover', async () => {
    const until = 1_765_272_854
    renderTable([
      vendorKey({
        name: 'paused',
        model_blocks: [
          {
            model: 'claude-opus-5',
            since: 1_765_000_000,
            until,
            reason: 'model_legacy',
            status: 400,
            message: 'model claude-opus-5 is suspended for this organization',
          },
        ],
      }),
      vendorKey({ id: 2, name: 'free', model_blocks: [] }),
    ])
    const tag = within(rowOf('paused')).getByText(
      `claude-opus-5 paused until ${dayjs.unix(until).format('MM-DD HH:mm')}`
    )
    expect(within(rowOf('free')).queryByTestId('key-model-blocks')).toBeNull()

    await userEvent.setup().hover(tag)
    const tooltip = await waitFor(() => {
      const content = document.querySelector('[data-slot="tooltip-content"]')
      expect(content).not.toBeNull()
      return content as HTMLElement
    })
    expect(tooltip).toHaveTextContent(
      'model claude-opus-5 is suspended for this organization'
    )
  })

  it('opens the last error of a key with its source, status, upstream request ID and message', async () => {
    renderTable([
      vendorKey({
        name: 'failing',
        last_error_at: 1_765_000_000,
        last_error_source: 'network',
        last_error_status: 0,
        last_error_message: '连接上游失败：connection refused',
        last_error_request_id: '',
      }),
      vendorKey({ id: 2, name: 'healthy' }),
    ])
    expect(
      within(rowOf('healthy')).queryByRole('button', {
        name: 'Last error of healthy',
      })
    ).toBeNull()
    const trigger = within(rowOf('failing')).getByRole('button', {
      name: 'Last error of failing',
    })
    expect(trigger).toHaveTextContent('Could not connect to the upstream')

    await userEvent.setup().click(trigger)
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByText('Error source').nextSibling
    ).toHaveTextContent('Could not connect to the upstream')
    expect(
      within(dialog).getByText('Upstream status').nextSibling
    ).toHaveTextContent('-')
    expect(
      within(dialog).getByText('Upstream request ID').nextSibling
    ).toHaveTextContent('-')
    expect(within(dialog).getByTestId('upstream-error-text')).toHaveTextContent(
      '连接上游失败：connection refused'
    )
  })
})

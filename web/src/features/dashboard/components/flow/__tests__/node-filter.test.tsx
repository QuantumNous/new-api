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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { FlowNodeFilterControl } from '../flow-node-filter'

function renderMaskedFilter() {
  const toggle = vi.fn()
  render(
    <FlowNodeFilterControl
      stages={['token', 'model']}
      stageLabels={{
        token: 'Token',
        user: 'User',
        node: 'Node',
        group: 'Group',
        model: 'Model',
        channel: 'Channel',
      }}
      metricLabel='Requests'
      formatMetricValue={String}
      maskSensitive
      options={['token:11', 'token:12'].map((value) => ({
        kind: 'token',
        value,
        label: '••••',
        valueRaw: 1,
        valueLabel: '1',
        color: '#123456',
      }))}
      selectedNodes={[
        { kind: 'token', id: 'token:1234' },
        { kind: 'model', id: 'model:public-model' },
      ]}
      onToggleNode={toggle}
      onRemoveNode={vi.fn()}
      onClearNodes={vi.fn()}
    />
  )
  return toggle
}

test('selections outside the current time range hide tokens but keep public model names', () => {
  renderMaskedFilter()
  expect(screen.queryByText(/1234/)).not.toBeInTheDocument()
  expect(screen.getByText('Token: ••••')).toBeVisible()
  expect(screen.getByText(/public-model/)).toBeVisible()
})

test('the keyboard can select the second of two identical masked labels and counts', async () => {
  const user = userEvent.setup()
  const toggle = renderMaskedFilter()
  await user.click(screen.getByRole('button', { name: 'Filter by node' }))
  await user.type(await screen.findByPlaceholderText('Filter by node'), 'Token')
  await user.keyboard('{ArrowDown}{Enter}')
  expect(toggle).toHaveBeenCalledWith({ kind: 'token', id: 'token:12' })
})

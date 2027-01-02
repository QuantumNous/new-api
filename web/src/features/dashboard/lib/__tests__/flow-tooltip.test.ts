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
import { DomTooltipHandler } from '@visactor/vchart'
import { afterEach, describe, expect, test, vi } from 'vitest'

import type { FlowQuotaDataItem } from '@/features/dashboard/types'

import { buildDashboardFlowData, buildFlowSankeySpec } from '../flow'

// VChart only enables its DOM tooltip when the environment has a 2D canvas,
// which jsdom lacks. The check runs once, when VChart is imported.
vi.hoisted(() => {
  HTMLCanvasElement.prototype.getContext = (() => ({
    isPointInPath: () => false,
    isPointInStroke: () => false,
  })) as unknown as HTMLCanvasElement['getContext']
})

// Names that users enter must be rendered as text in tooltip titles.
class TitleRenderingTooltipHandler extends DomTooltipHandler {
  renderTitle(value: string): HTMLElement {
    this._component = {
      getSpec: () => ({ className: 'vchart-tooltip-test' }),
    } as unknown as typeof this._component
    this._domStyle = {
      panel: {},
      row: {},
      title: {},
      shape: {},
      key: {},
      value: {},
    }
    this.initRootDom()
    this._updateDomStringByCol({ title: { value }, content: [] })
    return this.getRootDom()
  }
}

const markupName = '<b>token</b>'

const row: FlowQuotaDataItem = {
  user_id: 1,
  username: 'alice',
  node_name: 'node-a',
  token_id: 11,
  token_name: markupName,
  use_group: 'vip',
  channel_id: 101,
  channel_name: 'east',
  model_name: 'gpt-4.1',
  quota: 100,
  token_used: 40,
  count: 2,
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('flow sankey tooltip', () => {
  test('renders an HTML token name in the node tooltip title as text', () => {
    const result = buildDashboardFlowData([row], 'quota', { role: 'root' })
    const spec = buildFlowSankeySpec(result.flow, 'Flow')
    const tokenNode = spec.data[0].values[0].nodes.find(
      (node: Record<string, unknown>) => node.key === 'token:11'
    )
    const title = spec.tooltip.mark.title.value(tokenNode)

    const root = new TitleRenderingTooltipHandler().renderTitle(title)

    expect(root.querySelector('b')).toBeNull()
    expect(root.textContent).toContain(markupName)
  })
})

test('distinguishes unnamed, deleted and tokenless traffic in the flow and its filters', () => {
  const result = buildDashboardFlowData(
    [
      { ...row, token_id: 11, token_name: '' },
      { ...row, token_id: 12, token_name: ' 　\u200b' },
      { ...row, token_id: 13, token_name: undefined },
      { ...row, token_id: 0, token_name: undefined },
    ],
    'quota',
    {
      deletedTokenLabel: (id) => `Deleted (${id})`,
      unnamedTokenLabel: (id) => `未命名令牌 #${id}`,
    }
  )
  for (const [id, label] of [
    ['token:11', '未命名令牌 #11'],
    ['token:12', '未命名令牌 #12'],
    ['token:13', 'Deleted (13)'],
    ['token:unknown', 'Unknown Token'],
  ]) {
    expect(result.flow.nodes).toContainEqual(
      expect.objectContaining({ id, label })
    )
    expect(result.filterOptions.nodes).toContainEqual(
      expect.objectContaining({ value: id, label })
    )
  }
})

test('hiding sensitive data masks token IDs in the flow and filters without losing the selection', () => {
  const data = [
    { ...row, token_name: '' },
    { ...row, token_id: 12, token_name: 'private' },
  ]
  const result = buildDashboardFlowData(data, 'quota', {
    role: 'root',
    maskSensitive: true,
    selectedUsers: ['user:1', 'user:2'],
    selectedNodes: [{ kind: 'token', id: 'token:11' }],
  })
  expect(result.summary.quota).toBe(100)
  expect(result.flow.nodes.find((node) => node.id === 'token:11')?.label).toBe(
    '••••'
  )
  expect(
    result.filterOptions.nodes
      .filter((node) => node.kind === 'token')
      .map((node) => node.label)
  ).toEqual(['••••', '••••'])
  expect(result.filterOptions.users.map((user) => user.label)).toEqual([
    '••••',
    '••••',
  ])
  expect(
    result.filterOptions.nodes.find((node) => node.kind === 'model')?.label
  ).toBe(row.model_name)
})

test('shows cache reads and writes on the selected paths, omitting zero-width connections', () => {
  const data = [
    {
      ...row,
      cache_read_tokens: 30,
      cache_creation_tokens: 4,
      input_tokens: 120,
      cache_rate_read_tokens: 30,
    },
    { ...row, model_name: 'other', cache_creation_tokens: 9 },
  ]
  const result = buildDashboardFlowData(data, 'cacheRead', { role: 'root' })
  expect(result.summary).toMatchObject({ cacheRead: 30, cacheWrite: 13 })
  expect(result.flow.links.every((link) => link.value === 30)).toBe(true)
  expect(result.flow.nodes.some((node) => node.label === 'other')).toBe(false)
  const spec = buildFlowSankeySpec(result.flow, 'Flow')
  const link = spec.data[0].values[0].links.find(
    (edge: { source: string }) => edge.source === 'model:gpt-4.1'
  )
  const lines = spec.tooltip.mark.content.map(
    (line: { key: string; value: (v: unknown) => string }) => [
      line.key,
      line.value(link),
    ]
  )
  expect(lines).toContainEqual(['Cache Read', '30'])
  expect(lines).toContainEqual(['Cache Write', '4'])
  expect(lines).toContainEqual(['Cache rate', '25%'])
  const writes = buildDashboardFlowData(data, 'cacheWrite', { role: 'user' })
  expect(writes.flow.nodes.find((node) => node.kind === 'group')?.value).toBe(
    13
  )
})

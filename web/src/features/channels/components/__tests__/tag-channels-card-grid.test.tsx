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
  createTable,
  getCoreRowModel,
  getExpandedRowModel,
  type ExpandedState,
  type OnChangeFn,
} from '@tanstack/react-table'
import { render, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useMemo, useState } from 'react'
import { afterEach, beforeEach, expect, test } from 'vitest'

import { CHANNEL_STATUS } from '../../constants'
import { aggregateChannelsByTag, getChannelTableRowId } from '../../lib'
import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { TagCard } from '../tag-card'
import { TagChannelsCardGrid } from '../tag-channels-card-grid'

let client: QueryClient

function makeChannel(
  id: number,
  tag: string,
  overrides: Partial<Channel> = {}
): Channel {
  return channelSchema.parse({
    id,
    name: `${tag}-ch-${id}`,
    type: 1,
    key: '',
    status: CHANNEL_STATUS.ENABLED,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    tag,
    ...overrides,
  })
}

function GridHarness(props: {
  channels: Channel[]
  initialSingleExpand?: boolean
}) {
  const [singleExpand, setSingleExpand] = useState(
    props.initialSingleExpand ?? true
  )
  const [expanded, setExpanded] = useState<ExpandedState>({})
  const data = useMemo(
    () => aggregateChannelsByTag(props.channels),
    [props.channels]
  )

  const handleExpandedChange: OnChangeFn<ExpandedState> = (updater) => {
    setExpanded((previous) => {
      const next = typeof updater === 'function' ? updater(previous) : updater
      if (!singleExpand || next === true) return next
      const prevOpen = new Set(
        previous === true
          ? []
          : Object.entries(previous)
              .filter(([, v]) => v)
              .map(([k]) => k)
      )
      const active = Object.entries(next)
        .filter(([, v]) => v)
        .map(([k]) => k)
      if (active.length <= 1) return next
      const newlyOpened = active.find((k) => !prevOpen.has(k)) ?? active[0]
      return { [newlyOpened]: true }
    })
  }

  const handleSingleExpandChange = (next: boolean) => {
    setSingleExpand(next)
    if (next) {
      setExpanded((previous) => {
        if (previous === true) return {}
        const first = Object.entries(previous).find(([, v]) => v)
        return first ? { [first[0]]: true } : {}
      })
    }
  }

  const table = createTable<Channel>({
    data,
    columns: [],
    state: { expanded, rowSelection: {} },
    onStateChange: () => {},
    onExpandedChange: handleExpandedChange,
    renderFallbackValue: null,
    getRowId: getChannelTableRowId,
    getSubRows: (row: Channel & { children?: Channel[] }) => row.children,
    getCoreRowModel: getCoreRowModel(),
    getExpandedRowModel: getExpandedRowModel(),
  })

  return (
    <TagChannelsCardGrid
      table={table}
      singleExpand={singleExpand}
      onSingleExpandChange={handleSingleExpandChange}
      onCollapseAll={() => setExpanded({})}
      renderCard={(row) =>
        row.depth === 0 ? (
          <TagCard row={row} />
        ) : (
          <div data-testid={`child-${row.original.id}`}>
            {row.original.name}
          </div>
        )
      }
    />
  )
}

function renderGrid(channels: Channel[], initialSingleExpand = true) {
  return render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        <GridHarness
          channels={channels}
          initialSingleExpand={initialSingleExpand}
        />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
})

afterEach(() => {
  client.clear()
})

const SAMPLE_CHANNELS = [
  makeChannel(1, 'alpha'),
  makeChannel(2, 'alpha'),
  makeChannel(3, 'beta'),
  makeChannel(4, 'gamma'),
  makeChannel(5, 'delta'),
]

test('quick bar lists every tag and toggles expand/collapse when clicked repeatedly', async () => {
  const user = userEvent.setup()
  renderGrid(SAMPLE_CHANNELS)

  const quickBar = document.querySelector<HTMLElement>(
    '[data-slot="tag-quick-bar"]'
  )
  expect(quickBar).not.toBeNull()
  if (!quickBar) return

  const alphaPill = within(quickBar).getByRole('button', { name: /alpha/ })
  expect(alphaPill).toHaveAttribute('aria-pressed', 'false')

  // First click expands alpha into a full-width drawer.
  await user.click(alphaPill)
  expect(alphaPill).toHaveAttribute('aria-pressed', 'true')
  const drawer = document.querySelector<HTMLElement>(
    '[data-slot="tag-expand-drawer"]'
  )
  expect(drawer).not.toBeNull()
  if (!drawer) return
  expect(within(drawer).getByTestId('child-1')).toBeVisible()
  expect(within(drawer).getByTestId('child-2')).toBeVisible()

  // Clicking the already-expanded tag in the quick bar collapses it.
  await user.click(alphaPill)
  expect(alphaPill).toHaveAttribute('aria-pressed', 'false')
  expect(document.querySelector('[data-slot="tag-expand-drawer"]')).toBeNull()
})

test('single expand keeps only one drawer open and switching to multi expand allows several', async () => {
  const user = userEvent.setup()
  renderGrid(SAMPLE_CHANNELS, true)

  const quickBar = document.querySelector<HTMLElement>(
    '[data-slot="tag-quick-bar"]'
  )
  expect(quickBar).not.toBeNull()
  if (!quickBar) return
  const alphaPill = within(quickBar).getByRole('button', { name: /alpha/ })
  const betaPill = within(quickBar).getByRole('button', { name: /beta/ })

  await user.click(alphaPill)
  expect(
    document.querySelectorAll('[data-slot="tag-expand-drawer"]')
  ).toHaveLength(1)

  // Single expand closes alpha when opening beta.
  await user.click(betaPill)
  expect(alphaPill).toHaveAttribute('aria-pressed', 'false')
  expect(betaPill).toHaveAttribute('aria-pressed', 'true')
  expect(
    document.querySelectorAll('[data-slot="tag-expand-drawer"]')
  ).toHaveLength(1)

  // Switch to Multi expand so both can stay open.
  const modeToggle = within(quickBar).getByRole('button', {
    name: 'Single expand',
  })
  await user.click(modeToggle)
  expect(
    within(quickBar).getByRole('button', { name: 'Multi expand' })
  ).toBeVisible()

  await user.click(alphaPill)
  expect(
    document.querySelectorAll('[data-slot="tag-expand-drawer"]')
  ).toHaveLength(2)

  // Collapse all closes every open drawer.
  await user.click(
    within(quickBar).getByRole('button', { name: /Collapse all/ })
  )
  expect(
    document.querySelectorAll('[data-slot="tag-expand-drawer"]')
  ).toHaveLength(0)
})

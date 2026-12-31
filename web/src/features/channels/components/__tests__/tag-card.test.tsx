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
  type Row,
} from '@tanstack/react-table'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect, useState } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { CHANNEL_STATUS } from '../../constants'
import { aggregateChannelsByTag, getChannelTableRowId } from '../../lib'
import { channelSchema, type Channel } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { TagCard } from '../tag-card'

let client: QueryClient

function makeChannel(id: number, overrides: Partial<Channel> = {}): Channel {
  return channelSchema.parse({
    id,
    name: `channel-${id}`,
    type: 1,
    key: '',
    status: CHANNEL_STATUS.ENABLED,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    models: 'gpt-4o,gpt-4o-mini',
    tag: 'pool',
    ...overrides,
  })
}

/** Shows which channel dialog the card asked for, and for which tag. */
function OpenDialogProbe() {
  const channels = useChannels()
  return (
    <output aria-label='Open dialog'>
      {channels.open ? `${channels.open}:${channels.currentTag}` : 'none'}
    </output>
  )
}

function SensitiveInitializer(props: { visible: boolean }) {
  const { setSensitiveVisible } = useChannels()
  useEffect(() => {
    setSensitiveVisible(props.visible)
  }, [props.visible, setSensitiveVisible])
  return null
}

/** Renders the first tag row the way the channel list builds it. */
function TagCardHarness(props: {
  channels: Channel[]
  onRows?: (rows: Row<Channel>[]) => void
}) {
  const [expanded, setExpanded] = useState<ExpandedState>({})
  const table = createTable<Channel>({
    data: aggregateChannelsByTag(props.channels),
    columns: [],
    state: { expanded },
    onStateChange: () => {},
    onExpandedChange: setExpanded,
    renderFallbackValue: null,
    getRowId: getChannelTableRowId,
    getSubRows: (row: Channel & { children?: Channel[] }) => row.children,
    getCoreRowModel: getCoreRowModel(),
    getExpandedRowModel: getExpandedRowModel(),
  })
  const rows = table.getRowModel().rows
  props.onRows?.(rows)
  return <TagCard row={rows[0]} />
}

function renderTagCard(
  channels: Channel[],
  options?: {
    onRows?: (rows: Row<Channel>[]) => void
    sensitiveVisible?: boolean
  }
) {
  return render(
    <QueryClientProvider client={client}>
      <ChannelsProvider>
        {options?.sensitiveVisible !== undefined && (
          <SensitiveInitializer visible={options.sensitiveVisible} />
        )}
        <TagCardHarness channels={channels} onRows={options?.onRows} />
        <OpenDialogProbe />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG },
  })
})

afterEach(() => {
  client.clear()
})

/** The popover that opens when hovering or clicking an element. */
async function openPopover(
  user: ReturnType<typeof userEvent.setup>,
  target: HTMLElement
) {
  await user.click(target)
  return waitFor(() => {
    const content = document.querySelector<HTMLElement>(
      '[data-slot="popover-content"]'
    )
    expect(content).not.toBeNull()
    return content as HTMLElement
  })
}

test('used amount is formatted with the currency symbol and balance is omitted', () => {
  renderTagCard([
    makeChannel(1, {
      used_quota: 1150,
      balance: 12.5,
      balance_updated_time: 100,
    }),
  ])

  expect(screen.getByText('$0.0023')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: /^Balance:/ })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Batch update balances' })
  ).not.toBeInTheDocument()
})

test('used amount follows configured currency symbols such as CNY', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'CNY',
      usdExchangeRate: 7,
    },
  })
  const user = userEvent.setup()
  renderTagCard([
    makeChannel(1, {
      name: 'cny-used-ch',
      used_quota: 500_000 * 10,
    }),
  ])

  expect(screen.getByText('¥70')).toBeVisible()

  const popover = await openPopover(user, screen.getByText('¥70'))
  expect(popover).toHaveTextContent(/Total:\s*¥70/)
  expect(within(popover).getByRole('separator')).toBeVisible()
  expect(popover).toHaveTextContent('Counted 1/1 channels')
  expect(
    within(popover).getByText('¥70', { selector: 'dd' })
  ).toBeInTheDocument()
  expect(
    within(popover).queryByRole('button', { name: 'Copy exact value' })
  ).not.toBeInTheDocument()
})

test('a custom currency named Tokens keeps its prefix without a token suffix', () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'CUSTOM',
      customCurrencySymbol: 'Tokens',
      customCurrencyExchangeRate: 2,
    },
  })
  renderTagCard([
    makeChannel(1, {
      used_quota: 500_000,
    }),
  ])

  expect(screen.getByRole('button', { name: 'Used: Tokens 2' })).toBeVisible()
})

function setTokenDisplayForTest() {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'TOKENS',
      quotaPerUnit: 500_000,
    },
  })
}

test('token mode abbreviates card used amount but keeps full units on totals and channel rows', async () => {
  setTokenDisplayForTest()
  const user = userEvent.setup()
  renderTagCard([
    makeChannel(1, {
      used_quota: 3_000_000,
    }),
    makeChannel(2, {
      used_quota: 2_000_000,
    }),
  ])

  const usedTrigger = screen.getByRole('button', { name: 'Used: 5M Tokens' })
  expect(usedTrigger).toHaveTextContent('5M Tokens')
  const popover = await openPopover(user, usedTrigger)
  expect(popover).toHaveTextContent(/Total:\s*5000000 Tokens/)
  expect(
    within(popover).getByText('3000000 Tokens', { selector: 'dd' })
  ).toBeVisible()
  expect(
    within(popover).getByText('2000000 Tokens', { selector: 'dd' })
  ).toBeVisible()
})

test('token mode masks both numbers and suffixes on the card and in its popover', async () => {
  setTokenDisplayForTest()
  const user = userEvent.setup()
  renderTagCard(
    [
      makeChannel(1, {
        used_quota: 5_000_000,
      }),
    ],
    { sensitiveVisible: false }
  )

  const trigger = screen.getByRole('button', { name: 'Used: ••••' })
  expect(trigger).toHaveTextContent(/^••••$/)
  const popover = await openPopover(user, trigger)
  expect(popover).toHaveTextContent(/Total:\s*••••/)
  expect(popover).not.toHaveTextContent(/Tokens|5000000|5M/)
})

test('opening Used shows the total and counts all channels including zero-usage ones', async () => {
  const user = userEvent.setup()
  renderTagCard([
    makeChannel(1, { name: 'alpha-used', used_quota: 500_000 * 10 }),
    makeChannel(2, { name: 'beta-used', used_quota: 500_000 * 2 }),
    makeChannel(3, { name: 'idle-ch', used_quota: 0 }),
  ])

  const popover = await openPopover(
    user,
    screen.getByRole('button', { name: 'Used: $12' })
  )
  expect(popover).toHaveTextContent(/Total:\s*\$12/)
  expect(within(popover).getByRole('separator')).toBeVisible()
  expect(popover).toHaveTextContent('Counted 3/3 channels')
  expect(within(popover).getByText('alpha-used')).toBeInTheDocument()
  expect(within(popover).getByText('$10')).toBeInTheDocument()
  expect(within(popover).getByText('beta-used')).toBeInTheDocument()
  expect(within(popover).getByText('$2')).toBeInTheDocument()
  expect(within(popover).getByText('idle-ch')).toBeInTheDocument()
  expect(within(popover).getByText('$0')).toBeInTheDocument()
  expect(
    within(popover).queryByRole('button', { name: 'Copy exact value' })
  ).not.toBeInTheDocument()
})

test('the compact Used trigger opens a selectable unabridged total', async () => {
  const user = userEvent.setup()
  renderTagCard([
    makeChannel(1, {
      used_quota: 500_000_000_000,
    }),
    makeChannel(2, {
      used_quota: 117_283_945_000,
    }),
  ])

  const popover = await openPopover(
    user,
    screen.getByRole('button', { name: 'Used: $1.2M' })
  )
  expect(within(popover).getByText('Total:')).toBeVisible()
  const amount = within(popover).getByText('$1,234,567.89')
  expect(amount).toHaveClass('select-text', 'tabular-nums')
})

test('priority and weight ranges open clean per-channel popovers and top-right shortcut opens batch dialog', async () => {
  const user = userEvent.setup()
  renderTagCard([
    makeChannel(1, { name: 'high-ch', priority: 10, weight: 20 }),
    makeChannel(2, { name: 'low-ch', priority: 0, weight: 1 }),
  ])

  const prioTrigger = screen.getByRole('button', { name: 'Priority: 0–10' })
  const prioPop = await openPopover(user, prioTrigger)
  expect(within(prioPop).getByText('Priority')).toBeInTheDocument()
  expect(prioPop).not.toHaveTextContent('0–10')
  expect(prioPop.querySelector('[data-slot="separator"]')).toBeNull()
  expect(within(prioPop).getByText('high-ch')).toBeInTheDocument()
  expect(within(prioPop).getByText('low-ch')).toBeInTheDocument()
  await user.click(prioTrigger)

  const weightTrigger = screen.getByRole('button', { name: 'Weight: 1–20' })
  const weightPop = await openPopover(user, weightTrigger)
  expect(within(weightPop).getByText('Weight')).toBeInTheDocument()
  expect(weightPop).not.toHaveTextContent('1–20')
  expect(weightPop.querySelector('[data-slot="separator"]')).toBeNull()
  expect(within(weightPop).getByText('high-ch')).toBeInTheDocument()
  expect(
    within(weightPop).getByText('20', { selector: 'dd' })
  ).toBeInTheDocument()
  await user.click(weightTrigger)

  await user.click(
    screen.getByRole('button', { name: 'Batch set priority and weight' })
  )
  expect(screen.getByRole('status', { name: 'Open dialog' })).toHaveTextContent(
    'tag-priority:pool'
  )

  await user.click(screen.getByRole('button', { name: 'Batch test channels' }))
  expect(screen.getByRole('status', { name: 'Open dialog' })).toHaveTextContent(
    'tag-test:pool'
  )
})

test('hiding sensitive info masks amounts, groups, and popover details', async () => {
  const user = userEvent.setup()
  renderTagCard(
    [
      makeChannel(1, {
        name: 'secret-ch',
        group: 'vip',
        priority: 10,
        weight: 5,
        used_quota: 500_000,
      }),
      makeChannel(2, {
        name: 'secret-idle',
        priority: 5,
        weight: 1,
        used_quota: 0,
      }),
    ],
    { sensitiveVisible: false }
  )

  expect(screen.queryByText('vip')).not.toBeInTheDocument()
  const usedTrigger = screen.getByRole('button', { name: 'Used: ••••' })
  const used = await openPopover(user, usedTrigger)
  expect(used).toHaveTextContent(/Total:\s*••••/)
  expect(used).not.toHaveTextContent('$1')
  expect(used).not.toHaveTextContent('secret-ch')
  expect(used).not.toHaveTextContent('secret-idle')
  expect(used).toHaveTextContent(
    '1 channels with usage, 1 with 0 (details hidden)'
  )
})

test('channels, models, and type popovers list breakdowns without search inputs', async () => {
  const user = userEvent.setup()
  const manyModels = Array.from({ length: 12 }, (_, i) => `model-${i}`).join(
    ','
  )
  const channels = Array.from({ length: 10 }, (_, i) => {
    let name = `ch-${i + 1}`
    if (i === 0) name = 'oai-1'
    else if (i === 1) name = 'azure-1'
    return makeChannel(i + 1, {
      name,
      type: i === 1 ? 3 : 1,
      models: i === 0 ? `gpt-4o,o3,${manyModels}` : 'gpt-4o',
    })
  })
  renderTagCard(channels)

  const channelsTrigger = screen.getByRole('button', { name: '10 channels' })
  const channelsPop = await openPopover(user, channelsTrigger)
  expect(within(channelsPop).getByText('Channels')).toBeInTheDocument()
  expect(within(channelsPop).getByText('ID')).toBeInTheDocument()
  expect(within(channelsPop).queryByRole('textbox')).not.toBeInTheDocument()
  expect(within(channelsPop).getByText('oai-1')).toBeInTheDocument()
  expect(within(channelsPop).getByText('azure-1')).toBeInTheDocument()
  await user.click(channelsTrigger)

  const modelsTrigger = screen.getByRole('button', { name: '14 models' })
  const modelsPop = await openPopover(user, modelsTrigger)
  expect(within(modelsPop).getByText('Models')).toBeInTheDocument()
  expect(modelsPop).toHaveTextContent('Supported channels')
  expect(within(modelsPop).queryByRole('textbox')).not.toBeInTheDocument()
  expect(within(modelsPop).getByText('gpt-4o')).toBeInTheDocument()
  expect(
    within(modelsPop).getByText('10', { selector: 'dd' })
  ).toBeInTheDocument()
  expect(within(modelsPop).getByText('o3')).toBeInTheDocument()
  await user.click(modelsTrigger)

  const typesPop = await openPopover(
    user,
    screen.getByRole('button', { name: /Channel type:/ })
  )
  expect(within(typesPop).getByText('Channel types')).toBeInTheDocument()
  expect(within(typesPop).getByText('Quantity')).toBeInTheDocument()
  expect(
    within(typesPop).getByText('OpenAI', { selector: 'span' })
  ).toBeInTheDocument()
  expect(
    within(typesPop).getByText('Azure', { selector: 'span' })
  ).toBeInTheDocument()
})

test('the expand button toggles tag channels and reports the expanded state', async () => {
  const user = userEvent.setup()
  let rows: Row<Channel>[] = []
  renderTagCard([makeChannel(1), makeChannel(2)], {
    onRows: (next) => {
      rows = next
    },
  })
  const toggle = screen.getByRole('button', { name: 'Show channels' })

  expect(toggle).toHaveAttribute('aria-expanded', 'false')
  expect(toggle).toHaveTextContent('Expand')
  expect(rows).toHaveLength(1)

  await user.click(toggle)

  expect(toggle).toHaveAttribute('aria-expanded', 'true')
  expect(toggle).toHaveAccessibleName('Hide channels')
  expect(toggle).toHaveTextContent('Collapse')
  expect(rows).toHaveLength(3)
})

test('all groups are rendered inline without collapsing into +N', () => {
  renderTagCard([
    makeChannel(1, { group: 'default,vip,enterprise,partner' }),
    makeChannel(2, { group: 'default,svip' }),
  ])

  for (const group of ['default', 'enterprise', 'partner', 'svip', 'vip']) {
    expect(screen.getByText(group)).toBeVisible()
  }
  expect(screen.queryByText(/^\+\d+$/)).not.toBeInTheDocument()
})

test('channel states are announced in Enabled -> Auto Disabled -> Disabled order', () => {
  renderTagCard([
    makeChannel(1),
    makeChannel(2, { status: CHANNEL_STATUS.MANUAL_DISABLED }),
    makeChannel(3, { status: CHANNEL_STATUS.AUTO_DISABLED }),
  ])

  expect(
    screen.getByText('Enabled 1 · Auto Disabled 1 · Disabled 1')
  ).toBeInTheDocument()
})

test('clicking channel or model names in the three popovers copies them to the clipboard', async () => {
  const user = userEvent.setup()
  const writeText = vi.spyOn(navigator.clipboard, 'writeText')
  renderTagCard([
    makeChannel(1, {
      name: 'copy-counted-ch',
      used_quota: 500_000 * 5,
      models: 'gpt-4o,claude-sonnet-4',
    }),
    makeChannel(2, {
      name: 'copy-idle-ch',
      used_quota: 0,
      models: 'gpt-4o',
    }),
  ])

  // 1. Channels popover
  const channelsTrigger = screen.getByRole('button', { name: '2 channels' })
  const channelsPop = await openPopover(user, channelsTrigger)
  const copyChannelBtn = within(channelsPop).getByRole('button', {
    name: 'copy-counted-ch',
  })
  // Reserve icon space via opacity instead of display:none to avoid popover width jitter on hover.
  const copyIcon = copyChannelBtn.querySelector('svg')
  expect(copyIcon).not.toBeNull()
  expect(copyIcon).toHaveClass('opacity-0')
  expect(copyIcon).not.toHaveClass('hidden')
  await user.click(copyChannelBtn)
  expect(writeText).toHaveBeenLastCalledWith('copy-counted-ch')
  await user.click(channelsTrigger)

  // 2. Models popover
  const modelsTrigger = screen.getByRole('button', { name: '2 models' })
  const modelsPop = await openPopover(user, modelsTrigger)
  await user.click(
    within(modelsPop).getByRole('button', { name: 'claude-sonnet-4' })
  )
  expect(writeText).toHaveBeenLastCalledWith('claude-sonnet-4')
  await user.click(modelsTrigger)

  // 3. Used popover
  const usedTrigger = screen.getByRole('button', { name: 'Used: $5' })
  const usedPop = await openPopover(user, usedTrigger)
  await user.click(
    within(usedPop).getByRole('button', { name: 'copy-counted-ch' })
  )
  expect(writeText).toHaveBeenLastCalledWith('copy-counted-ch')
})

test('tag action menu follows the finalized grouping, colored status icons, and opens tag-upstream', async () => {
  const user = userEvent.setup()
  renderTagCard([makeChannel(1), makeChannel(2)])

  await user.click(screen.getByRole('button', { name: 'Open menu' }))
  const menu = await screen.findByRole('menu')
  const items = within(menu).getAllByRole('menuitem')

  expect(items.map((el) => el.textContent?.trim())).toEqual([
    'Edit Tag',
    'Rename tag',
    'Manage tag members',
    'Batch test channels',
    'Detect upstream model updates',
    'Batch set priority and weight',
    'Enable All',
    'Disable All',
    'Remove tag',
  ])

  const enableItem = within(menu).getByRole('menuitem', { name: 'Enable All' })
  const disableItem = within(menu).getByRole('menuitem', {
    name: 'Disable All',
  })
  const removeItem = within(menu).getByRole('menuitem', { name: 'Remove tag' })

  expect(enableItem.querySelector('svg')).toHaveClass('text-success!')
  expect(disableItem.querySelector('svg')).toHaveClass('text-destructive!')
  expect(removeItem.querySelector('svg')).toHaveClass('text-destructive!')

  await user.click(
    within(menu).getByRole('menuitem', {
      name: 'Detect upstream model updates',
    })
  )
  expect(screen.getByRole('status', { name: 'Open dialog' })).toHaveTextContent(
    'tag-upstream:pool'
  )
})

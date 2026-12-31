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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import type {
  ModelPricingConfig,
  ModelPricingPluginVariant,
} from '@/features/model-pricing/api'
import { USD_PRICING_CURRENCY } from '@/features/model-pricing/currency'
import { ModelPricingPanel } from '@/features/model-pricing/model-pricing-panel'
import {
  applyPricingDraft,
  pricingFromDraft,
  pricingOptions,
} from '@/features/model-pricing/pricing'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { usePricingPreferencesStore } from '@/stores/pricing-preferences-store'

import {
  ModelPricingEditorPanel,
  type ModelPricingEditorPanelHandle,
  type ModelRatioData,
} from '../model-pricing-sheet'
import { TaskPluginPricingEditor } from '../task-plugin-pricing-editor'

let client: QueryClient | undefined

afterEach(() => {
  client?.clear()
  useAuthStore.getState().auth.setUser(null)
  localStorage.clear()
  vi.restoreAllMocks()
})

it('keeps provider drafts across tabs and saves nested expressions with the model version', async () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'administrator', role: 100 })
  usePricingPreferencesStore.setState({ currency: 'USD' })
  const expression = 'tier("base", u("seconds") * 0.4)'
  const values = {
    'billing_setting.billing_mode': 'tiered_expr',
    'billing_setting.billing_expr': expression,
  }
  const snapshot: ModelPricingConfig = {
    entries: [
      {
        model_name: 'shared',
        version: 'version-with-providers',
        configured: values,
        effective: values,
        usage_schema: {
          seconds: {
            type: 'number',
            unit: 'second',
            description: 'Video unit price',
          },
        },
        plugin_variants: [
          {
            plugin_key: 'alpha',
            plugin_name: 'Alpha',
            usage_schema: {
              seconds: {
                type: 'number',
                unit: 'second',
                description: 'Video unit price',
              },
            },
            configured: '',
            effective: expression,
            compatible: true,
          },
          {
            plugin_key: 'beta',
            plugin_name: 'Beta',
            usage_schema: {
              credits: {
                type: 'number',
                unit: 'credit',
                description: 'Credit unit price',
              },
            },
            configured: '',
            effective: expression,
            compatible: false,
          },
        ],
      },
    ],
    options: pricingOptions({}),
    empty_version: 'empty',
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/option/model_pricing') {
      return { data: { success: true, data: snapshot } }
    }
    if (url === '/api/pricing') {
      return { data: { success: true, data: [], vendors: [] } }
    }
    return { data: { success: true, data: {} } }
  })
  let finishSave: (() => void) | undefined
  const save = vi.spyOn(api, 'post').mockImplementation(
    () =>
      new Promise((resolve) => {
        finishSave = () => resolve({ data: { success: true } })
      })
  )
  const dirty = vi.fn()
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ModelPricingPanel modelName='shared' onDirtyChange={dirty} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  const defaultTab = await screen.findByRole('tab', { name: 'Default price' })
  expect(defaultTab).toHaveAttribute('aria-selected', 'true')
  expect(
    await screen.findByText(
      'The model-level expression cannot be evaluated by: Beta'
    )
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Beta' }))
  const betaPanel = screen.getByRole('tabpanel', { name: 'Beta' })
  expect(
    within(betaPanel).getByText('Not configured for this provider')
  ).toBeVisible()
  const separate = within(betaPanel).getByRole('switch', {
    name: 'Set separately for this provider',
  })
  expect(separate).not.toBeChecked()
  await user.click(separate)
  expect(separate).toBeChecked()
  await user.click(separate)
  expect(separate).not.toBeChecked()
  expect(
    within(betaPanel).getByText('Use model-level expression')
  ).toBeVisible()
  expect(
    within(betaPanel).queryByRole('textbox', { name: 'credits' })
  ).not.toBeInTheDocument()
  await user.click(separate)
  const price = within(betaPanel).getByRole('textbox', { name: 'credits' })
  await user.clear(price)
  await user.type(price, '1.5')
  expect(dirty).toHaveBeenLastCalledWith(true)
  await user.click(defaultTab)
  expect(
    screen.queryByText(
      'The model-level expression cannot be evaluated by: Beta'
    )
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('tab', { name: 'Beta' }))
  expect(price).toHaveValue('1.5')
  await user.click(screen.getByRole('tab', { name: 'Ordinary price' }))
  await user.click(
    screen.getByRole('button', { name: 'Configure ordinary pricing' })
  )
  const ordinaryPrice = screen.getByRole('textbox', { name: 'Input price' })
  await user.clear(ordinaryPrice)
  await user.type(ordinaryPrice, '2')
  const saveButton = screen.getByRole('button', { name: 'Save model prices' })
  await user.click(saveButton)
  await waitFor(() => expect(save).toHaveBeenCalledOnce())
  expect(saveButton).toBeDisabled()
  const changes = save.mock.calls[0][1] as {
    changes: { expected_version: string; pricing: Record<string, unknown> }[]
  }
  expect(changes.changes[0].expected_version).toBe('version-with-providers')
  expect(changes.changes[0].pricing['billing_setting.billing_expr']).toBe(
    'tier("base", p * 2 + c * 0)'
  )
  expect(
    changes.changes[0].pricing['billing_setting.plugin_billing_expr']
  ).toEqual({ alpha: expression, beta: 'tier("base", u("credits") * 1.5)' })
  await act(async () => {
    finishSave?.()
  })
  await waitFor(() => expect(saveButton).toBeEnabled())
})

it('keeps long provider names accessible while allowing the tabs to wrap', () => {
  const longName =
    'Provider with a long international service name and a regional deployment designation'
  render(
    <TaskPluginPricingEditor
      variants={[
        {
          plugin_key: 'alpha',
          plugin_name: 'Alpha',
          usage_schema: {},
          configured: '',
          effective: '1',
          compatible: true,
        },
        {
          plugin_key: 'beta',
          plugin_name: longName,
          usage_schema: {},
          configured: '',
          effective: '1',
          compatible: true,
        },
      ]}
      expressions={{}}
      onChange={vi.fn()}
      modelExpression='1'
      currency={USD_PRICING_CURRENCY}
    >
      <span>Default editor</span>
    </TaskPluginPricingEditor>
  )
  expect(screen.getByRole('tablist', { name: 'Provider' })).toHaveClass(
    'flex-wrap'
  )
  expect(screen.getByRole('tab', { name: longName })).toHaveClass(
    'max-w-full',
    'min-w-0'
  )
  expect(screen.getByText(longName)).toHaveAttribute('title', longName)
})

it('lets an administrator remove an unavailable provider’s saved price', async () => {
  const expression = 'u("images")'
  const { ref } = renderEditor(
    {
      name: 'shared',
      billingMode: 'tiered_expr',
      billingExpr: expression,
      pluginBillingExpr: { retired: expression },
    },
    [
      {
        plugin_key: 'retired',
        plugin_name: 'Retired',
        stale: true,
        usage_schema: {},
        configured: expression,
        effective: '',
        compatible: false,
      },
    ]
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Retired' }))
  expect(
    screen.getByText('This provider is unavailable for this model.')
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Remove saved price' }))
  expect(await ref.current?.commitDraft()).toMatchObject({
    pluginBillingExpr: {},
    billingExpr: expression,
  })
  expect(screen.getByRole('tab', { name: 'Default price' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
})

it('shows pending server validation for an expression the browser cannot check', async () => {
  render(
    <TaskPluginPricingEditor
      variants={[
        {
          plugin_key: 'alpha',
          plugin_name: 'Alpha',
          usage_schema: {},
          configured: '',
          effective: '1',
          compatible: true,
        },
      ]}
      expressions={{}}
      onChange={vi.fn()}
      modelExpression='futureFunction()'
      currency={USD_PRICING_CURRENCY}
    >
      <span>Default editor</span>
    </TaskPluginPricingEditor>
  )
  await userEvent.setup().click(screen.getByRole('tab', { name: 'Alpha' }))
  expect(
    screen.getByText('Expression compatibility will be checked when saving.')
  ).toBeVisible()
})

function renderEditor(
  editData: ModelRatioData,
  variants: ModelPricingPluginVariant[],
  dirty = vi.fn(),
  ordinaryIds?: number[]
) {
  usePricingPreferencesStore.setState({ currency: 'USD' })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [], vendors: [] },
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { effective: {} } },
  })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const ref = createRef<ModelPricingEditorPanelHandle>()
  render(
    <QueryClientProvider client={client}>
      <ModelPricingEditorPanel
        ref={ref}
        embedded
        editData={editData}
        pluginVariants={variants}
        pricingEntry={
          ordinaryIds
            ? {
                model_name: editData.name,
                configured: {},
                version: 'test',
                effective: {},
                ordinary_channel_ids: ordinaryIds,
                plugin_variants: variants,
              }
            : undefined
        }
        onDirtyChange={dirty}
      />
    </QueryClientProvider>
  )
  return { ref, dirty }
}

it('shows and removes a single provider override while retaining the per-call default', async () => {
  const expression = 'tier("base", u("seconds") * 0.4)'
  const { ref } = renderEditor(
    {
      name: 'shared',
      billingMode: 'per-request',
      price: '0.25',
      pluginBillingExpr: { alpha: expression },
    },
    [
      {
        plugin_key: 'alpha',
        plugin_name: 'Alpha',
        usage_schema: { seconds: { type: 'number', unit: 'second' } },
        configured: expression,
        effective: expression,
        compatible: true,
      },
    ]
  )
  expect(
    screen.getByRole('tab', { name: 'Per-request (deprecated)' })
  ).toHaveAttribute('aria-selected', 'true')
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Alpha' }))
  await user.click(
    screen.getByRole('switch', { name: 'Set separately for this provider' })
  )
  expect(screen.getByText('Use model-level pricing')).toBeVisible()
  expect(await ref.current?.commitDraft()).toMatchObject({
    billingMode: 'per-request',
    price: '0.25',
    pluginBillingExpr: {},
  })
})

it('clears dirty state after restoring an override in a different key order', async () => {
  const expression = 'tier("base", u("seconds") * 0.4)'
  const { dirty } = renderEditor(
    {
      name: 'shared',
      billingMode: 'tiered_expr',
      billingExpr: expression,
      pluginBillingExpr: { alpha: expression, beta: expression },
    },
    ['alpha', 'beta'].map((key) => ({
      plugin_key: key,
      plugin_name: key,
      usage_schema: { seconds: { type: 'number', unit: 'second' } },
      configured: expression,
      effective: expression,
      compatible: true,
    }))
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'alpha' }))
  const toggle = screen.getByRole('switch', {
    name: 'Set separately for this provider',
  })
  await user.click(toggle)
  expect(dirty).toHaveBeenLastCalledWith(true)
  await user.click(toggle)
  expect(dirty).toHaveBeenLastCalledWith(false)
})

it('opens task expression pricing when only provider metadata supplies a schema', async () => {
  renderEditor(
    { name: 'shared', billingMode: 'per-token' },
    ['alpha', 'beta'].map((key) => ({
      plugin_key: key,
      plugin_name: key,
      usage_schema: { seconds: { type: 'number', unit: 'second' } },
      configured: '',
      effective: '',
      compatible: false,
    }))
  )
  await waitFor(() =>
    expect(screen.getByRole('tab', { name: 'Expression' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
  )
  expect(screen.getByRole('textbox', { name: 'seconds' })).toBeVisible()
})

it('configures ordinary pricing while preserving inherited and saved plugin prices', async () => {
  const expression = 'tier("base", u("seconds") * 0.4)'
  const savedOverride = 'tier("base", u("seconds") * 0.7)'
  const { ref, dirty } = renderEditor(
    {
      name: 'shared',
      billingMode: 'tiered_expr',
      billingExpr: expression,
      pluginBillingExpr: { beta: savedOverride },
    },
    ['alpha', 'beta'].map((key) => ({
      plugin_key: key,
      plugin_name: key,
      usage_schema: { seconds: { type: 'number', unit: 'second' } },
      configured: key === 'beta' ? savedOverride : '',
      effective: key === 'beta' ? savedOverride : expression,
      compatible: true,
    }))
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Ordinary price' }))
  expect(dirty).toHaveBeenLastCalledWith(false)
  expect(await ref.current?.commitDraft()).toMatchObject({
    billingExpr: expression,
    pluginBillingExpr: { beta: savedOverride },
  })
  await user.click(
    screen.getByRole('button', { name: 'Configure ordinary pricing' })
  )
  const price = screen.getByRole('textbox', { name: 'Input price' })
  await user.clear(price)
  await user.type(price, '2.5')
  expect(dirty).toHaveBeenLastCalledWith(true)
  await user.click(screen.getByRole('tab', { name: 'alpha' }))
  expect(screen.getByRole('textbox', { name: 'seconds' })).toHaveValue('0.4')
  await user.click(screen.getByRole('tab', { name: 'beta' }))
  expect(screen.getByRole('textbox', { name: 'seconds' })).toHaveValue('0.7')
  const draft = await ref.current?.commitDraft()
  expect(draft).toMatchObject({
    billingMode: 'tiered_expr',
    billingExpr: 'tier("base", p * 2.5 + c * 0)',
    pluginBillingExpr: { alpha: expression, beta: savedOverride },
  })
})

it('starts ordinary image pricing per returned image and keeps the plugin image price', async () => {
  const expression = 'tier("base", u("image_count") * 0.04)'
  const { ref } = renderEditor(
    {
      name: 'image-model',
      billingMode: 'tiered_expr',
      billingExpr: expression,
    },
    [
      {
        plugin_key: 'alibaba',
        plugin_name: 'Alibaba',
        usage_schema: { image_count: { type: 'number', unit: 'count' } },
        configured: '',
        effective: expression,
        compatible: true,
      },
    ]
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Ordinary price' }))
  await user.click(
    screen.getByRole('button', { name: 'Configure ordinary pricing' })
  )
  const price = screen.getByRole('textbox', { name: 'Price per image' })
  await user.clear(price)
  await user.type(price, '0.02')
  expect(
    within(screen.getByRole('tabpanel', { name: 'Default price' })).getByRole(
      'tablist'
    )
  ).toHaveClass('flex-wrap')
  const ordinary = screen.getByRole('tab', { name: 'Default price' })
  await user.click(ordinary)
  await user.keyboard('{ArrowRight}{Enter}')
  expect(screen.getByRole('tab', { name: 'Alibaba' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  await user.keyboard('{ArrowLeft}{Enter}')
  expect(ordinary).toHaveAttribute('aria-selected', 'true')
  expect(price).toHaveValue('0.02')
  expect(await ref.current?.commitDraft()).toMatchObject({
    billingExpr: 'tier("image", fixed(0.02)) * image_count',
    pluginBillingExpr: { alibaba: expression },
  })
})

it.each([
  ['token', 'tier("base", p * 2 + c * 4)', 'Input price', '2'],
  [
    'per-image',
    'tier("image", fixed(0.04)) * image_count',
    'Price per image',
    '0.04',
  ],
  ['explicit zero', 'tier("free", fixed(0))', 'Price per request', '0'],
])(
  'loads ordinary %s pricing independently of plugin usage metadata',
  async (_kind, expression, field, value) => {
    const override = 'tier("base", u("seconds") * 0.4)'
    const { ref } = renderEditor(
      {
        name: 'shared',
        billingMode: 'tiered_expr',
        billingExpr: expression,
        pluginBillingExpr: { alpha: override },
      },
      [
        {
          plugin_key: 'alpha',
          plugin_name: 'Alpha',
          usage_schema: { seconds: { type: 'number', unit: 'second' } },
          configured: override,
          effective: override,
          compatible: true,
        },
      ]
    )
    expect(screen.getByRole('tab', { name: 'Default price' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(
      screen.getByRole('complementary', { name: 'Preview' })
    ).toHaveTextContent('Default price · Preview')
    expect(screen.getByRole('textbox', { name: field })).toHaveValue(value)
    const user = userEvent.setup()
    await user.click(screen.getByRole('tab', { name: 'Alpha' }))
    const price = screen.getByRole('textbox', { name: 'seconds' })
    expect(
      screen.getByRole('switch', { name: 'Set separately for this provider' })
    ).toHaveAttribute('aria-disabled', 'true')
    await user.clear(price)
    await user.type(price, '0.6')
    expect(await ref.current?.commitDraft()).toMatchObject({
      billingExpr: expression,
      pluginBillingExpr: { alpha: 'tier("base", u("seconds") * 0.6)' },
    })
  }
)

it.each([
  {
    pricing: 'a token ratio',
    editData: { name: 'chat-task', billingMode: 'per-token', ratio: '10' },
    configured: false,
  },
  {
    pricing: 'a per-call price',
    editData: { name: 'chat-task', billingMode: 'per-request', price: '0.04' },
    configured: true,
  },
] satisfies {
  pricing: string
  editData: ModelRatioData
  configured: boolean
}[])(
  'shows whether a plugin that also relays the model inherits $pricing',
  async (testCase) => {
    renderEditor(testCase.editData, [
      {
        plugin_key: 'alpha',
        plugin_name: 'Alpha',
        usage_schema: { seconds: { type: 'number', unit: 'second' } },
        configured: '',
        effective: '',
        compatible: false,
        relay: true,
      },
    ])
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Alpha' }))
    const panel = screen.getByRole('tabpanel', { name: 'Alpha' })
    expect(
      within(panel).queryByText('Not configured for this provider') !== null
    ).toBe(!testCase.configured)
    expect(within(panel).queryByText('Use model-level pricing') !== null).toBe(
      testCase.configured
    )
  }
)

it.each([
  {
    expression: 'tier("base", p * 2 + c * 8)',
    relay: false,
    configured: false,
  },
  {
    expression: 'tier("images", image_count * 0.04)',
    relay: false,
    configured: false,
  },
  { expression: 'tier("flat", 0.04)', relay: true, configured: false },
  {
    expression: 'tier("base", u("seconds") * 0.4)',
    relay: true,
    configured: true,
  },
  { expression: 'tier("flat", 0.04)', relay: false, configured: true },
])(
  'marks the inherited expression $expression for a plugin with relay $relay as configured: $configured',
  async (testCase) => {
    render(
      <TaskPluginPricingEditor
        variants={[
          {
            plugin_key: 'alpha',
            plugin_name: 'Alpha',
            usage_schema: { seconds: { type: 'number', unit: 'second' } },
            configured: '',
            effective: testCase.expression,
            compatible: testCase.configured,
            relay: testCase.relay,
          },
        ]}
        expressions={{}}
        onChange={vi.fn()}
        modelExpression={testCase.expression}
        modelBillingMode='tiered_expr'
        currency={USD_PRICING_CURRENCY}
      >
        <span>Default editor</span>
      </TaskPluginPricingEditor>
    )
    expect(
      screen.queryByText(
        'The model-level expression cannot be evaluated by: Alpha'
      ) !== null
    ).toBe(!testCase.configured)
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Alpha' }))
    expect(
      screen.queryByText('Not configured for this provider') !== null
    ).toBe(!testCase.configured)
  }
)

const imageProvider: ModelPricingPluginVariant = {
  plugin_key: 'images',
  plugin_name: 'Example Images',
  channel_ids: [17],
  usage_schema: {
    images_large: { type: 'number', unit: 'count' },
    images_small: { type: 'number', unit: 'count' },
  },
  configured: '',
  effective: '',
  compatible: false,
  issue: 'unconfigured',
}

it('opens the only active provider directly and saves no model price until one is entered', async () => {
  const user = userEvent.setup()
  const idle = 'tier("base", u("images_large") * 0.5)'
  const { ref } = renderEditor(
    { name: 'image-v1', pluginBillingExpr: { idle } },
    [
      imageProvider,
      {
        ...imageProvider,
        plugin_key: 'idle',
        plugin_name: 'Dormant',
        channel_ids: [],
        configured: idle,
      },
    ],
    vi.fn(),
    []
  )
  expect(screen.getByText('#17')).toBeVisible()
  expect(screen.queryByRole('tab', { name: 'Default price' })).toBeNull()
  expect(
    screen.queryByRole('switch', { name: 'Set separately for this provider' })
  ).toBeNull()
  expect(screen.queryByRole('textbox', { name: 'Input price' })).toBeNull()
  const amount = screen.getByRole('textbox', { name: 'images_large' })
  expect(amount).toHaveValue('')
  const original = await ref.current?.commitDraft()
  if (!original) throw new Error('Missing price draft')
  expect(pricingFromDraft(original)).toEqual({
    'billing_setting.plugin_billing_expr': { idle },
  })
  await user.type(amount, '1')
  await user.clear(amount)
  expect(await ref.current?.commitDraft()).toBeNull()
  await user.type(amount, '0.6')
  await user.type(screen.getByRole('textbox', { name: 'images_small' }), '0.3')
  await user.click(screen.getByRole('button', { name: 'Other prices' }))
  expect(screen.getByRole('tab', { name: 'Dormant' })).toBeVisible()
  expect(screen.queryByRole('tab', { name: 'Ordinary price' })).toBeNull()
  await user.click(screen.getByRole('tab', { name: 'Dormant' }))
  await user.click(screen.getByRole('tab', { name: 'Example Images' }))
  const changed = await ref.current?.commitDraft()
  if (!changed) throw new Error('Missing price draft')
  expect(pricingFromDraft(changed)).toEqual({
    'billing_setting.plugin_billing_expr': {
      idle,
      images: 'tier("base", u("images_large") * 0.6 + u("images_small") * 0.3)',
    },
  })
  const options = applyPricingDraft(pricingOptions({}), changed)
  expect(JSON.parse(options['billing_setting.billing_mode'])).toEqual({})
  expect(JSON.parse(options['billing_setting.billing_expr'])).toEqual({})
  expect(JSON.parse(options['billing_setting.plugin_billing_expr'])).toEqual({
    'idle::image-v1': idle,
    'images::image-v1': changed?.pluginBillingExpr?.images,
  })
})

it('retains the exact ordinary configuration when entering a free task rate on a mixed model', async () => {
  const user = userEvent.setup()
  const token = 'tier("base", p * 1 + c * 2)'
  const { ref } = renderEditor(
    { name: 'mixed', billingMode: 'tiered_expr', billingExpr: token },
    [
      {
        ...imageProvider,
        effective: token,
        price_source: 'model',
        price_model: 'mixed',
      },
    ],
    vi.fn(),
    [22]
  )
  await user.type(screen.getByRole('textbox', { name: 'images_large' }), '0')
  expect(
    screen.getByText(
      'All combinations are priced at zero. Matching requests will be billed as free.'
    )
  ).toBeVisible()
  await user.click(screen.getByRole('tab', { name: 'Ordinary price' }))
  expect(screen.getByText('#22')).toBeVisible()
  const data = await ref.current?.commitDraft()
  if (!data) throw new Error('Missing price draft')
  const saved = {
    ModelPrice: 0,
    ModelRatio: 2,
    'billing_setting.billing_mode': 'tiered_expr',
    'billing_setting.billing_expr': token,
  }
  expect(pricingFromDraft(data, saved)).toEqual({
    ...saved,
    'billing_setting.plugin_billing_expr': {
      images: 'tier("base", u("images_large") * 0 + u("images_small") * 0)',
    },
  })
})

it('keeps an inherited task price until an ordinary rate is entered explicitly', async () => {
  const user = userEvent.setup()
  const expression =
    'tier("base", u("images_large") * 0.5 + u("images_small") * 0.2)'
  const { ref } = renderEditor(
    { name: 'dual-image', billingMode: 'tiered_expr', billingExpr: expression },
    [
      {
        ...imageProvider,
        issue: undefined,
        compatible: true,
        effective: expression,
        price_source: 'model',
        price_model: 'dual-image',
      },
    ],
    vi.fn(),
    [20]
  )
  expect(screen.getByRole('textbox', { name: 'images_large' })).toHaveValue(
    '0.5'
  )
  expect(screen.queryByRole('button', { name: 'Other prices' })).toBeNull()
  expect(screen.getByRole('tab', { name: 'Example Images' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  await user.click(screen.getByRole('tab', { name: 'Ordinary price' }))
  await user.click(
    screen.getByRole('button', { name: 'Configure ordinary pricing' })
  )
  expect(await ref.current?.commitDraft()).toBeNull()
  await user.type(screen.getByRole('textbox', { name: 'Input price' }), '2')
  expect(await ref.current?.commitDraft()).toMatchObject({
    pluginBillingExpr: { images: expression },
    billingExpr: expect.stringContaining('2'),
  })
})

it('removing a provider price from advanced settings clears the visible amounts and saved override', async () => {
  const user = userEvent.setup()
  const expression =
    'tier("base", u("images_large") * 0.5 + u("images_small") * 0.2)'
  const { ref } = renderEditor(
    { name: 'only-images', pluginBillingExpr: { images: expression } },
    [
      {
        ...imageProvider,
        issue: undefined,
        compatible: true,
        effective: expression,
        configured: expression,
        price_source: 'plugin',
        price_model: 'only-images',
      },
    ],
    vi.fn(),
    []
  )
  expect(screen.getByRole('textbox', { name: 'images_large' })).toHaveValue(
    '0.5'
  )
  await user.click(screen.getByRole('button', { name: 'Advanced' }))
  await user.click(screen.getByRole('button', { name: 'Remove saved price' }))
  expect(screen.getByRole('textbox', { name: 'images_large' })).toHaveValue('')
  expect(await ref.current?.commitDraft()).toMatchObject({
    providerPricesOnly: true,
    pluginBillingExpr: {},
  })
})

it('recalculates the provider quote when a different image example is selected', async () => {
  const user = userEvent.setup()
  const expression =
    'tier("base", u("images_large") * 0.6 + u("images_small") * 0.3)'
  renderEditor(
    { name: 'example', pluginBillingExpr: { images: expression } },
    [
      {
        ...imageProvider,
        price_source: 'plugin',
        price_model: 'example',
        issue: undefined,
        configured: expression,
        effective: expression,
        compatible: true,
        usage_examples: [
          {
            label: 'One large image',
            facts: { images_large: 1, images_small: 0 },
          },
          {
            label: 'One small image',
            facts: { images_large: 0, images_small: 1 },
          },
        ],
      },
    ],
    vi.fn(),
    []
  )
  expect(screen.getByText('$0.6')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Example spec' }))
  await user.click(
    await screen.findByRole('option', { name: 'One small image' })
  )
  expect(screen.getByText('$0.3')).toBeVisible()
})

it('opens the shared per-request price when it already covers every active task channel', async () => {
  const { ref } = renderEditor(
    { name: 'legacy-images', billingMode: 'per-request', price: '0.25' },
    [
      {
        ...imageProvider,
        price_source: 'per_call',
        price_model: 'legacy-images',
        issue: undefined,
      },
    ],
    vi.fn(),
    []
  )
  expect(screen.getByRole('textbox', { name: 'Fixed price' })).toHaveValue(
    '0.25'
  )
  expect(screen.getByText('#17')).toBeVisible()
  expect(
    screen.queryByRole('switch', { name: 'Set separately for this provider' })
  ).toBeNull()
  const draft = await ref.current?.commitDraft()
  if (!draft) throw new Error('Missing price draft')
  expect(pricingFromDraft(draft, { ModelPrice: 0.25 })).toEqual({
    ModelPrice: 0.25,
  })
})

it('shows only the active image rate for an image-only model with no alternative prices', async () => {
  const { ref } = renderEditor(
    { name: 'picture' },
    [imageProvider],
    vi.fn(),
    []
  )
  expect(screen.getByRole('textbox', { name: 'images_large' })).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Other prices' })).toBeNull()
  expect(screen.queryByRole('tab', { name: 'Ordinary price' })).toBeNull()
  const draft = await ref.current?.commitDraft()
  expect(draft && pricingFromDraft(draft)).toEqual({})
})

it('shows the provider for a sole inherited image rate and keeps it at model level', async () => {
  const expression =
    'tier("base", u("images_large") * 0.6 + u("images_small") * 0.3)'
  const { ref } = renderEditor(
    { name: 'picture', billingMode: 'tiered_expr', billingExpr: expression },
    [
      {
        ...imageProvider,
        issue: undefined,
        effective: expression,
        compatible: true,
        price_model: 'picture',
        price_source: 'model',
      },
      {
        ...imageProvider,
        plugin_key: 'idle',
        plugin_name: 'Unused',
        channel_ids: [],
      },
    ],
    vi.fn(),
    []
  )
  expect(screen.getByRole('textbox', { name: 'images_large' })).toHaveValue(
    '0.6'
  )
  expect(screen.getByText('Example Images')).toBeVisible()
  expect(screen.queryByText('Shared price')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Other prices' })).toBeNull()
  expect(screen.queryByRole('tab', { name: 'Ordinary price' })).toBeNull()
  const original = {
    'billing_setting.billing_mode': 'tiered_expr',
    'billing_setting.billing_expr': expression,
  }
  const draft = await ref.current?.commitDraft()
  expect(draft && pricingFromDraft(draft, original)).toEqual(original)
})

it('keeps the ordinary token editor when an inactive provider has no usage fields', async () => {
  renderEditor(
    { name: 'text' },
    [{ ...imageProvider, channel_ids: [], usage_schema: {} }],
    vi.fn(),
    [17]
  )
  expect(screen.getByRole('textbox', { name: 'Input price' })).toBeVisible()
  expect(screen.queryByText('Missing prices for Example Images')).toBeNull()
  expect(
    screen.queryByText(
      'All combinations are priced at zero. Matching requests will be billed as free.'
    )
  ).toBeNull()
})

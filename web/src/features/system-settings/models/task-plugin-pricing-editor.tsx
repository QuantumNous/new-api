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
import {
  useId,
  useState,
  type Dispatch,
  type ReactNode,
  type SetStateAction,
} from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import type { ModelPricingPluginVariant } from '@/features/model-pricing/api'
import type { PricingCurrency } from '@/features/model-pricing/currency'
import {
  combineBillingExpr,
  splitBillingExprAndRequestRules,
} from '@/features/pricing/lib/billing-expr'
import { taskExpressionCompatible } from '@/features/pricing/lib/plugin-pricing'
import {
  createDefaultTaskVisualConfig,
  generateTaskExprFromConfig,
} from '@/features/pricing/lib/task-expr'
import { PluginIcon } from '@/features/task-plugins/components/plugin-icon'

import { SettingsSwitchField } from '../components/settings-form-layout'
import { TaskUsagePricingEditor } from './task-usage-pricing-editor'

type TaskPluginPricingEditorProps = {
  variants: ModelPricingPluginVariant[]
  modelName?: string
  ordinaryChannelIds?: number[]
  ordinaryPriced?: boolean
  draftVariants?: ModelPricingPluginVariant[]
  hasModelPrice?: boolean
  configuringOrdinary?: boolean
  expressions: Record<string, string>
  onChange: Dispatch<SetStateAction<Record<string, string>>>
  modelExpression: string
  modelBillingMode?: 'ratio' | 'tiered_expr'
  // The legacy model price is per call: the only legacy price that also
  // prices the tasks of a plugin relaying the model.
  perCallPrice?: boolean
  currency: PricingCurrency
  children: ReactNode
  ordinaryPricing?: boolean
  onConfigureOrdinaryPricing?: () => void
}

export function TaskPluginPricingEditor(props: TaskPluginPricingEditorProps) {
  const { t } = useTranslation()
  const id = useId()
  const [otherOpen, setOtherOpen] = useState(false)
  const [removed, setRemoved] = useState<Record<string, number>>({})
  const scoped = props.ordinaryChannelIds !== undefined
  const active = props.variants.filter((v) => !v.stale && v.channel_ids?.length)
  const usesExpression = props.modelBillingMode !== 'ratio'
  const inherited = active.filter(
    (v) =>
      !Object.hasOwn(props.expressions, v.plugin_key) &&
      v.price_model === props.modelName &&
      (usesExpression
        ? v.compatible
        : v.price_source === 'per_call' || v.price_source === 'ratio')
  )
  const shared =
    scoped &&
    props.hasModelPrice &&
    inherited.length > 0 &&
    (!props.ordinaryPricing || !usesExpression)
  const ordinaryActive = Boolean(props.ordinaryChannelIds?.length)
  const initial =
    scoped && !shared && active.length && !props.configuringOrdinary
      ? active[0].plugin_key
      : '__model__'
  const [selection, setSelected] = useState<string | null>(null)
  const selected = selection ?? initial
  const showModel =
    !scoped ||
    ordinaryActive ||
    shared ||
    !active.length ||
    (otherOpen && props.hasModelPrice) ||
    props.configuringOrdinary
  const visible = shared ? active.filter((v) => !inherited.includes(v)) : active
  const soleInherited =
    shared && (usesExpression || !ordinaryActive) && active.length === 1
      ? inherited[0]
      : undefined
  // The model tab already represents the sole inherited provider. An
  // unbound provider should only take space when it has a price to manage.
  const alternatives = props.variants.filter(
    (v) =>
      v !== soleInherited &&
      (v.channel_ids?.length ||
        v.configured ||
        (!ordinaryActive && !active.length))
  )
  const showOthers =
    scoped &&
    (alternatives.length > visible.length ||
      (!ordinaryActive && !shared && props.hasModelPrice && active.length > 0))
  let choices = props.variants
  if (scoped) choices = otherOpen ? alternatives : visible
  const current =
    selected === '__model__'
      ? soleInherited
      : props.variants.find((v) => v.plugin_key === selected)
  const sharedIds = new Set(inherited.flatMap((v) => v.channel_ids ?? []))
  if (!usesExpression) {
    for (const id of props.ordinaryChannelIds ?? []) sharedIds.add(id)
  }
  const ids =
    current?.channel_ids ??
    (shared && selected === '__model__'
      ? [...sharedIds]
      : (props.ordinaryChannelIds ?? []))
  const missing = (props.draftVariants ?? active)
    .filter((v) => v.channel_ids?.length && v.issue)
    .map((v) => v.plugin_name)
  if (ordinaryActive && !props.ordinaryPriced) missing.push(t('Ordinary price'))
  const modelLabel =
    soleInherited?.plugin_name ??
    (shared ? t('Shared price') : t('Ordinary price'))
  const showTabs =
    !scoped ||
    choices.length + Number(showModel) > 1 ||
    (shared && usesExpression && ordinaryActive)

  const incompatible = props.variants.filter((variant) => {
    if (
      variant.stale ||
      (scoped && (!variant.channel_ids?.length || !shared)) ||
      !usesExpression ||
      Object.hasOwn(props.expressions, variant.plugin_key)
    ) {
      return false
    }
    const compatible = taskExpressionCompatible(
      props.modelExpression,
      variant.usage_schema,
      variant.relay
    )
    if (compatible !== undefined) return !compatible
    return props.modelExpression === variant.effective && !variant.compatible
  })

  if (
    !props.variants.length ||
    (scoped && !active.length && !alternatives.length)
  ) {
    return props.children
  }

  return (
    <Tabs
      value={selected}
      onValueChange={(value) => setSelected(String(value))}
    >
      {scoped && (
        <div className='space-y-2'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex min-w-0 flex-wrap items-center gap-2 text-sm font-medium'>
              {current && (
                <PluginIcon
                  plugin={{
                    key: current.plugin_key,
                    name: current.plugin_name,
                    icon: current.icon,
                  }}
                  size={18}
                />
              )}
              <span className='break-all'>
                {current?.plugin_name ?? modelLabel}
              </span>
              <span className='text-muted-foreground text-xs font-normal'>
                {ids.length
                  ? t('Applicable channels')
                  : t('No active channels')}
              </span>
              {ids.map((channelId) => (
                <Badge variant='secondary' key={channelId}>
                  #{channelId}
                </Badge>
              ))}
            </div>
            {showOthers && (
              <Button
                type='button'
                variant='ghost'
                size='sm'
                aria-expanded={otherOpen}
                onClick={() => {
                  if (otherOpen) setSelected(null)
                  setOtherOpen(!otherOpen)
                }}
              >
                {otherOpen ? t('Hide other prices') : t('Other prices')}
              </Button>
            )}
          </div>
          {missing.length > 0 && (
            <p
              role='status'
              className='text-xs text-amber-700 dark:text-amber-400'
            >
              {t('Missing prices for {{names}}', { names: missing.join(', ') })}
            </p>
          )}
          {active.length + Number(ordinaryActive) > 1 && (
            <p className='text-muted-foreground text-xs'>
              {t(
                'Each request uses the price of the selected route. Editing prices does not change routing.'
              )}
            </p>
          )}
        </div>
      )}
      {showTabs && (
        <TabsList
          aria-label={t('Provider')}
          className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'
        >
          {showModel && (
            <TabsTrigger value='__model__' className='flex-none'>
              {scoped ? modelLabel : t('Default price')}
            </TabsTrigger>
          )}
          {!props.ordinaryPricing &&
            props.onConfigureOrdinaryPricing &&
            (!scoped || ordinaryActive) && (
              <TabsTrigger value='__ordinary__' className='flex-none'>
                {t('Ordinary price')}
              </TabsTrigger>
            )}
          {choices.map((variant) => (
            <TabsTrigger
              key={variant.plugin_key}
              value={variant.plugin_key}
              className='max-w-full min-w-0 flex-none'
            >
              <PluginIcon
                plugin={{
                  key: variant.plugin_key,
                  name: variant.plugin_name,
                  icon: variant.icon,
                }}
                size={16}
              />
              <span className='truncate' title={variant.plugin_name}>
                {variant.plugin_name}
              </span>
            </TabsTrigger>
          ))}
        </TabsList>
      )}
      {showModel && (
        <TabsContent value='__model__' keepMounted className='space-y-3'>
          {incompatible.length > 0 && (
            <Alert>
              <AlertDescription>
                <p>
                  {t(
                    'The model-level expression cannot be evaluated by: {{plugins}}',
                    {
                      plugins: incompatible
                        .map((variant) => variant.plugin_name)
                        .join(', '),
                    }
                  )}
                </p>
                <div className='flex flex-wrap gap-1'>
                  {incompatible.map((variant) => (
                    <Button
                      key={variant.plugin_key}
                      type='button'
                      variant='link'
                      size='sm'
                      onClick={() => setSelected(variant.plugin_key)}
                    >
                      {variant.plugin_name}
                    </Button>
                  ))}
                </div>
              </AlertDescription>
            </Alert>
          )}
          {props.children}
        </TabsContent>
      )}
      {!props.ordinaryPricing && props.onConfigureOrdinaryPricing && (
        <TabsContent value='__ordinary__' className='space-y-3'>
          <Alert>
            <AlertDescription>
              {t(
                'Set ordinary prices without changing plugin prices. Changes take effect when you save.'
              )}
            </AlertDescription>
          </Alert>
          <Button
            type='button'
            variant='outline'
            onClick={props.onConfigureOrdinaryPricing}
          >
            {t('Configure ordinary pricing')}
          </Button>
        </TabsContent>
      )}
      {choices.map((variant) => {
        const key = variant.plugin_key
        const separate = Object.hasOwn(props.expressions, key)
        if (variant.stale) {
          return (
            <TabsContent
              key={key}
              value={key}
              keepMounted
              className='space-y-3'
            >
              <Alert>
                <AlertDescription>
                  {t('This provider is unavailable for this model.')}
                </AlertDescription>
              </Alert>
              {separate && (
                <>
                  <code className='bg-muted/30 block max-h-40 overflow-auto rounded-md border p-3 text-xs break-all whitespace-pre-wrap'>
                    {props.expressions[key]}
                  </code>
                  <Button
                    type='button'
                    variant='outline'
                    onClick={() => {
                      props.onChange((current) => {
                        const next = { ...current }
                        delete next[key]
                        return next
                      })
                      setSelected(null)
                    }}
                  >
                    {t('Remove saved price')}
                  </Button>
                </>
              )}
            </TabsContent>
          )
        }
        const mapped =
          scoped &&
          variant.price_model &&
          variant.price_model !== props.modelName
        const fallback = mapped ? variant.effective : props.modelExpression
        const expression = separate ? props.expressions[key] : fallback
        // A task price with no usable default is edited directly. A blank
        // form stays absent until an amount is explicitly entered.
        const direct =
          scoped &&
          ((!props.hasModelPrice && !mapped) ||
            (!separate &&
              !shared &&
              (variant.issue ||
                (usesExpression && !mapped && props.ordinaryPricing))) ||
            (separate && props.ordinaryPricing && usesExpression))
        const split = splitBillingExprAndRequestRules(
          direct && !separate ? '' : expression
        )
        let compatible = taskExpressionCompatible(
          expression,
          variant.usage_schema,
          !separate && variant.relay
        )
        if (!separate && !usesExpression) {
          compatible = !variant.relay || Boolean(props.perCallPrice)
        } else if (
          compatible === undefined &&
          expression === variant.effective
        ) {
          compatible = variant.compatible
        }
        let modelCompatible = taskExpressionCompatible(
          props.modelExpression,
          variant.usage_schema,
          variant.relay
        )
        if (
          modelCompatible === undefined &&
          props.modelExpression === variant.effective
        ) {
          modelCompatible = variant.compatible
        }
        let inheritDescription: string | undefined = t(
          'Use model-level expression'
        )
        // The not-configured notice replaces it when the plugin cannot inherit.
        if (!usesExpression) {
          inheritDescription = compatible
            ? t('Use model-level pricing')
            : undefined
        }
        let description = !separate ? inheritDescription : undefined
        if (props.ordinaryPricing && usesExpression) {
          description = t(
            'Plugin expressions are independent from the default price.'
          )
        }
        return (
          <TabsContent key={key} value={key} keepMounted className='space-y-3'>
            {!direct && (
              <SettingsSwitchField
                controlId={`${id}-${key}`}
                checked={separate}
                disabled={Boolean(
                  separate && props.ordinaryPricing && usesExpression
                )}
                label={t('Set separately for this provider')}
                description={description}
                onCheckedChange={(checked) =>
                  props.onChange((current) => {
                    const next = { ...current }
                    if (!checked) {
                      delete next[key]
                      return next
                    }
                    next[key] =
                      usesExpression && modelCompatible
                        ? props.modelExpression
                        : generateTaskExprFromConfig(
                            createDefaultTaskVisualConfig(variant.usage_schema),
                            variant.usage_schema
                          )
                    return next
                  })
                }
              />
            )}
            {!direct && compatible === false && (
              <Alert>
                <AlertDescription>
                  {t('Not configured for this provider')}
                </AlertDescription>
              </Alert>
            )}
            {!direct && compatible === undefined && (
              <Alert>
                <AlertDescription>
                  {t('Expression compatibility will be checked when saving.')}
                </AlertDescription>
              </Alert>
            )}
            {(separate || direct) && (
              <TaskUsagePricingEditor
                key={removed[key] ?? 0}
                onRemove={
                  direct && separate
                    ? () => {
                        props.onChange((current) => {
                          const next = { ...current }
                          delete next[key]
                          return next
                        })
                        setRemoved((current) => ({
                          ...current,
                          [key]: (current[key] ?? 0) + 1,
                        }))
                      }
                    : undefined
                }
                compact={scoped}
                currency={props.currency}
                billingExpr={split.billingExpr}
                requestRuleExpr={split.requestRuleExpr}
                usageSchema={variant.usage_schema}
                usageExamples={variant.usage_examples}
                onBillingExprChange={(value) =>
                  props.onChange((current) => ({
                    ...current,
                    [key]: combineBillingExpr(
                      value,
                      splitBillingExprAndRequestRules(current[key] ?? '')
                        .requestRuleExpr
                    ),
                  }))
                }
                onRequestRuleExprChange={(value) =>
                  props.onChange((current) => ({
                    ...current,
                    [key]: combineBillingExpr(
                      splitBillingExprAndRequestRules(current[key] ?? '')
                        .billingExpr,
                      value
                    ),
                  }))
                }
              />
            )}
            {!separate &&
              !direct &&
              usesExpression &&
              (scoped && compatible ? (
                <div className='space-y-2'>
                  <p className='text-muted-foreground text-xs'>
                    {t('Use model-level expression')} · {variant.price_model}
                  </p>
                  {(!variant.price_model ||
                    variant.price_model === props.modelName) && (
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      onClick={() => setSelected('__model__')}
                    >
                      {t('Shared price')}
                    </Button>
                  )}
                </div>
              ) : (
                <code className='bg-muted/30 block max-h-40 overflow-auto rounded-md border p-3 text-xs break-all whitespace-pre-wrap'>
                  {expression}
                </code>
              ))}
          </TabsContent>
        )
      })}
    </Tabs>
  )
}

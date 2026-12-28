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
import { FILTER_ALL } from '../constants'
import type {
  BillingPluginVariant,
  BillingUsageSchema,
  PricingModel,
} from '../types'
import { compileBillingExpression } from './billing-expression/parser'
import { BILLING_VARIABLES, visitExpression } from './billing-expression/types'

export function splitPluginBillingExprKey(
  key: string
): [string, string] | null {
  const separator = key.indexOf('::')
  if (separator < 1) return null
  const plugin = key.slice(0, separator)
  const model = key.slice(separator + 2)
  if (!/^[a-z0-9][a-z0-9_-]{0,29}$/.test(plugin) || !model.trim()) return null
  return [plugin, model]
}

// Undefined means the browser parser cannot check this expression; the server
// remains authoritative for expression validation and pricing compatibility.
// Chat request quantities (token counts, bare image_count) never price a task.
// A model-level expression without u() is the chat price of a model the plugin
// also relays.
export function taskExpressionCompatible(
  expression: string,
  schema: BillingUsageSchema,
  relaysModel = false
): boolean | undefined {
  if (!expression.trim()) return false
  const compiled = compileBillingExpression(expression)
  if (compiled.status !== 'ready') return undefined
  let compatible =
    !compiled.functions.has('fixed') &&
    !usesChatQuantities(compiled.variables) &&
    (!relaysModel || compiled.functions.has('u'))
  visitExpression(compiled.ast, (node) => {
    if (node.kind !== 'call' || node.name !== 'u') return
    const key = node.args[0]
    if (
      key?.kind === 'literal' &&
      typeof key.value === 'string' &&
      !Object.hasOwn(schema, key.value)
    ) {
      compatible = false
    }
  })
  return compatible
}

// Tasks have none of them: token counts would read 0 and image_count 1. Task
// image counts come from u("image_count").
export function usesChatQuantities(variables: ReadonlySet<string>): boolean {
  return BILLING_VARIABLES.some((name) => variables.has(name))
}

export function withPluginPricing(
  model: PricingModel,
  variant: BillingPluginVariant
): PricingModel {
  return {
    ...model,
    enable_groups: variant.enable_groups ?? model.enable_groups,
    quota_type: variant.billing_mode === 'ratio' ? model.quota_type : 0,
    billing_mode: variant.billing_mode ?? 'tiered_expr',
    billing_expr: variant.billing_expr,
    billing_usage_schema: variant.billing_usage_schema,
    billing_usage_examples: variant.billing_usage_examples,
    billing_plugin_variants: undefined,
    ordinary_pricing: undefined,
  }
}

// The model-level price as ordinary requests pay it: no plugin usage facts.
export function withOrdinaryPricing(model: PricingModel): PricingModel {
  return {
    ...model,
    enable_groups: model.ordinary_pricing_groups ?? model.enable_groups,
    billing_usage_schema: undefined,
    billing_usage_examples: undefined,
    billing_plugin_variants: undefined,
    ordinary_pricing: undefined,
  }
}

// The price a model is summarised by: the model-level price when ordinary
// requests still pay it, as most requests do; otherwise its plugin prices.
export function withBasePricing(
  model: PricingModel,
  selectedGroup?: string
): PricingModel {
  const all = !selectedGroup || selectedGroup === FILTER_ALL
  if (
    model.ordinary_pricing &&
    (all ||
      !model.ordinary_pricing_groups ||
      model.ordinary_pricing_groups.includes(selectedGroup) ||
      model.ordinary_pricing_groups.includes('all'))
  ) {
    return withOrdinaryPricing(model)
  }
  if (
    all ||
    (!model.billing_plugin_variants?.length && !model.ordinary_pricing)
  ) {
    return model
  }
  const variants = (model.billing_plugin_variants ?? []).filter(
    (provider) =>
      !provider.enable_groups ||
      provider.enable_groups.includes(selectedGroup) ||
      provider.enable_groups.includes('all')
  )
  if (!variants.length) {
    // No quote applies to this group, even if a legacy per-request price exists.
    return {
      ...model,
      ordinary_pricing: undefined,
      billing_plugin_variants: undefined,
      billing_mode: undefined,
      billing_expr: undefined,
      quota_type: 0,
      model_price: undefined,
      price_unavailable: true,
    }
  }
  return {
    ...model,
    ordinary_pricing: undefined,
    billing_plugin_variants: variants,
  }
}

export function pluginExpressionsEqual(
  left: Record<string, string> = {},
  right: Record<string, string> = {}
): boolean {
  const keys = Object.keys(left)
  return (
    keys.length === Object.keys(right).length &&
    keys.every((key) => Object.hasOwn(right, key) && left[key] === right[key])
  )
}

export function pluginUsageSchema(
  model: PricingModel | undefined,
  pluginKey: string | undefined
): BillingUsageSchema | undefined {
  const variant = model?.billing_plugin_variants?.find(
    (item) => item.plugin_key === pluginKey
  )
  const archived = pluginKey
    ? model?.billing_plugin_usage_schemas?.[pluginKey]
    : undefined
  return (
    variant?.billing_usage_schema ?? archived ?? model?.billing_usage_schema
  )
}

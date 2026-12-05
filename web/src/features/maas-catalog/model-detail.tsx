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
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  Activity,
  AlertTriangle,
  Boxes,
  Calculator,
  ShieldAlert,
} from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { TitledCard } from '@/components/ui/titled-card'
import {
  estimateMaaSOperation,
  getPublicModelQoS,
  maasBillingQueryKeys,
  type EstimateMaaSOperationPayload,
} from '@/features/maas-tenant/billing-api'
import { maasQueryKeys } from '@/features/maas-tenant/query-keys'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatBillingCurrencyFromUSD,
  getCurrencyDisplay,
} from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import {
  getServerErrorMessage,
  getServerErrorSources,
} from '@/lib/server-error-message'

import { getCatalogModelCapabilities } from './api'
import type { CatalogScopeParams } from './types'

export interface MaaSModelDetailProps {
  modelId: string
  scope?: CatalogScopeParams
}

const QOS_WINDOW_MINUTES = 60

function getReasonLabel(reason: string, t: (key: string) => string): string {
  switch (reason) {
    case 'preview_revision_not_ready':
      return t('Preview revision not ready')
    case 'evidence_not_ready':
      return t('Trusted verification evidence not ready')
    case 'pricing_not_ready':
      return t('Pricing not ready')
    case 'funding_not_ready':
      return t('Funding not ready')
    case 'route_not_ready':
      return t('Route not ready')
    case 'schema_not_validated':
      return t('Schema not validated')
    case 'delivery_not_ready':
      return t('Delivery not ready')
    default:
      return reason
  }
}

function formatQoSLatency(
  value: number,
  totalRequests: number,
  locale: string | undefined
): string {
  if (totalRequests <= 0 || value <= 0) {
    return '-'
  }
  return `${formatNumber(value, locale)} ms`
}

function formatEstimateMonetaryAmount(
  quota: number,
  currency: string | undefined,
  quotaPerUnit: number | undefined,
  locale: string | undefined
): string {
  const effectiveQuotaPerUnit =
    quotaPerUnit && quotaPerUnit > 0
      ? quotaPerUnit
      : getCurrencyDisplay().config.quotaPerUnit
  const amount = quota / effectiveQuotaPerUnit
  const normalizedCurrency = currency?.trim().toUpperCase()
  if (!normalizedCurrency || normalizedCurrency === 'USD') {
    return formatBillingCurrencyFromUSD(amount, { locale })
  }
  try {
    return new Intl.NumberFormat(locale, {
      style: 'currency',
      currency: normalizedCurrency,
      currencyDisplay: 'narrowSymbol',
      minimumFractionDigits: 0,
      maximumFractionDigits: Math.abs(amount) >= 1 ? 2 : 4,
    }).format(amount)
  } catch {
    return formatBillingCurrencyFromUSD(amount, { locale })
  }
}

export function MaaSModelDetail(props: MaaSModelDetailProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const scopeKey = {
    organizationId: props.scope?.organization_id ?? null,
    projectId: props.scope?.project_id ?? null,
  }

  const [promptTokensInput, setPromptTokensInput] = React.useState('1000')
  const [completionTokensInput, setCompletionTokensInput] =
    React.useState('500')
  const [maxTokensInput, setMaxTokensInput] = React.useState('')

  const capabilitiesQuery = useQuery({
    queryKey: maasQueryKeys.catalogModelCapabilities(scopeKey, props.modelId),
    queryFn: ({ signal }) =>
      getCatalogModelCapabilities(props.modelId, props.scope, signal),
    enabled: Boolean(props.modelId),
  })

  const capabilities = capabilitiesQuery.data
  const resolvedModelId = capabilities?.model_id || props.modelId

  const qosQuery = useQuery({
    queryKey: maasBillingQueryKeys.publicModelQoS(
      scopeKey,
      resolvedModelId,
      QOS_WINDOW_MINUTES
    ),
    queryFn: ({ signal }) =>
      getPublicModelQoS(resolvedModelId, QOS_WINDOW_MINUTES, props.scope, signal),
    enabled: Boolean(capabilities && resolvedModelId),
  })

  const estimateMutation = useMutation({
    retry: false,
    mutationFn: (payload: EstimateMaaSOperationPayload) =>
      estimateMaaSOperation(payload, props.scope),
  })

  const resetEstimate = estimateMutation.reset
  React.useEffect(() => {
    resetEstimate()
  }, [
    props.modelId,
    props.scope?.organization_id,
    props.scope?.project_id,
    resetEstimate,
  ])

  if (capabilitiesQuery.isLoading) {
    return <LoadingState message={t('Loading model capabilities...')} />
  }

  if (capabilitiesQuery.isError) {
    return (
      <ErrorState
        title={t('Failed to load model details')}
        onRetry={() => {
          void capabilitiesQuery.refetch()
        }}
      />
    )
  }

  if (!capabilities) {
    return (
      <EmptyState
        title={t('Model not found')}
        description={t(
          'This model is unavailable in the current catalog view.'
        )}
      />
    )
  }

  const isProjectScoped = Boolean(props.scope?.project_id)
  const notReadyReasons = capabilities.not_ready_reasons ?? []
  const operationScenarios = capabilities.operation_scenarios ?? []
  const hasPreviewMissing = notReadyReasons.includes(
    'preview_revision_not_ready'
  )
  const hasEvidenceNotReady = notReadyReasons.includes('evidence_not_ready')

  const parsedPromptTokens = Number.parseInt(promptTokensInput.trim(), 10)
  const parsedCompletionTokens =
    completionTokensInput.trim() === ''
      ? 0
      : Number.parseInt(completionTokensInput.trim(), 10)
  const parsedMaxTokens =
    maxTokensInput.trim() === ''
      ? undefined
      : Number.parseInt(maxTokensInput.trim(), 10)

  const isEstimateFormValid =
    Number.isFinite(parsedPromptTokens) &&
    parsedPromptTokens >= 0 &&
    Number.isFinite(parsedCompletionTokens) &&
    parsedCompletionTokens >= 0 &&
    (parsedMaxTokens === undefined ||
      (Number.isFinite(parsedMaxTokens) && parsedMaxTokens >= 0))

  const handleEstimateSubmit = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!isEstimateFormValid) return
    const payload: EstimateMaaSOperationPayload = {
      model_id: resolvedModelId,
      ...(isProjectScoped && capabilities.revision_id
        ? { revision_id: capabilities.revision_id }
        : {}),
      estimated_prompt_tokens: parsedPromptTokens,
      expected_completion_tokens: parsedCompletionTokens,
      ...(parsedMaxTokens !== undefined ? { max_tokens: parsedMaxTokens } : {}),
    }
    estimateMutation.mutate(payload)
  }

  let estimateErrorMessage: string | null = null
  if (estimateMutation.isError) {
    const isPricingNotReady = getServerErrorSources(
      estimateMutation.error
    ).some((source) => source.code === 'pricing_not_ready')
    estimateErrorMessage = isPricingNotReady
      ? t('No published pricing is available for this model.')
      : getServerErrorMessage(
          estimateMutation.error,
          t('Failed to estimate cost')
        )
  }

  const renderQoSContent = () => {
    if (qosQuery.isLoading) {
      return <LoadingState message={t('Loading model QoS telemetry...')} />
    }
    if (qosQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load QoS telemetry')}
          onRetry={() => void qosQuery.refetch()}
        />
      )
    }
    const qos = qosQuery.data
    if (!qos) {
      return null
    }
    const hasTraffic = qos.total_requests > 0
    const availabilityDisplay = hasTraffic
      ? `${formatNumber(qos.availability_rate * 100, locale)}%`
      : '-'

    return (
      <div className='flex flex-col gap-3' data-testid='maas-model-qos-card'>
        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Availability Rate')}
            </div>
            <div
              className='mt-1 font-mono text-base font-semibold'
              data-testid='maas-qos-availability'
            >
              {availabilityDisplay}
            </div>
          </div>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Total Requests')}
            </div>
            <div
              className='mt-1 font-mono text-base font-semibold'
              data-testid='maas-qos-total-requests'
            >
              {formatNumber(qos.total_requests, locale)}
            </div>
          </div>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('TTFT P50 / P95')}
            </div>
            <div
              className='mt-1 font-mono text-sm font-medium'
              data-testid='maas-qos-ttft'
            >
              {formatQoSLatency(qos.ttft_p50_ms, qos.total_requests, locale)} /{' '}
              {formatQoSLatency(qos.ttft_p95_ms, qos.total_requests, locale)}
            </div>
          </div>
          <div className='rounded-lg border p-3'>
            <div className='text-muted-foreground text-xs'>
              {t('Latency P50 / P95')}
            </div>
            <div
              className='mt-1 font-mono text-sm font-medium'
              data-testid='maas-qos-latency'
            >
              {formatQoSLatency(qos.latency_p50_ms, qos.total_requests, locale)}{' '}
              /{' '}
              {formatQoSLatency(qos.latency_p95_ms, qos.total_requests, locale)}
            </div>
          </div>
        </div>
        {!hasTraffic && (
          <p
            className='text-muted-foreground text-xs'
            data-testid='maas-qos-zero-traffic'
          >
            {t('No requests recorded in the last 60 minutes.')}
          </p>
        )}
      </div>
    )
  }

  const estimateResult = estimateMutation.data ?? null

  return (
    <div className='flex flex-col gap-4'>
      <TitledCard
        title={capabilities.public_model_id || props.modelId}
        description={
          capabilities.revision_id
            ? `${t('Approved Preview Revision')}: ${capabilities.revision_id}`
            : t('No preview revision selected')
        }
        icon={<Boxes className='size-5' aria-hidden='true' />}
        action={
          <StatusBadge
            label={
              capabilities.callable ? t('Callable') : t('Not Callable')
            }
            variant={capabilities.callable ? 'success' : 'warning'}
            copyable={false}
          />
        }
      >
        <div className='flex flex-col gap-4'>
          {/* Access & Visibility Summary */}
          <div className='flex flex-wrap items-center gap-2 text-sm'>
            <Badge variant='outline'>
              {t('Catalog Visible')}:{' '}
              {capabilities.catalog_visible ? t('Yes') : t('No')}
            </Badge>
            {isProjectScoped && (
              <Badge variant='outline'>
                {t('Project Allowed')}:{' '}
                {capabilities.project_allowed ? t('Yes') : t('No')}
              </Badge>
            )}
            {capabilities.revision_id && (
              <Badge variant='secondary' data-testid='maas-preview-revision-id'>
                {capabilities.revision_id}
              </Badge>
            )}
          </div>

          {/* Preview Revision Missing Alert */}
          {hasPreviewMissing && (
            <Alert variant='destructive' data-testid='maas-preview-not-ready'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Preview revision not ready')}</AlertTitle>
              <AlertDescription>
                {t(
                  'No validated preview revision is currently assigned to this model.'
                )}
              </AlertDescription>
            </Alert>
          )}

          {/* Evidence Not Ready Alert */}
          {hasEvidenceNotReady && (
            <Alert variant='destructive' data-testid='maas-evidence-not-ready'>
              <ShieldAlert className='size-4' aria-hidden='true' />
              <AlertTitle>
                {t('Trusted verification evidence not ready')}
              </AlertTitle>
              <AlertDescription>
                {t(
                  'Effective scenarios remain empty and invocation is disabled until trusted contract verification passes.'
                )}
              </AlertDescription>
            </Alert>
          )}

          {/* All Not-Ready Reasons */}
          {notReadyReasons.length > 0 && (
            <div className='flex flex-col gap-1.5'>
              <span className='text-muted-foreground text-xs font-medium uppercase'>
                {t('Not Ready Reasons')}
              </span>
              <div className='flex flex-wrap gap-1.5'>
                {notReadyReasons.map((reason) => (
                  <Badge key={reason} variant='destructive' title={reason}>
                    {getReasonLabel(reason, t)}
                  </Badge>
                ))}
              </div>
            </div>
          )}

          {/* Effective Operation Scenarios */}
          <div className='flex flex-col gap-2'>
            <span className='text-muted-foreground text-xs font-medium uppercase'>
              {t('Effective Operation Scenarios')}
            </span>
            {operationScenarios.length > 0 ? (
              <div className='flex flex-wrap gap-1.5'>
                {operationScenarios.map((sc) => (
                  <Badge
                    key={`${sc.operation}:${sc.scenario}`}
                    variant='secondary'
                  >
                    {sc.operation}:{sc.scenario}
                  </Badge>
                ))}
              </div>
            ) : (
              <p
                data-testid='maas-empty-effective-scenarios'
                className='text-muted-foreground text-sm'
              >
                {t('No effective operation scenarios available.')}
              </p>
            )}
          </div>

          {/* Strict P1 rule: Never render an invocation entry when callable=false */}
          {!capabilities.callable && (
            <p
              data-testid='maas-invocation-disabled-note'
              className='text-muted-foreground text-xs'
            >
              {t(
                'Invocation is currently unavailable for this model in the selected scope.'
              )}
            </p>
          )}
        </div>
      </TitledCard>

      {/* Live Model QoS (60m) Card */}
      <TitledCard
        title={t('Live Model QoS (60m)')}
        description={t(
          'Customer-facing availability and latency telemetry over the last 60 minutes.'
        )}
        icon={<Activity className='size-5' aria-hidden='true' />}
      >
        {renderQoSContent()}
      </TitledCard>

      {/* Quick Cost Estimate Card */}
      <TitledCard
        title={t('Quick Cost Estimate')}
        description={t(
          'Estimate expected and worst-case quota charge before sending requests.'
        )}
        icon={<Calculator className='size-5' aria-hidden='true' />}
      >
        <div className='flex flex-col gap-4'>
          <form
            className='grid gap-3 sm:grid-cols-4 sm:items-end'
            onSubmit={handleEstimateSubmit}
          >
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-estimate-prompt-tokens'>
                {t('Prompt Tokens')}
              </Label>
              <Input
                id='maas-estimate-prompt-tokens'
                type='number'
                min={0}
                step={1}
                value={promptTokensInput}
                onChange={(event) => setPromptTokensInput(event.target.value)}
                required
              />
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-estimate-completion-tokens'>
                {t('Completion Tokens')}
              </Label>
              <Input
                id='maas-estimate-completion-tokens'
                type='number'
                min={0}
                step={1}
                value={completionTokensInput}
                onChange={(event) =>
                  setCompletionTokensInput(event.target.value)
                }
              />
            </div>
            <div className='flex flex-col gap-1.5'>
              <Label htmlFor='maas-estimate-max-tokens'>
                {t('Max Tokens (Optional)')}
              </Label>
              <Input
                id='maas-estimate-max-tokens'
                type='number'
                min={0}
                step={1}
                value={maxTokensInput}
                onChange={(event) => setMaxTokensInput(event.target.value)}
                placeholder='2048'
              />
            </div>
            <Button
              type='submit'
              disabled={estimateMutation.isPending || !isEstimateFormValid}
            >
              {t('Estimate Cost')}
            </Button>
          </form>

          {estimateErrorMessage && (
            <Alert variant='destructive' data-testid='maas-estimate-error'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Cost Estimate Unavailable')}</AlertTitle>
              <AlertDescription>{estimateErrorMessage}</AlertDescription>
            </Alert>
          )}

          {estimateResult && (
            <div
              className='grid gap-3 rounded-lg border p-3 sm:grid-cols-2 lg:grid-cols-4'
              data-testid='maas-estimate-result'
            >
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Estimated Quota')}
                </div>
                <div
                  className='mt-1'
                  data-testid='maas-estimate-estimated-quota'
                >
                  <div className='font-mono text-sm font-semibold'>
                    {formatEstimateMonetaryAmount(
                      estimateResult.estimated_quota,
                      estimateResult.currency,
                      estimateResult.quota_per_unit,
                      locale
                    )}
                  </div>
                  <div className='text-muted-foreground font-mono text-xs'>
                    {t('{{quota}} quota', {
                      quota: formatNumber(
                        estimateResult.estimated_quota,
                        locale
                      ),
                    })}
                  </div>
                </div>
              </div>
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Max Charge Quota')}
                </div>
                <div
                  className='mt-1'
                  data-testid='maas-estimate-max-charge-quota'
                >
                  <div className='font-mono text-sm font-semibold'>
                    {formatEstimateMonetaryAmount(
                      estimateResult.max_charge_quota,
                      estimateResult.currency,
                      estimateResult.quota_per_unit,
                      locale
                    )}
                  </div>
                  <div className='text-muted-foreground font-mono text-xs'>
                    {t('{{quota}} quota', {
                      quota: formatNumber(
                        estimateResult.max_charge_quota,
                        locale
                      ),
                    })}
                  </div>
                </div>
              </div>
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Sale Price Revision')}
                </div>
                <div
                  className='mt-1 font-mono text-xs font-medium'
                  data-testid='maas-estimate-sale-price-rev'
                >
                  {estimateResult.sale_price_revision_public_id ||
                    String(estimateResult.sale_price_revision_id)}
                </div>
              </div>
              <div>
                <div className='text-muted-foreground text-xs'>
                  {t('Tier')}
                </div>
                <div
                  className='mt-1 text-xs font-medium'
                  data-testid='maas-estimate-tier'
                >
                  {estimateResult.estimated_tier ||
                    estimateResult.max_charge_tier ||
                    '-'}
                </div>
              </div>
              {estimateResult.quota_per_unit > 0 && (
                <div
                  className='text-muted-foreground col-span-full border-t pt-2 text-xs'
                  data-testid='maas-estimate-rate'
                >
                  {t('Rate: {{quotaPerUnit}} quota per {{currency}}', {
                    quotaPerUnit: formatNumber(
                      estimateResult.quota_per_unit,
                      locale
                    ),
                    currency: estimateResult.currency || 'unit',
                  })}
                </div>
              )}
            </div>
          )}
        </div>
      </TitledCard>
    </div>
  )
}

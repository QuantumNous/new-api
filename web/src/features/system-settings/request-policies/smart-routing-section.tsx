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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { Activity, RefreshCw, RotateCcw } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Accordion } from '@/components/ui/accordion'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsAccordion } from '../components/settings-accordion'
import { SettingsCard } from '../components/settings-card'
import {
  SettingsControlChildren,
  SettingsSwitchField,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import type { SmartRoutingSettings, SmartRoutingStrategy } from '../types'
import { safeNumberFieldProps } from '../utils/numeric-field'
import {
  getSmartRoutingHealth,
  resetSmartRoutingHealth,
  type ResetSmartRoutingHealthRequest,
  type SmartRouteHealthItem,
} from './api'
import { useSavePolicy } from './use-save-policy'

const smartRoutingStrategies = [
  'weighted_random',
  'adaptive_ewma',
  'latency_p2c',
  'cost_first',
] as const

const createSmartRoutingSchema = (t: TFunction) =>
  z
    .object({
      smart_routing_setting: z.object({
        strategy: z.enum(smartRoutingStrategies),
        exclude_failed_channels: z.boolean(),
        circuit_breaker_enabled: z.boolean(),
        failure_threshold: z.coerce
          .number()
          .int(t('Enter a positive integer'))
          .min(1, t('Must be at least 1')),
        base_cooldown_seconds: z.coerce
          .number()
          .int(t('Enter a positive integer'))
          .min(1, t('Must be at least 1')),
        max_cooldown_seconds: z.coerce
          .number()
          .int(t('Enter a positive integer'))
          .min(1, t('Must be at least 1')),
        ewma_alpha: z.coerce
          .number()
          .gt(0, t('Must be greater than 0 and at most 1'))
          .max(1, t('Must be greater than 0 and at most 1')),
        min_explore_floor: z.coerce
          .number()
          .min(0, t('Must be between 0 and 1'))
          .max(1, t('Must be between 0 and 1')),
        degraded_success_rate: z.coerce
          .number()
          .min(0, t('Must be between 0 and 1'))
          .max(1, t('Must be between 0 and 1')),
      }),
    })
    .superRefine((values, ctx) => {
      if (
        values.smart_routing_setting.max_cooldown_seconds <
        values.smart_routing_setting.base_cooldown_seconds
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['smart_routing_setting', 'max_cooldown_seconds'],
          message: t(
            'Max cooldown must be greater than or equal to base cooldown'
          ),
        })
      }
    })

type SmartRoutingSchema = ReturnType<typeof createSmartRoutingSchema>
type SmartRoutingFormValues = z.output<SmartRoutingSchema>
type SmartRoutingFormInput = z.input<SmartRoutingSchema>

type SmartRoutingSectionProps = {
  defaultValues: SmartRoutingSettings
}

function normalizeStrategy(value?: string): SmartRoutingStrategy {
  if (
    value === 'adaptive_ewma' ||
    value === 'latency_p2c' ||
    value === 'cost_first'
  ) {
    return value
  }
  return 'weighted_random'
}

function buildFormDefaults(
  defaults: SmartRoutingSettings
): SmartRoutingFormInput {
  return {
    smart_routing_setting: {
      strategy: normalizeStrategy(defaults['smart_routing_setting.strategy']),
      exclude_failed_channels:
        defaults['smart_routing_setting.exclude_failed_channels'],
      circuit_breaker_enabled:
        defaults['smart_routing_setting.circuit_breaker_enabled'],
      failure_threshold: defaults['smart_routing_setting.failure_threshold'],
      base_cooldown_seconds:
        defaults['smart_routing_setting.base_cooldown_seconds'],
      max_cooldown_seconds:
        defaults['smart_routing_setting.max_cooldown_seconds'],
      ewma_alpha: defaults['smart_routing_setting.ewma_alpha'],
      min_explore_floor: defaults['smart_routing_setting.min_explore_floor'],
      degraded_success_rate:
        defaults['smart_routing_setting.degraded_success_rate'],
    },
  }
}

function normalizeDefaults(
  defaults: SmartRoutingSettings
): SmartRoutingSettings {
  return {
    'smart_routing_setting.strategy': normalizeStrategy(
      defaults['smart_routing_setting.strategy']
    ),
    'smart_routing_setting.exclude_failed_channels':
      defaults['smart_routing_setting.exclude_failed_channels'],
    'smart_routing_setting.circuit_breaker_enabled':
      defaults['smart_routing_setting.circuit_breaker_enabled'],
    'smart_routing_setting.failure_threshold':
      defaults['smart_routing_setting.failure_threshold'],
    'smart_routing_setting.base_cooldown_seconds':
      defaults['smart_routing_setting.base_cooldown_seconds'],
    'smart_routing_setting.max_cooldown_seconds':
      defaults['smart_routing_setting.max_cooldown_seconds'],
    'smart_routing_setting.ewma_alpha':
      defaults['smart_routing_setting.ewma_alpha'],
    'smart_routing_setting.min_explore_floor':
      defaults['smart_routing_setting.min_explore_floor'],
    'smart_routing_setting.degraded_success_rate':
      defaults['smart_routing_setting.degraded_success_rate'],
  }
}

function normalizeFormValues(
  values: SmartRoutingFormValues
): SmartRoutingSettings {
  return {
    'smart_routing_setting.strategy': values.smart_routing_setting.strategy,
    'smart_routing_setting.exclude_failed_channels':
      values.smart_routing_setting.exclude_failed_channels,
    'smart_routing_setting.circuit_breaker_enabled':
      values.smart_routing_setting.circuit_breaker_enabled,
    'smart_routing_setting.failure_threshold':
      values.smart_routing_setting.failure_threshold,
    'smart_routing_setting.base_cooldown_seconds':
      values.smart_routing_setting.base_cooldown_seconds,
    'smart_routing_setting.max_cooldown_seconds':
      values.smart_routing_setting.max_cooldown_seconds,
    'smart_routing_setting.ewma_alpha': values.smart_routing_setting.ewma_alpha,
    'smart_routing_setting.min_explore_floor':
      values.smart_routing_setting.min_explore_floor,
    'smart_routing_setting.degraded_success_rate':
      values.smart_routing_setting.degraded_success_rate,
  }
}

function strategyMeta(
  t: TFunction,
  strategy: SmartRoutingStrategy
): { label: string; description: string } {
  switch (strategy) {
    case 'adaptive_ewma':
      return {
        label: t('Adaptive EWMA'),
        description: t(
          'Balances channel weight with live EWMA latency and success rate.'
        ),
      }
    case 'latency_p2c':
      return {
        label: t('Latency P2C'),
        description: t(
          'Samples two candidate channels and routes to the faster, healthier one.'
        ),
      }
    case 'cost_first':
      return {
        label: t('Cost first'),
        description: t(
          'Prefers lower-cost healthy channels while guarding against slow upstreams.'
        ),
      }
    default:
      return {
        label: t('Weighted random'),
        description: t(
          'Classic priority and weight selection without dynamic latency scoring.'
        ),
      }
  }
}

function healthStateMeta(
  t: TFunction,
  state: string
): { label: string; variant: StatusVariant } {
  switch (state) {
    case 'open':
      return { label: t('Open'), variant: 'danger' }
    case 'half_open':
      return { label: t('Half-open'), variant: 'warning' }
    default:
      return { label: t('Closed'), variant: 'success' }
  }
}

function formatHealthTimestamp(value?: number | string | null): string {
  if (value == null || value === '' || value === 0) return '-'
  if (typeof value === 'number') {
    if (value <= 0) return '-'
    const unit = value > 1e12 ? 'milliseconds' : 'seconds'
    return formatTimestampToDate(value, unit)
  }
  const parsed = dayjs(value)
  if (!parsed.isValid()) return '-'
  return parsed.format('YYYY-MM-DD HH:mm:ss')
}

export function SmartRoutingSection(props: SmartRoutingSectionProps) {
  const { t } = useTranslation()
  const updateOption = useSavePolicy()
  const schema = useMemo(() => createSmartRoutingSchema(t), [t])
  const baselineRef = useRef<SmartRoutingSettings>(
    normalizeDefaults(props.defaultValues)
  )

  const formDefaults = useMemo(
    () => buildFormDefaults(props.defaultValues),
    [props.defaultValues]
  )

  const form = useForm<SmartRoutingFormInput, unknown, SmartRoutingFormValues>({
    resolver: zodResolver(schema),
    defaultValues: formDefaults,
  })

  useResetForm(form, formDefaults)
  useEffect(() => {
    baselineRef.current = normalizeDefaults(props.defaultValues)
  }, [props.defaultValues])

  const circuitBreakerEnabled = useWatch({
    control: form.control,
    name: 'smart_routing_setting.circuit_breaker_enabled',
  })

  const onSubmit = async (values: SmartRoutingFormValues) => {
    const normalized = normalizeFormValues(values)
    const updates = (
      Object.keys(normalized) as Array<keyof SmartRoutingSettings>
    ).filter((key) => normalized[key] !== baselineRef.current[key])

    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    try {
      await updateOption.mutateAsync(
        Object.fromEntries(updates.map((key) => [key, String(normalized[key])]))
      )
      baselineRef.current = normalized
    } catch (error) {
      handleServerError(error)
    }
  }

  const submit = form.handleSubmit(onSubmit)

  return (
    <SettingsSection title={t('Smart routing')}>
      <Form {...form}>
        <div className='min-w-0 space-y-5'>
          <SettingsPageFormActions
            onSave={submit}
            isSaving={updateOption.isPending || form.formState.isSubmitting}
          />

          <div className='min-w-0 space-y-4'>
            <SettingsCard
              title={t('Routing strategy')}
              description={t(
                'Choose how requests select upstream channels within the highest priority tier.'
              )}
              className='shadow-none'
            >
              <FormField
                control={form.control}
                name='smart_routing_setting.strategy'
                render={({ field }) => (
                  <FormItem>
                    <FormControl>
                      <RadioGroup
                        aria-label={t('Routing strategy')}
                        value={field.value || 'weighted_random'}
                        onValueChange={field.onChange}
                        className='grid gap-2 sm:grid-cols-2'
                      >
                        {smartRoutingStrategies.map((strategy) => {
                          const meta = strategyMeta(t, strategy)
                          return (
                            <div key={strategy} className='rounded-lg border'>
                              <Label
                                htmlFor={`smart-routing-strategy-${strategy}`}
                                className='hover:bg-muted/30 flex h-full cursor-pointer items-start gap-3 rounded-lg px-4 py-3 font-normal'
                              >
                                <RadioGroupItem
                                  id={`smart-routing-strategy-${strategy}`}
                                  aria-labelledby={`smart-routing-strategy-${strategy}-label`}
                                  aria-describedby={`smart-routing-strategy-${strategy}-desc`}
                                  value={strategy}
                                  className='mt-0.5'
                                  onClick={() => field.onChange(strategy)}
                                />
                                <span className='flex min-w-0 flex-col gap-1'>
                                  <span
                                    id={`smart-routing-strategy-${strategy}-label`}
                                    className='text-sm font-medium'
                                  >
                                    {meta.label}
                                  </span>
                                  <span
                                    id={`smart-routing-strategy-${strategy}-desc`}
                                    className='text-muted-foreground text-xs font-normal'
                                  >
                                    {meta.description}
                                  </span>
                                </span>
                              </Label>
                            </div>
                          )
                        })}
                      </RadioGroup>
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='smart_routing_setting.exclude_failed_channels'
                render={({ field }) => (
                  <SettingsSwitchField
                    controlId='smart_routing_setting.exclude_failed_channels'
                    className='mt-4'
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    label={t('Exclude failed channels during retries')}
                    description={t(
                      'Skip channels that already failed for the current request before retrying.'
                    )}
                  />
                )}
              />
            </SettingsCard>

            <SettingsCard
              title={t('Circuit breaker')}
              description={t(
                'Temporarily isolate repeatedly failing channel-model routes and probe recovery automatically.'
              )}
              className='shadow-none'
            >
              <FormField
                control={form.control}
                name='smart_routing_setting.circuit_breaker_enabled'
                render={({ field }) => (
                  <SettingsSwitchField
                    controlId='smart_routing_setting.circuit_breaker_enabled'
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    label={t('Enable circuit breaker')}
                    description={t(
                      'Open the circuit after consecutive upstream failures and back off exponentially.'
                    )}
                  />
                )}
              />

              <SettingsControlChildren
                role='group'
                aria-label={t('Circuit breaker thresholds')}
                className='mt-3'
              >
                <div className='grid gap-4 sm:grid-cols-3'>
                  <FormField
                    control={form.control}
                    name='smart_routing_setting.failure_threshold'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Failure threshold')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            disabled={!circuitBreakerEnabled}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Consecutive failures required to open the circuit.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='smart_routing_setting.base_cooldown_seconds'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Base cooldown (seconds)')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            disabled={!circuitBreakerEnabled}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Initial cooldown duration before allowing a half-open probe.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='smart_routing_setting.max_cooldown_seconds'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Max cooldown (seconds)')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            disabled={!circuitBreakerEnabled}
                            {...safeNumberFieldProps(field)}
                          />
                        </FormControl>
                        <FormDescription>
                          {t('Upper cap for exponential cooldown backoff.')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </div>
              </SettingsControlChildren>

              <Accordion className='mt-4'>
                <SettingsAccordion
                  value='smart-routing-advanced'
                  title={t('EWMA & scoring parameters')}
                  keepMounted
                >
                  <div className='grid gap-4 sm:grid-cols-3'>
                    <FormField
                      control={form.control}
                      name='smart_routing_setting.ewma_alpha'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('EWMA smoothing (alpha)')}</FormLabel>
                          <FormControl>
                            <Input
                              type='number'
                              min={0.01}
                              max={1}
                              step={0.05}
                              {...safeNumberFieldProps(field)}
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Weight of new observations (0 < alpha <= 1). Higher reacts faster.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='smart_routing_setting.min_explore_floor'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Minimum explore floor')}</FormLabel>
                          <FormControl>
                            <Input
                              type='number'
                              min={0}
                              max={1}
                              step={0.01}
                              {...safeNumberFieldProps(field)}
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Minimum weight share (0-1) kept for slower channels to detect recovery.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='smart_routing_setting.degraded_success_rate'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Degraded success rate')}</FormLabel>
                          <FormControl>
                            <Input
                              type='number'
                              min={0}
                              max={1}
                              step={0.05}
                              {...safeNumberFieldProps(field)}
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Success rate threshold (0-1) below which a route is treated as degraded.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </div>
                </SettingsAccordion>
              </Accordion>
            </SettingsCard>

            <SmartRoutingHealthPanel />
          </div>
        </div>
      </Form>
    </SettingsSection>
  )
}

function SmartRoutingHealthPanel() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const [confirmResetAllOpen, setConfirmResetAllOpen] = useState(false)

  const healthQuery = useQuery({
    queryKey: ['smart-routing-health'],
    queryFn: getSmartRoutingHealth,
    refetchInterval: 15000,
  })

  const resetMutation = useMutation({
    mutationFn: (payload?: ResetSmartRoutingHealthRequest) =>
      resetSmartRoutingHealth(payload),
    onSuccess: (data) => {
      void queryClient.invalidateQueries({
        queryKey: ['smart-routing-health'],
      })
      toast.success(
        t('Reset {{count}} smart routing health entries', {
          count: data?.cleared ?? 0,
        })
      )
      setConfirmResetAllOpen(false)
    },
    onError: (error) => {
      handleServerError(error)
    },
    meta: { errorToast: false },
  })

  const items = healthQuery.data ?? []

  let body: ReactNode
  if (healthQuery.isPending) {
    body = <LoadingState />
  } else if (healthQuery.isError) {
    body = (
      <ErrorState
        title={t('Failed to load smart routing health')}
        onRetry={() => void healthQuery.refetch()}
      />
    )
  } else if (items.length === 0) {
    body = (
      <EmptyState
        icon={Activity}
        title={t('No smart routing metrics yet')}
        description={t(
          'Metrics appear here after requests are routed through upstream channels.'
        )}
        bordered
        className='min-h-[180px]'
      />
    )
  } else {
    body = (
      <div className='rounded-lg border'>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('Channel')}</TableHead>
              <TableHead>{t('Model')}</TableHead>
              <TableHead>{t('Status')}</TableHead>
              <TableHead className='text-right'>{t('EWMA TTFT')}</TableHead>
              <TableHead className='text-right'>{t('EWMA TPS')}</TableHead>
              <TableHead className='text-right'>{t('Success rate')}</TableHead>
              <TableHead className='text-right'>{t('Samples')}</TableHead>
              <TableHead className='text-right'>{t('Failures')}</TableHead>
              <TableHead>{t('Cooldown until')}</TableHead>
              <TableHead>{t('Last updated')}</TableHead>
              <TableHead className='text-right'>{t('Actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((item: SmartRouteHealthItem) => {
              const state = healthStateMeta(t, item.state)
              const channelLabel = item.channel_name
                ? `${item.channel_name} (#${item.channel_id})`
                : `#${item.channel_id}`
              return (
                <TableRow key={`${item.channel_id}:${item.model}`}>
                  <TableCell>{channelLabel}</TableCell>
                  <TableCell className='font-mono text-xs'>
                    {item.model}
                  </TableCell>
                  <TableCell>
                    <StatusBadge
                      label={state.label}
                      variant={state.variant}
                      copyable={false}
                    />
                  </TableCell>
                  <TableCell className='text-right'>
                    {item.ewma_ttft_ms > 0
                      ? `${formatNumber(item.ewma_ttft_ms, locale)} ms`
                      : '-'}
                  </TableCell>
                  <TableCell className='text-right'>
                    {item.ewma_tps > 0
                      ? `${formatNumber(item.ewma_tps, locale)} tok/s`
                      : '-'}
                  </TableCell>
                  <TableCell className='text-right'>
                    {`${formatNumber(item.ewma_success_rate * 100, locale)}%`}
                  </TableCell>
                  <TableCell className='text-right'>
                    {formatNumber(item.sample_count, locale)}
                  </TableCell>
                  <TableCell className='text-right'>
                    {formatNumber(item.consecutive_failures, locale)}
                  </TableCell>
                  <TableCell>{formatHealthTimestamp(item.open_until)}</TableCell>
                  <TableCell>
                    {formatHealthTimestamp(item.last_updated)}
                  </TableCell>
                  <TableCell className='text-right'>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      disabled={resetMutation.isPending}
                      onClick={() =>
                        resetMutation.mutate({
                          channel_id: item.channel_id,
                          model: item.model,
                        })
                      }
                    >
                      <RotateCcw className='size-3.5' aria-hidden='true' />
                      {t('Reset')}
                    </Button>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
    )
  }

  return (
    <SettingsCard
      title={t('Smart routing health')}
      description={t(
        'Live per-channel, per-model latency, success rate, and circuit-breaker status.'
      )}
      className='shadow-none'
    >
      <div className='mb-4 flex flex-wrap items-center justify-between gap-2'>
        <p className='text-muted-foreground text-xs'>
          {t('Tracked routes: {{count}}', {
            count: formatNumber(items.length, locale),
          })}
        </p>
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => void healthQuery.refetch()}
            disabled={healthQuery.isFetching}
          >
            <RefreshCw
              className={
                healthQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'
              }
              aria-hidden='true'
            />
            {t('Refresh')}
          </Button>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => setConfirmResetAllOpen(true)}
            disabled={items.length === 0 || resetMutation.isPending}
          >
            <RotateCcw className='size-3.5' aria-hidden='true' />
            {t('Reset all')}
          </Button>
        </div>
      </div>

      {body}

      <ConfirmDialog
        open={confirmResetAllOpen}
        onOpenChange={setConfirmResetAllOpen}
        title={t('Reset all smart routing health?')}
        desc={t(
          'This clears all in-memory latency metrics and closes open circuits for every channel and model.'
        )}
        confirmText={t('Reset all')}
        destructive
        isLoading={resetMutation.isPending}
        handleConfirm={() => resetMutation.mutate({})}
      />
    </SettingsCard>
  )
}

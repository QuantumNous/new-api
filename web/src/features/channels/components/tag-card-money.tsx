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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { dotColorMap } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency, getCurrencyLabel } from '@/lib/currency'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { CHANNEL_STATUS, CHANNEL_STATUS_CONFIG } from '../constants'
import type { TagChannelSummary } from '../lib/tag-summary'
import type { Channel } from '../types'
import { TagPopoverCopyName, TagPopoverWheelGuard } from './tag-card-popover'

const SENSITIVE_MASK = '••••'
const MAX_INLINE_CHARS = 10
const TOOLTIP_DELAY_MS = 100
const FIELD_LABEL_CLASS =
  'text-muted-foreground text-[11px] font-medium select-none'
const V2_POPOVER_SURFACE_CLASS =
  'gap-2 p-3 text-[13px] leading-[1.45] shadow-[0_4px_14px_rgba(33,37,44,0.10)] dark:shadow-[0_4px_14px_rgba(0,0,0,0.4)]'

function maskAmount(value: string, sensitiveVisible: boolean): string {
  if (value === '-') return '-'
  return sensitiveVisible ? value : SENSITIVE_MASK
}

function useTagUsedDisplay(summary: TagChannelSummary) {
  const { i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const currencyConfig = useSystemConfigStore((s) => s.config.currency)

  const precise = useMemo(
    () => ({
      digitsLarge: 2,
      digitsSmall: 4,
      abbreviate: false,
      showSymbol: true,
      locale,
    }),
    [locale]
  )
  const compact = useMemo(
    () => ({
      compact: true,
      locale,
      showSymbol: true,
    }),
    [locale]
  )

  const tokenSuffix =
    currencyConfig.quotaDisplayType === 'TOKENS' &&
    getCurrencyLabel() === 'Tokens'
      ? ' Tokens'
      : ''
  const withSuffix = (value: string) =>
    tokenSuffix && value !== '-' ? `${value}${tokenSuffix}` : value

  const usedFull = withSuffix(
    formatQuotaWithCurrency(summary.usedQuota, precise)
  )
  const usedDisplay =
    usedFull.length > MAX_INLINE_CHARS
      ? withSuffix(formatQuotaWithCurrency(summary.usedQuota, compact))
      : usedFull

  const formatRowQuota = (quota: number) =>
    withSuffix(formatQuotaWithCurrency(quota, precise))

  return {
    usedDisplay,
    usedFull,
    formatRowQuota,
  }
}

export type TagCardUsedFieldProps = {
  channels: Channel[]
  summary: TagChannelSummary
  sensitiveVisible: boolean
}

/**
 * Clean native `<dl>` field for cumulative Used quota with a V2 hover popover
 * showing per-channel breakdowns.
 */
export function TagCardUsedField(props: TagCardUsedFieldProps) {
  const { t } = useTranslation()
  const used = useTagUsedDisplay(props.summary)

  const usedCellDisplay = maskAmount(used.usedDisplay, props.sensitiveVisible)
  const usedExactShown = maskAmount(used.usedFull, props.sensitiveVisible)

  const usedRanking = useMemo(() => {
    const sorted = [...props.channels].sort(
      (a, b) => (b.used_quota || 0) - (a.used_quota || 0) || a.id - b.id
    )
    let activeCount = 0
    for (const ch of sorted) {
      if ((ch.used_quota || 0) > 0) activeCount += 1
    }
    return {
      sorted,
      activeCount,
      zeroCount: sorted.length - activeCount,
    }
  }, [props.channels])

  return (
    <div className='flex min-w-0 flex-col gap-0.5'>
      <dt className={FIELD_LABEL_CLASS}>{t('Used')}</dt>
      <dd className='-ml-1.5 min-w-0'>
        <Popover>
          <PopoverTrigger
            openOnHover
            delay={TOOLTIP_DELAY_MS}
            render={
              <Button
                variant='ghost'
                size='xs'
                aria-label={`${t('Used')}: ${usedCellDisplay}`}
                className='h-6 max-w-full min-w-6 justify-start px-1.5 text-sm font-semibold tabular-nums'
              />
            }
          >
            <span className='truncate'>{usedCellDisplay}</span>
          </PopoverTrigger>
          <PopoverContent
            align='end'
            className={cn('w-max max-w-96 min-w-72', V2_POPOVER_SURFACE_CLASS)}
          >
            <TagPopoverWheelGuard className='gap-2'>
              <PopoverHeader className='flex-row items-baseline justify-between gap-4'>
                <PopoverTitle className='text-[13px] font-bold'>
                  {t('Used')}
                </PopoverTitle>
                <PopoverDescription className='text-[11px] leading-snug'>
                  {t('Counted {{counted}}/{{total}} channels', {
                    counted: props.summary.total,
                    total: props.summary.total,
                  })}
                </PopoverDescription>
              </PopoverHeader>
              <div className='flex items-baseline justify-between gap-4'>
                <span className='text-muted-foreground'>
                  {t('Total:', { nsSeparator: false })}
                </span>
                <span className='text-right font-semibold tabular-nums select-text'>
                  {usedExactShown}
                </span>
              </div>
              <Separator className='opacity-60' />
              {!props.sensitiveVisible ? (
                <p className='text-muted-foreground text-[11px]'>
                  {usedRanking.zeroCount > 0
                    ? t(
                        '{{active}} channels with usage, {{zero}} with 0 (details hidden)',
                        {
                          active: usedRanking.activeCount,
                          zero: usedRanking.zeroCount,
                        }
                      )
                    : t('{{active}} channels with usage (details hidden)', {
                        active: usedRanking.activeCount,
                      })}
                </p>
              ) : (
                <dl
                  data-popover-scroll
                  className='-mr-3 grid max-h-56 grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 overflow-y-auto overscroll-contain pr-3.5 tabular-nums'
                >
                  {usedRanking.sorted.map((ch) => {
                    const cfg =
                      CHANNEL_STATUS_CONFIG[
                        ch.status as keyof typeof CHANNEL_STATUS_CONFIG
                      ] ?? CHANNEL_STATUS_CONFIG[CHANNEL_STATUS.UNKNOWN]
                    const rowVal = used.formatRowQuota(ch.used_quota || 0)
                    return (
                      <div key={ch.id} className='contents'>
                        <dt className='flex min-w-0 items-center gap-1.5'>
                          <span
                            className={cn(
                              'size-2 shrink-0 rounded-full',
                              dotColorMap[cfg.variant]
                            )}
                            title={t(cfg.label)}
                          />
                          <TagPopoverCopyName
                            text={ch.name}
                            className='text-muted-foreground text-[13px] font-normal'
                          />
                        </dt>
                        <dd className='text-foreground text-right text-[13px] font-semibold'>
                          {rowVal}
                        </dd>
                      </div>
                    )
                  })}
                </dl>
              )}
            </TagPopoverWheelGuard>
          </PopoverContent>
        </Popover>
      </dd>
    </div>
  )
}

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
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import {
  StreamTpsCell,
  TimingMetricsCell,
} from '@/features/usage-logs/components/timing-metrics-cell'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { getOutcomeConfig, POOL_LOG_OUTCOME_OK } from '../constants'
import { formatListCostUSD } from '../lib/format'
import { usePoolLogsView } from '../lib/view-state'
import type { PoolRequestLog } from '../types'

export function ChannelCell(props: { log: PoolRequestLog }) {
  const { compact } = usePoolLogsView()
  const log = props.log
  return (
    <div className='flex max-w-[160px] flex-col gap-0.5'>
      <StatusBadge
        label={`#${log.channel_id}`}
        autoColor={String(log.channel_id)}
        copyText={String(log.channel_id)}
        size='sm'
        showDot={false}
        className='w-fit font-mono'
      />
      {!compact && log.channel_name && (
        <span
          className='text-muted-foreground/70 truncate [font-family:var(--font-body)] !text-xs'
          title={log.channel_name}
        >
          {log.channel_name}
        </span>
      )}
    </div>
  )
}

export function OutcomeBadge(props: { outcome: string }) {
  const { t } = useTranslation()
  const config = getOutcomeConfig(props.outcome)
  return (
    <StatusBadge
      label={config.labelKey ? t(config.labelKey) : props.outcome || '-'}
      variant={config.variant}
      size='sm'
      copyable={false}
      className='!text-xs [&_span]:!text-xs'
    />
  )
}

export function TimingCell(props: { log: PoolRequestLog }) {
  const { compact } = usePoolLogsView()
  return (
    <TimingMetricsCell
      useTimeSec={props.log.latency_ms / 1000}
      completionTokens={props.log.output_tokens}
      frtMs={props.log.ttft_ms}
      isStream={props.log.stream}
      compact={compact}
    />
  )
}

export function StreamCell(props: { log: PoolRequestLog }) {
  const { compact } = usePoolLogsView()
  const log = props.log
  const seconds = log.latency_ms / 1000
  return (
    <StreamTpsCell
      isStream={log.stream}
      compact={compact}
      tokensPerSecond={
        seconds > 0 && log.output_tokens > 0
          ? log.output_tokens / seconds
          : null
      }
    />
  )
}

export function TokensCell(props: { value: number }) {
  const { i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <span
      className={cn(
        'font-mono text-xs tabular-nums',
        !props.value && 'text-muted-foreground/60'
      )}
    >
      {formatNumber(props.value || 0, locale)}
    </span>
  )
}

export function CostCell(props: { value: number }) {
  const { i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <span className='font-mono text-xs font-medium tabular-nums'>
      {formatListCostUSD(props.value, locale)}
    </span>
  )
}

export function DetailsToggleCell(props: { log: PoolRequestLog }) {
  const { t } = useTranslation()
  const { isExpanded, toggleExpanded } = usePoolLogsView()
  const log = props.log
  const expanded = isExpanded(log.id)
  const failed = log.outcome !== POOL_LOG_OUTCOME_OK
  const preview = failed
    ? log.error_type || log.outcome
    : log.finish_reason || ''

  return (
    <button
      type='button'
      className='group flex max-w-[200px] items-center gap-1 text-left text-xs'
      aria-expanded={expanded}
      aria-label={expanded ? t('Collapse details') : t('Expand details')}
      onClick={() => toggleExpanded(log.id)}
    >
      <ChevronDown
        aria-hidden
        className={cn(
          'text-muted-foreground size-3.5 shrink-0 transition-transform duration-200',
          expanded && 'rotate-180'
        )}
      />
      {preview ? (
        <span
          className={cn(
            'truncate leading-snug group-hover:underline',
            failed ? 'text-red-600 dark:text-red-400' : 'text-foreground'
          )}
        >
          {preview}
        </span>
      ) : (
        <span className='text-muted-foreground/40'>—</span>
      )}
    </button>
  )
}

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
import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatDurationSeconds,
  formatNumber,
  formatTimestampToDate,
} from '@/lib/format'
import { resolveLocalizedText } from '@/lib/localized-text'
import { cn } from '@/lib/utils'

import {
  getBalanceWindowPercent,
  getBalanceWindowTone,
  type BalanceWindowTone,
} from '../lib/channel-balance'
import type { ChannelBalanceWindow } from '../types'

const TONE_TEXT_CLASS: Record<BalanceWindowTone, string> = {
  neutral: 'text-muted-foreground',
  info: 'text-info',
  warning: 'text-warning',
  danger: 'text-destructive',
}

export type BalanceWindowCardProps = {
  window: ChannelBalanceWindow
  /** Unix seconds. */
  now: number
}

export function BalanceWindowCard(props: BalanceWindowCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const window = props.window
  const percent = getBalanceWindowPercent(window)
  const tone = getBalanceWindowTone(percent)
  const title = resolveLocalizedText(window.name, i18n.language) || t('Limit')
  const percentText = percent === null ? '-' : `${percent}%`
  const progress = percent === null ? 0 : Math.min(100, Math.max(0, percent))

  return (
    <Card size='sm' className='gap-0 py-0'>
      <CardHeader className='p-3 pb-2'>
        <div className='flex items-start justify-between gap-3'>
          <CardTitle className='min-w-0 text-sm font-semibold'>
            {title}
          </CardTitle>
          <div className='shrink-0 text-right'>
            <div
              className={cn(
                'text-xl leading-none font-semibold tabular-nums',
                TONE_TEXT_CLASS[tone]
              )}
            >
              {percentText}
            </div>
            <div className='text-muted-foreground mt-1 text-[11px]'>
              {t('Used')}
            </div>
          </div>
        </div>
      </CardHeader>
      <CardContent className='p-3 pt-0'>
        <Progress
          value={progress}
          aria-label={`${title}: ${percentText}`}
          className='mt-1'
        />
        <div className='mt-3 text-xs tabular-nums'>
          {formatNumber(window.used, locale)} /{' '}
          {formatNumber(window.limit, locale)}
          {window.unit ? ` ${window.unit}` : ''}
        </div>
        {window.resetAt ? (
          <div className='mt-3 grid grid-cols-1 gap-2 text-xs sm:grid-cols-2'>
            <div className='min-w-0'>
              <div className='text-muted-foreground text-[11px]'>
                {t('Reset at:')}
              </div>
              <div className='break-all tabular-nums'>
                {formatTimestampToDate(window.resetAt)}
              </div>
            </div>
            <div className='min-w-0 sm:text-right'>
              <div className='text-muted-foreground text-[11px]'>
                {t('Resets in:')}
              </div>
              <div className='tabular-nums'>
                {formatDurationSeconds(window.resetAt - props.now, t)}
              </div>
            </div>
          </div>
        ) : null}
      </CardContent>
    </Card>
  )
}

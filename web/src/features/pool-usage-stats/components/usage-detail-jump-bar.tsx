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
import { Cancel01Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import type { UsageDetailJump } from '../types'

/**
 * What is left of a stats row opened in the Details tab once the user
 * removed some of its filters.
 */
export type UsageDetailFilter = Partial<Omit<UsageDetailJump, 'source'>> &
  Pick<UsageDetailJump, 'source'>

function Chip(props: {
  label: string
  removeLabel: string
  onRemove: () => void
}) {
  return (
    <span className='bg-primary/10 text-primary inline-flex items-center gap-1 rounded-full py-0.5 ps-2.5 pe-1 text-xs'>
      {props.label}
      <button
        type='button'
        className='hover:bg-primary/15 rounded-full p-0.5'
        aria-label={props.removeLabel}
        onClick={props.onRemove}
      >
        <HugeiconsIcon icon={Cancel01Icon} className='size-3' />
      </button>
    </span>
  )
}

/**
 * Above the Details tab after a stats row was opened: the filters it
 * brought, a way back, and why a backfilled row has no requests to show.
 */
export function UsageDetailJumpBar(props: {
  filter: UsageDetailFilter
  onChange: (filter: UsageDetailFilter | null) => void
  onBack: () => void
}) {
  const { t } = useTranslation()
  const filter = props.filter
  const keyLabel = filter.channelName
    ? `Key #${filter.channelId} ${filter.channelName}`
    : `Key #${filter.channelId}`
  return (
    <div className='flex flex-col gap-2 pb-2' data-testid='usage-detail-jump'>
      <div className='flex flex-wrap items-center gap-2 text-xs'>
        <span className='text-muted-foreground'>
          {t('Filters from usage stats:')}
        </span>
        {filter.channelId !== undefined && (
          <Chip
            label={keyLabel}
            removeLabel={t('Remove the key filter')}
            onRemove={() =>
              props.onChange({
                ...filter,
                channelId: undefined,
                channelName: undefined,
              })
            }
          />
        )}
        {filter.start !== undefined && (
          <Chip
            label={t('Period {{period}}', { period: filter.periodLabel })}
            removeLabel={t('Remove the period filter')}
            onRemove={() =>
              props.onChange({
                ...filter,
                start: undefined,
                end: undefined,
                periodLabel: undefined,
              })
            }
          />
        )}
        <Button
          variant='ghost'
          size='sm'
          className='h-6 text-xs'
          onClick={() => props.onChange(null)}
        >
          {t('Clear filters', { context: 'poolUsage' })}
        </Button>
        <span className='flex-1' />
        <Button
          variant='link'
          size='sm'
          className='h-6 text-xs'
          onClick={props.onBack}
        >
          {t('← Back to usage stats')}
        </Button>
      </div>
      {filter.source === 'backfill' && (
        <div
          className='rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-100'
          role='status'
        >
          {t('Backfilled data has no per-request details.')}
        </div>
      )}
      {filter.source === 'mixed' && (
        <div
          className='rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-100'
          role='status'
        >
          {t(
            'This period is partly backfilled; the backfilled part has no per-request details.'
          )}
        </div>
      )}
    </div>
  )
}

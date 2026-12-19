import { useQuery } from '@tanstack/react-query'
/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { ChevronLeft, ChevronRight, List, Search } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { formatQuota } from '@/lib/format'

import { getReferralRewards } from '../../api'
import { formatTimestamp } from '../../lib/billing'
import type { ReferralRewardRecord } from '../../types'

interface ReferralRewardsDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  admin?: boolean
}

export function ReferralRewardsDialog({
  open,
  onOpenChange,
  admin = false,
}: ReferralRewardsDialogProps) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [keyword, setKeyword] = useState('')
  const pageSize = 20
  const query = useQuery({
    queryKey: ['referral-rewards', admin, page, keyword],
    queryFn: () => getReferralRewards(page, pageSize, admin, keyword),
    enabled: open,
    placeholderData: (previous) => previous,
  })
  const data = query.data?.data
  const records = data?.items ?? []
  const total = data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  const getSourceLabel = (record: ReferralRewardRecord) => {
    if (record.source_type === 'redemption') {
      return `${t('Redemption Code')} #${record.redemption_id}`
    }
    return record.trade_no || `#${record.top_up_id}`
  }

  const renderRewards = () => {
    if (query.isLoading) {
      return (
        <div className='space-y-3'>
          {[1, 2, 3].map((item) => (
            <div key={item} className='rounded-lg border p-4'>
              <Skeleton className='h-4 w-48' />
              <Skeleton className='mt-3 h-3 w-72' />
              <Skeleton className='mt-3 h-3 w-36' />
            </div>
          ))}
        </div>
      )
    }

    if (records.length === 0) {
      return (
        <div className='text-muted-foreground flex min-h-40 flex-col items-center justify-center gap-2 text-center'>
          <List className='h-8 w-8 opacity-50' />
          <p className='text-sm font-medium'>
            {t('No referral rewards found')}
          </p>
        </div>
      )
    }

    return (
      <div className='space-y-3'>
        {records.map((record) => (
          <div key={record.id} className='rounded-lg border p-3 sm:p-4'>
            <div className='flex items-start justify-between gap-3'>
              <div className='min-w-0'>
                <code className='text-foreground block truncate font-mono text-sm'>
                  {getSourceLabel(record)}
                </code>
                <p className='text-muted-foreground mt-1 text-xs'>
                  {formatTimestamp(record.created_at)}
                </p>
              </div>
              <span className='text-sm font-semibold text-emerald-600 tabular-nums'>
                +{formatQuota(record.reward_quota)}
              </span>
            </div>
            <div className='text-muted-foreground mt-3 grid grid-cols-2 gap-3 text-xs sm:grid-cols-4'>
              {admin ? (
                <div>
                  <div>{t('Inviter')}</div>
                  <div className='text-foreground mt-1 truncate font-medium'>
                    {record.inviter_name || `#${record.inviter_id}`}
                  </div>
                </div>
              ) : null}
              <div>
                <div>{t('Invitee')}</div>
                <div className='text-foreground mt-1 truncate font-medium'>
                  {record.invitee_name || `#${record.invitee_id}`}
                </div>
              </div>
              <div>
                <div>{t('Recharged Quota')}</div>
                <div className='text-foreground mt-1 font-medium'>
                  {formatQuota(record.recharge_quota)}
                </div>
              </div>
              <div>
                <div>{t('Rebate Rate')}</div>
                <div className='text-foreground mt-1 font-medium'>
                  {record.rate}%
                </div>
              </div>
            </div>
          </div>
        ))}
      </div>
    )
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('Recharge Referral Rewards')}
      description={t(
        admin
          ? 'Review referral rewards generated by successful recharges and redemption codes.'
          : 'Review the recharge rewards earned from your invited users.'
      )}
      contentClassName='flex max-h-[calc(100dvh-2rem)] flex-col max-sm:w-screen max-sm:max-w-none max-sm:rounded-none max-sm:p-4 sm:max-w-4xl'
      bodyClassName='space-y-3'
    >
      {admin ? (
        <div className='relative'>
          <Search className='text-muted-foreground absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2' />
          <Input
            value={keyword}
            onChange={(event) => {
              setKeyword(event.target.value)
              setPage(1)
            }}
            placeholder={t('Search by user or order number...')}
            className='h-9 pl-10'
          />
        </div>
      ) : null}

      <div className='max-h-[min(58vh,560px)] min-h-0 overflow-y-auto pr-1'>
        {renderRewards()}
      </div>

      {!query.isLoading && total > 0 ? (
        <div className='flex items-center justify-between border-t pt-3'>
          <span className='text-muted-foreground text-xs'>
            {t('Showing')} {(page - 1) * pageSize + 1}-
            {Math.min(page * pageSize, total)} {t('of')} {total}
          </span>
          <div className='flex items-center gap-2'>
            <Button
              variant='outline'
              size='sm'
              className='h-8 w-8 p-0'
              onClick={() => setPage((current) => current - 1)}
              disabled={page <= 1}
              aria-label={t('Previous page')}
            >
              <ChevronLeft className='h-4 w-4' />
            </Button>
            <span className='text-muted-foreground text-xs tabular-nums'>
              {page} / {totalPages}
            </span>
            <Button
              variant='outline'
              size='sm'
              className='h-8 w-8 p-0'
              onClick={() => setPage((current) => current + 1)}
              disabled={page >= totalPages}
              aria-label={t('Next page')}
            >
              <ChevronRight className='h-4 w-4' />
            </Button>
          </div>
        </div>
      ) : null}
    </Dialog>
  )
}

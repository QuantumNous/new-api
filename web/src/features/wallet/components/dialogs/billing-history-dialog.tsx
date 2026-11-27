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
import { Hash, Search, ChevronLeft, ChevronRight } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { CurrencyValue } from '@/components/currency-value'
import {
  StaticDataTable,
  staticDataTableClassNames as tableStyles,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { getCurrencyDisplay } from '@/lib/currency'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'

import { useBillingHistory } from '../../hooks/use-billing-history'
import { formatCurrency } from '../../lib'
import {
  getStatusConfig,
  getPaymentMethodName,
  formatTimestamp,
} from '../../lib/billing'

interface BillingHistoryDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function BillingHistoryDialog({
  open,
  onOpenChange,
}: BillingHistoryDialogProps) {
  const { t } = useTranslation()
  const {
    records,
    total,
    page,
    pageSize,
    keyword,
    loading,
    completing,
    isAdmin,
    handlePageChange,
    handlePageSizeChange,
    handleSearch,
    handleCompleteOrder,
  } = useBillingHistory()

  const [confirmTradeNo, setConfirmTradeNo] = useState<string | null>(null)
  const [userIdQuery, setUserIdQuery] = useState('')

  const totalPages = Math.ceil(total / pageSize)

  // Admin-only filter: narrow the loaded page to a specific user ID.
  const trimmedUserIdQuery = userIdQuery.trim()
  const visibleRecords = trimmedUserIdQuery
    ? records.filter(
        (record) =>
          record.user_id != null &&
          String(record.user_id).includes(trimmedUserIdQuery)
      )
    : records

  const handleConfirmComplete = async () => {
    if (confirmTradeNo) {
      const success = await handleCompleteOrder(confirmTradeNo)
      if (success) {
        setConfirmTradeNo(null)
      }
    }
  }

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={onOpenChange}
        title={t('Billing History')}
        description={t(
          'View your topup transaction records and payment history'
        )}
        contentClassName='flex max-h-(--dialog-available-height) flex-col max-sm:w-screen max-sm:max-w-none max-sm:rounded-none max-sm:p-4 sm:max-w-4xl'
        contentHeight='auto'
        bodyClassName='space-y-3'
      >
        <div className='min-h-0 space-y-3'>
          {/* Search and Filter Bar */}
          <div className='flex items-center gap-2'>
            <div className='relative flex-1'>
              <Search className='text-muted-foreground absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2' />
              <Input
                placeholder={t('Search by order number...')}
                value={keyword}
                onChange={(e) => handleSearch(e.target.value)}
                className='h-9 pl-10'
              />
            </div>
            {isAdmin && (
              <div className='relative w-28 shrink-0 sm:w-36'>
                <Hash className='text-muted-foreground absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2' />
                <Input
                  placeholder={t('User ID')}
                  value={userIdQuery}
                  onChange={(e) => setUserIdQuery(e.target.value)}
                  className='h-9 pl-10'
                  inputMode='numeric'
                />
              </div>
            )}
            <Select
              items={[
                { value: '10', label: t('10 / page') },
                { value: '20', label: t('20 / page') },
                { value: '50', label: t('50 / page') },
                { value: '100', label: t('100 / page') },
              ]}
              value={pageSize.toString()}
              onValueChange={(value) =>
                value !== null && handlePageSizeChange(Number.parseInt(value))
              }
            >
              <SelectTrigger className='h-9 w-[92px] sm:w-32'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  <SelectItem value='10'>{t('10 / page')}</SelectItem>
                  <SelectItem value='20'>{t('20 / page')}</SelectItem>
                  <SelectItem value='50'>{t('50 / page')}</SelectItem>
                  <SelectItem value='100'>{t('100 / page')}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>

          {/* Records Table */}
          <div
            data-slot='billing-history-scroll-area'
            className='max-h-[min(54vh,520px)] overflow-y-auto pr-1'
          >
            <StaticDataTable
              data={loading ? [] : visibleRecords}
              getRowKey={(record) => record.id}
              headerRowClassName={tableStyles.mutedHeaderRow}
              emptyContent={
                loading ? (
                  <div className='w-full space-y-2 p-4'>
                    {Array.from({ length: 5 }, (_, index) => (
                      <Skeleton key={index} className='h-6 w-full' />
                    ))}
                  </div>
                ) : (
                  <div className='text-muted-foreground flex min-h-40 flex-col items-center justify-center py-10 text-center'>
                    <p className='text-sm font-medium'>
                      {t('No billing records found')}
                    </p>
                    <p className='mt-1 text-xs'>
                      {keyword || trimmedUserIdQuery
                        ? t('Try adjusting your search')
                        : t('Your transaction history will appear here')}
                    </p>
                  </div>
                )
              }
              columns={[
                {
                  id: 'time',
                  header: t('Time'),
                  cellClassName: tableStyles.mutedCell,
                  cell: (record) => formatTimestamp(record.create_time),
                },
                {
                  id: 'method',
                  header: t('Payment Method'),
                  cell: (record) =>
                    getPaymentMethodName(record.payment_method, t),
                },
                ...(isAdmin
                  ? [
                      {
                        id: 'user',
                        header: t('User ID'),
                        cell: (record) =>
                          record.user_id == null ? (
                            <span className='text-muted-foreground'>—</span>
                          ) : (
                            <div className='flex items-center gap-1.5'>
                              <code className='font-mono text-sm'>
                                {record.user_id}
                              </code>
                              <CopyButton
                                value={String(record.user_id)}
                                className='h-6 w-6'
                                iconClassName='h-3 w-3'
                              />
                            </div>
                          ),
                      },
                    ]
                  : []),
                {
                  id: 'order',
                  header: t('Order Number'),
                  cell: (record) => (
                    <div className='flex min-w-0 items-center gap-1.5'>
                      <code className='max-w-44 min-w-0 truncate font-mono text-sm'>
                        {record.trade_no}
                      </code>
                      <CopyButton
                        value={record.trade_no}
                        className='h-6 w-6'
                        iconClassName='h-3 w-3'
                      />
                    </div>
                  ),
                },
                {
                  id: 'amount',
                  header: t('Payment Amount'),
                  className: 'text-right',
                  cellClassName: 'text-right',
                  cell: (record) => (
                    <span className='font-semibold text-red-600'>
                      ¥{formatCurrency(record.money)}
                    </span>
                  ),
                },
                {
                  id: 'quota',
                  header: t('Recharge Quantity'),
                  className: 'text-right',
                  cellClassName: 'text-right',
                  cell: (record) => {
                    // The backend stores the quota promised at order creation
                    // (with the recharge multiplier then in effect) and
                    // credits it unchanged at settlement. Records without it
                    // predate that recording; estimating them from the
                    // current multiplier would misstate history.
                    const creditedQuota = record.credited_quota
                    if (!creditedQuota || creditedQuota <= 0) {
                      return <span className='text-muted-foreground'>—</span>
                    }

                    return (
                      <CurrencyValue
                        displayAmount={creditedQuota}
                        options={{
                          digitsLarge: 2,
                          digitsSmall: 2,
                          abbreviate: false,
                        }}
                      />
                    )
                  },
                },
                {
                  id: 'balance',
                  header: t('Balance Change'),
                  className: 'text-right',
                  cellClassName: 'text-right',
                  cell: (record) => {
                    // The before value is the wallet quota snapshot taken at
                    // order creation; the after value adds the credited quota
                    // for orders that credit it (success, and pending ones
                    // that will) and stays equal for failed and expired
                    // orders. Records without a snapshot predate it.
                    const quotaBefore = record.quota_before
                    if (quotaBefore == null || quotaBefore <= 0) {
                      return <span className='text-muted-foreground'>—</span>
                    }

                    // quota_before is raw wallet quota (coins × quotaPerUnit)
                    // while credited_quota is coins; convert the credit to
                    // raw units before adding, or the delta vanishes in the
                    // per-unit conversion when rendering.
                    const { config } = getCurrencyDisplay()
                    const credited =
                      record.status === 'success' ||
                      record.status === 'pending'
                        ? Math.max(record.credited_quota ?? 0, 0)
                        : 0
                    const quotaAfter =
                      quotaBefore + credited * config.quotaPerUnit

                    const quotaOptions = {
                      digitsLarge: 2,
                      digitsSmall: 2,
                      abbreviate: false,
                    }
                    return (
                      <span className='inline-flex items-center gap-1'>
                        <CurrencyValue
                          quota={quotaBefore}
                          options={quotaOptions}
                        />
                        <span
                          aria-hidden='true'
                          className='text-muted-foreground'
                        >
                          →
                        </span>
                        <CurrencyValue
                          quota={quotaAfter}
                          options={quotaOptions}
                        />
                      </span>
                    )
                  },
                },
                {
                  id: 'result',
                  header: t('Result'),
                  cell: (record) => {
                    const statusConfig = getStatusConfig(record.status)

                    return (
                      <div className='flex items-center gap-2'>
                        <StatusBadge
                          label={t(statusConfig.label)}
                          variant={statusConfig.variant}
                          showDot
                          copyable={false}
                        />
                        {isAdmin && record.status === 'pending' && (
                          <Button
                            size='sm'
                            variant='outline'
                            className='h-6 px-2 text-xs'
                            onClick={() => setConfirmTradeNo(record.trade_no)}
                            disabled={completing}
                          >
                            {t('Complete Order')}
                          </Button>
                        )}
                      </div>
                    )
                  },
                },
              ]}
            />
          </div>

          {/* Pagination */}
          {!loading && records.length > 0 && (
            <div className='flex flex-col items-center gap-3 border-t pt-4 sm:flex-row sm:items-center sm:justify-between'>
              <div className='text-muted-foreground text-xs sm:text-sm'>
                {t('Showing')} {(page - 1) * pageSize + 1}-
                {Math.min(page * pageSize, total)} {t('of')} {total}
              </div>
              <div className='flex items-center gap-2'>
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => handlePageChange(page - 1)}
                  disabled={page <= 1}
                  className='h-8 w-8 p-0'
                >
                  <ChevronLeft className='h-4 w-4' />
                </Button>
                <div className='text-muted-foreground flex items-center gap-1 text-sm'>
                  <span className='font-medium'>{page}</span>
                  <span>/</span>
                  <span>{totalPages}</span>
                </div>
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => handlePageChange(page + 1)}
                  disabled={page >= totalPages}
                  className='h-8 w-8 p-0'
                >
                  <ChevronRight className='h-4 w-4' />
                </Button>
              </div>
            </div>
          )}
        </div>
      </Dialog>

      {/* Confirm Complete Order Dialog */}
      <AlertDialog
        open={!!confirmTradeNo}
        onOpenChange={(open) => !open && setConfirmTradeNo(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Complete Order')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t(
                'Are you sure you want to manually complete this order? The user will be credited with the corresponding quota.'
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={completing}>
              {t('Cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={handleConfirmComplete}
              disabled={completing}
            >
              {completing ? t('Processing...') : t('Confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

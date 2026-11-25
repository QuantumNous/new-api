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
import { AlertCircle, CheckCircle2, Loader2, RotateCw } from 'lucide-react'
import { QRCodeSVG } from 'qrcode.react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'

import { formatNumber } from '@/lib/format'

import type { WechatPayOrder } from '../../types'
import type { WechatPayStatus } from '../../hooks/use-wechatpay-payment'

interface WechatPayQrDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  order: WechatPayOrder | null
  status: WechatPayStatus
  checking: boolean
  /** Auto-polling stopped without a result; a manual refresh is available */
  pollTimedOut: boolean
  /** Top-up amount in CNY yuan */
  amountYuan: number
  /** Quota credited per 1 CNY yuan */
  quotaPerYuan?: number
  onRefresh: () => void
}

export function WechatPayQrDialog(props: WechatPayQrDialogProps) {
  const { t } = useTranslation()

  if (!props.order) return null

  const creditedQuota =
    props.quotaPerYuan && props.quotaPerYuan > 0
      ? props.amountYuan * props.quotaPerYuan
      : null

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('WeChat Pay')}
      description={
        props.status === 'pending'
          ? t('Scan the QR code with WeChat to complete the payment.')
          : t('Review the payment result.')
      }
      contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-[400px]'
      footerClassName='flex justify-end'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <Button
          variant='outline'
          onClick={() => props.onOpenChange(false)}
          disabled={props.checking && props.status === 'pending'}
        >
          {props.status === 'pending'
            ? t('Close')
            : t('Done')}
        </Button>
      }
    >
      <div className='flex flex-col items-center gap-3 py-2'>
        {props.status === 'pending' && (
          <>
            <div className='rounded-xl border p-3'>
              <QRCodeSVG value={props.order.code_url} size={200} />
            </div>
            <div className='text-center text-sm'>
              <div>
                {t('Top-up amount: {{amount}} CNY', {
                  amount: formatNumber(props.amountYuan),
                })}
              </div>
              {creditedQuota !== null && (
                <div className='text-muted-foreground'>
                  {t('Credits {{quota}} quota after payment', {
                    quota: formatNumber(creditedQuota),
                  })}
                </div>
              )}
            </div>
            {props.pollTimedOut ? (
              <div className='flex flex-col items-center gap-2'>
                <span className='text-muted-foreground text-sm'>
                  {t(
                    'We have not received the payment confirmation yet. If you have paid, check again in a moment.'
                  )}
                </span>
                <Button
                  variant='outline'
                  size='sm'
                  onClick={props.onRefresh}
                  disabled={props.checking}
                >
                  {props.checking ? (
                    <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                  ) : (
                    <RotateCw className='mr-2 h-4 w-4' />
                  )}
                  {t('Check payment status')}
                </Button>
              </div>
            ) : (
              <span className='text-muted-foreground inline-flex items-center gap-2 text-sm'>
                <Loader2 className='h-4 w-4 animate-spin' />
                {t('Waiting for payment...')}
              </span>
            )}
          </>
        )}

        {props.status === 'success' && (
          <div className='flex flex-col items-center gap-2 py-4 text-center'>
            <CheckCircle2 className='h-12 w-12 text-emerald-500' />
            <span className='font-medium'>{t('Payment succeeded')}</span>
            <span className='text-muted-foreground text-sm'>
              {t('Your balance has been credited.')}
            </span>
          </div>
        )}

        {props.status === 'expired' && (
          <div className='flex flex-col items-center gap-2 py-4 text-center'>
            <AlertCircle className='h-12 w-12 text-destructive' />
            <span className='font-medium'>
              {t('Payment order has expired, please create a new one')}
            </span>
          </div>
        )}
      </div>
    </Dialog>
  )
}

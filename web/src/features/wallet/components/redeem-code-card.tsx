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
import { ExternalLink, Gift, Loader2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { TitledCard } from '@/components/ui/titled-card'

import { useRedemption } from '../hooks'
import type { TopupInfo } from '../types'

interface RedeemCodeCardProps {
  topupInfo?: TopupInfo | null
  onRedeemed?: () => void | Promise<void>
}

export function RedeemCodeCard({ topupInfo, onRedeemed }: RedeemCodeCardProps) {
  const { t } = useTranslation()
  const [code, setCode] = useState('')
  const { redeeming, redeemCode } = useRedemption()

  const redemptionEnabled = topupInfo?.enable_redemption !== false
  const topupLink = topupInfo?.topup_link

  const handleRedeem = async () => {
    if (!code) return
    const success = await redeemCode(code)
    if (success) {
      setCode('')
      await onRedeemed?.()
    }
  }

  return (
    <TitledCard
      title={t('Redemption Code')}
      description={t('Have a Code?')}
      icon={<Gift className='h-4 w-4' />}
      iconTone='warning'
      disableHoverEffect
    >
      {redemptionEnabled ? (
        <div className='space-y-3'>
          <div className='grid grid-cols-[minmax(0,1fr)_auto] gap-2'>
            <Input
              id='redemption-code'
              value={code}
              onChange={(e) => setCode(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void handleRedeem()
              }}
              placeholder={t('Enter your redemption code')}
              aria-label={t('Redemption Code')}
              className='h-9 min-w-0'
            />
            <Button
              onClick={handleRedeem}
              disabled={redeeming}
              variant='outline'
              className='h-9 px-4'
            >
              {redeeming && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
              {t('Redeem')}
            </Button>
          </div>
          {topupLink && (
            <p className='text-muted-foreground text-xs'>
              {t('Need a redemption code?')}{' '}
              <a
                href={topupLink}
                target='_blank'
                rel='noopener noreferrer'
                className='inline-flex items-center gap-1 underline-offset-4 hover:underline'
              >
                {t('Get one here')}
                <ExternalLink className='h-3 w-3' />
              </a>
            </p>
          )}
        </div>
      ) : (
        <Alert>
          <AlertDescription>
            {t(
              'Redemption codes are disabled until the administrator confirms compliance terms.'
            )}
          </AlertDescription>
        </Alert>
      )}
    </TitledCard>
  )
}

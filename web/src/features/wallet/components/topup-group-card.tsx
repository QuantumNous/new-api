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
import { ExternalLink, Receipt, Users, WalletCards } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { TitledCard } from '@/components/ui/titled-card'

/** QQ group used for manual top-ups; QQ's own share text, kept verbatim. */
const QQ_GROUP_URL = 'https://qm.qq.com/q/d0DlYLNfGK'

interface TopupGroupCardProps {
  onOpenBilling?: () => void
  /** When true, the online topup form is shown and this card is a support entry. */
  onlineTopupEnabled?: boolean
}

export function TopupGroupCard({
  onOpenBilling,
  onlineTopupEnabled = false,
}: TopupGroupCardProps) {
  const { t } = useTranslation()

  return (
    <TitledCard
      title={t(onlineTopupEnabled ? 'Join the QQ group' : 'Add Funds')}
      description={
        onlineTopupEnabled ? undefined : t('Online topup is not open yet')
      }
      icon={<WalletCards className='h-4 w-4' />}
      iconTone='success'
      disableHoverEffect
      action={
        onOpenBilling ? (
          <Button
            variant='outline'
            size='sm'
            onClick={onOpenBilling}
            className='w-full gap-2 sm:w-auto'
          >
            <Receipt className='h-4 w-4' />
            {t('Order History')}
          </Button>
        ) : null
      }
      contentClassName='space-y-4'
    >
      {!onlineTopupEnabled && (
        <p className='text-muted-foreground text-sm leading-relaxed'>
          {t(
            'Online topup is not enabled. Join the QQ group and ask an administrator to top up your balance.'
          )}
        </p>
      )}

      <a
        href={QQ_GROUP_URL}
        target='_blank'
        rel='noopener noreferrer'
        className='border-border/70 bg-card hover:border-border hover:bg-muted/30 flex items-center gap-3 rounded-xl border p-4 transition-colors'
      >
        <IconBadge tone='warning' size='stat'>
          <Users />
        </IconBadge>
        <span className='flex min-w-0 flex-col gap-0.5'>
          <span className='text-foreground text-sm font-medium'>
            {t('Click to join the group chat【大学生Ai交流群】')}
          </span>
          <span className='text-muted-foreground truncate font-mono text-xs'>
            {QQ_GROUP_URL}
          </span>
        </span>
        <ExternalLink className='text-muted-foreground ml-auto h-4 w-4 shrink-0' />
      </a>

      <Button
        className='w-full gap-2 sm:w-auto'
        render={
          <a
            href={QQ_GROUP_URL}
            target='_blank'
            rel='noopener noreferrer'
            aria-label={t('Join the QQ group')}
          />
        }
      >
        <Users className='h-4 w-4' />
        {t('Join the QQ group')}
      </Button>
    </TitledCard>
  )
}

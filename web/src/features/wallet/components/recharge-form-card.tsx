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
import { Receipt, WalletCards } from 'lucide-react'
import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { CurrencyValue } from '@/components/currency-value'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { TitledCard } from '@/components/ui/titled-card'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { DEFAULT_TOPUP_AMOUNT } from '../constants'
import {
  formatCurrency,
  getPaymentIcon,
  getPaymentMethodDisplayName,
  getMinTopupAmount,
} from '../lib'
import type {
  PaymentMethod,
  TopupInfo,
  CreemProduct,
  WaffoPayMethod,
} from '../types'
import { CreemProductsSection } from './creem-products-section'

/** Select value for the "enter your own amount" dropdown option. */
const CUSTOM_AMOUNT_VALUE = 'custom'

interface RechargeFormCardProps {
  topupInfo: TopupInfo | null
  topupAmount: number
  onTopupAmountChange: (amount: number) => void
  /** Whether the dropdown's custom option is selected (custom input visible) */
  customSelected: boolean
  onCustomSelectedChange: (selected: boolean) => void
  onPaymentMethodSelect: (method: PaymentMethod) => void
  loading?: boolean
  onOpenBilling?: () => void
  creemProducts?: CreemProduct[]
  enableCreemTopup?: boolean
  onCreemProductSelect?: (product: CreemProduct) => void
  enableWaffoTopup?: boolean
  waffoPayMethods?: WaffoPayMethod[]
  waffoMinTopup?: number
  onWaffoMethodSelect?: (method: WaffoPayMethod, index: number) => void
  enableWaffoPancakeTopup?: boolean
}

export function RechargeFormCard({
  topupInfo,
  topupAmount,
  onTopupAmountChange,
  customSelected,
  onCustomSelectedChange,
  onPaymentMethodSelect,
  loading,
  onOpenBilling,
  creemProducts,
  enableCreemTopup,
  onCreemProductSelect,
  enableWaffoTopup,
  waffoPayMethods,
  waffoMinTopup,
  onWaffoMethodSelect,
  enableWaffoPancakeTopup,
}: RechargeFormCardProps) {
  const { t } = useTranslation()
  const [localAmount, setLocalAmount] = useState(topupAmount.toString())

  useEffect(() => {
    // Empty string must survive, otherwise the field can never be cleared
    setLocalAmount((prev) =>
      prev === '' && topupAmount === 0 ? prev : topupAmount.toString()
    )
  }, [topupAmount])

  const handleAmountChange = (value: string) => {
    setLocalAmount(value)
    const numValue = Number.parseInt(value) || 0
    if (numValue >= 0) {
      onTopupAmountChange(numValue)
    }
  }

  const hasConfigurableTopup =
    topupInfo?.enable_online_topup ||
    topupInfo?.enable_stripe_topup ||
    topupInfo?.enable_wechatpay_topup ||
    enableWaffoTopup ||
    enableWaffoPancakeTopup
  const hasAnyTopup = hasConfigurableTopup || enableCreemTopup
  const hasStandardPaymentMethods =
    Array.isArray(topupInfo?.pay_methods) && topupInfo.pay_methods.length > 0
  const hasWaffoPaymentMethods =
    Array.isArray(waffoPayMethods) && waffoPayMethods.length > 0
  const minTopup = getMinTopupAmount(topupInfo)
  // The recharge multiplier of the user's pricing group applies to the
  // credited Guantou coins only; the amount to pay stays 1:1 in yuan.
  const topupGroupRatio = topupInfo?.topup_group_ratio || 1
  const creditedCoins = topupAmount * topupGroupRatio

  // Amount dropdown: the RMB amounts configured by the administrator plus a
  // trailing custom option. The custom option takes priority over the custom
  // input; the input only feeds the topup amount while it is selected.
  const amountOptions = topupInfo?.amount_options ?? []
  const hasAmountOptions = amountOptions.length > 0
  const amountSelectItems = [
    ...amountOptions.map((amount) => ({
      value: String(amount),
      label: t('¥{{amount}}', { amount: formatNumber(amount) }),
    })),
    { value: CUSTOM_AMOUNT_VALUE, label: t('Custom') },
  ]
  let selectedAmountValue: string | null = null
  if (customSelected) {
    selectedAmountValue = CUSTOM_AMOUNT_VALUE
  } else if (amountOptions.includes(topupAmount)) {
    selectedAmountValue = String(topupAmount)
  } else if (hasAmountOptions) {
    selectedAmountValue = String(amountOptions[0])
  }
  const showCustomAmount = customSelected || !hasAmountOptions

  if (loading) {
    return (
      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        <CardHeader className='border-b p-3 !pb-3 sm:p-5 sm:!pb-5'>
          <Skeleton className='h-6 w-32' />
          <Skeleton className='mt-2 h-4 w-48' />
        </CardHeader>
        <CardContent className='space-y-4 p-3 sm:space-y-6 sm:p-5'>
          <div className='space-y-4 sm:space-y-6'>
            {/* Amount Select Skeleton */}
            <div className='space-y-3'>
              <Skeleton className='h-3 w-24' />
              <div className='grid grid-cols-2 gap-2'>
                <Skeleton className='h-8 w-full' />
                <Skeleton className='h-8 w-full' />
              </div>
              <Skeleton className='h-9 w-full' />
            </div>

            {/* Payment Methods Skeleton */}
            <div className='space-y-3'>
              <Skeleton className='h-3 w-32' />
              <div className='flex flex-wrap gap-3'>
                {['primary', 'secondary', 'tertiary'].map((key) => (
                  <Skeleton key={key} className='h-10 w-24 rounded-lg' />
                ))}
              </div>
            </div>
          </div>
        </CardContent>
      </Card>
    )
  }

  return (
    <TitledCard
      title={t('Add Funds')}
      description={t('Choose an amount and payment method')}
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
      contentClassName='space-y-4 sm:space-y-6'
    >
      {/* Online Topup Section */}
      {hasAnyTopup ? (
        <div className='space-y-4 sm:space-y-6'>
          {hasConfigurableTopup && (
            <>
              <div className='space-y-4 sm:space-y-6'>
                <div className='space-y-2.5 sm:space-y-3'>
                  {hasAmountOptions && (
                    <Label
                      htmlFor='topup-amount-select'
                      className='text-muted-foreground text-xs font-medium tracking-wider uppercase'
                    >
                      {t('Amount (RMB)')}
                    </Label>
                  )}

                  <div className='grid grid-cols-2 gap-2'>
                    {hasAmountOptions && (
                      <Select
                        items={amountSelectItems}
                        value={selectedAmountValue}
                        onValueChange={(value) => {
                          if (value === null) return
                          if (value === CUSTOM_AMOUNT_VALUE) {
                            onCustomSelectedChange(true)
                            // Custom mode starts from the default recharge
                            // amount, keeping it above the configured minimum.
                            onTopupAmountChange(
                              Math.max(DEFAULT_TOPUP_AMOUNT, minTopup)
                            )
                            return
                          }
                          onCustomSelectedChange(false)
                          onTopupAmountChange(Number(value))
                        }}
                      >
                        <SelectTrigger
                          id='topup-amount-select'
                          aria-label={t('Amount (RMB)')}
                          className='w-full'
                        >
                          <SelectValue placeholder={t('Select amount')} />
                        </SelectTrigger>
                        <SelectContent alignItemWithTrigger={false}>
                          {amountSelectItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    )}

                    {showCustomAmount && (
                      <div
                        className={cn(
                          'relative',
                          !hasAmountOptions && 'col-span-2'
                        )}
                      >
                        <span
                          aria-hidden='true'
                          className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-sm'
                        >
                          ¥
                        </span>
                        <Input
                          id='topup-amount'
                          aria-label={t('Custom Amount')}
                          type='number'
                          value={localAmount}
                          onChange={(e) => handleAmountChange(e.target.value)}
                          min={minTopup}
                          placeholder={t('Minimum {{amount}}', {
                            amount: minTopup,
                          })}
                          className='pl-6'
                        />
                      </div>
                    )}
                  </div>

                  <div className='bg-muted/30 flex min-h-9 flex-wrap items-baseline gap-x-2 gap-y-1 rounded-md border px-3 py-1.5'>
                    <span className='text-muted-foreground text-xs'>
                      {t('Amount to pay:')}
                    </span>
                    <span className='text-sm font-semibold'>
                      ¥{formatCurrency(topupAmount)}
                    </span>
                    <span className='text-muted-foreground text-xs ml-auto'>×</span>
                    <span className='text-xs'>
                      {t('Your VIP ratio {{ratio}}', {
                        ratio: formatNumber(topupGroupRatio),
                      })}
                    </span>
                    <span className='text-muted-foreground text-xs'>=</span>
                    <span className='inline-flex shrink-0 items-center gap-1 text-sm font-semibold'>
                      <CurrencyValue
                        displayAmount={creditedCoins}
                        options={{
                          digitsLarge: 2,
                          digitsSmall: 2,
                          abbreviate: false,
                        }}
                      />
                    </span>
                  </div>
                </div>
              </div>

              <div className='space-y-2.5 sm:space-y-3'>
                <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
                  {t('Payment Method')}
                </Label>
                {hasStandardPaymentMethods ? (
                  <div className='grid grid-cols-2 gap-1.5 sm:gap-3'>
                    {topupInfo?.pay_methods?.map((method) => {
                      const minTopup = Math.max(
                        method.min_topup || 0,
                        getMinTopupAmount(topupInfo)
                      )
                      const displayName = getPaymentMethodDisplayName(method, t)
                      const disabled = minTopup > topupAmount
                      const disabledReason = disabled
                        ? t('Minimum topup amount: {{amount}}', {
                            amount: minTopup,
                          })
                        : undefined
                      const disabledLabel = disabled
                        ? `${t('Minimum:')} ${minTopup}`
                        : undefined

                      const button = (
                        <Button
                          key={method.type}
                          variant='outline'
                          onClick={() => onPaymentMethodSelect(method)}
                          disabled={disabled}
                          title={disabledReason}
                          aria-label={
                            disabledReason
                              ? `${displayName}. ${disabledReason}`
                              : displayName
                          }
                          className='min-h-14 min-w-0 justify-start gap-2 rounded-lg px-3 py-2 text-left'
                        >
                          {getPaymentIcon(
                            method.type,
                            'h-4 w-4',
                            method.icon,
                            displayName
                          )}
                          <span className='flex min-w-0 flex-col items-start gap-0.5'>
                            <span className='max-w-full truncate'>
                              {displayName}
                            </span>
                            {disabledLabel && (
                              <span className='text-muted-foreground max-w-full truncate text-[11px] leading-4 font-normal'>
                                {disabledLabel}
                              </span>
                            )}
                          </span>
                        </Button>
                      )

                      return disabled ? (
                        <TooltipProvider key={method.type}>
                          <Tooltip>
                            <TooltipTrigger render={button} />
                            <TooltipContent>{disabledReason}</TooltipContent>
                          </Tooltip>
                        </TooltipProvider>
                      ) : (
                        button
                      )
                    })}
                  </div>
                ) : null}
                {!hasStandardPaymentMethods && !hasWaffoPaymentMethods && (
                  <Alert>
                    <AlertDescription>
                      {t(
                        'No payment methods available. Please contact administrator.'
                      )}
                    </AlertDescription>
                  </Alert>
                )}
              </div>

              {enableWaffoTopup &&
                hasWaffoPaymentMethods &&
                onWaffoMethodSelect && (
                  <div className='space-y-2.5 sm:space-y-3'>
                    <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
                      {t('Waffo Payment')}
                    </Label>
                    <div className='grid grid-cols-2 gap-1.5 sm:gap-3'>
                      {waffoPayMethods?.map((method, index) => {
                        const methodKey = `${method.payMethodType ?? 'unknown'}-${method.payMethodName ?? method.name}`
                        const waffoMin = waffoMinTopup || 0
                        const belowMin = waffoMin > topupAmount
                        const disabledReason = belowMin
                          ? t('Minimum topup amount: {{amount}}', {
                              amount: waffoMin,
                            })
                          : undefined
                        const disabledLabel = belowMin
                          ? `${t('Minimum:')} ${waffoMin}`
                          : undefined

                        const methodIcon = method.icon ? (
                          <img
                            src={method.icon}
                            alt={method.name}
                            className='h-4 w-4 object-contain'
                          />
                        ) : (
                          getPaymentIcon('waffo')
                        )

                        const button = (
                          <Button
                            key={methodKey}
                            variant='outline'
                            onClick={() => onWaffoMethodSelect(method, index)}
                            disabled={belowMin}
                            title={disabledReason}
                            aria-label={
                              disabledReason
                                ? `${method.name}. ${disabledReason}`
                                : method.name
                            }
                            className='min-h-14 min-w-0 justify-start gap-2 rounded-lg px-3 py-2 text-left'
                          >
                            {methodIcon}
                            <span className='flex min-w-0 flex-col items-start gap-0.5'>
                              <span className='max-w-full truncate'>
                                {method.name}
                              </span>
                              {disabledLabel && (
                                <span className='text-muted-foreground max-w-full truncate text-[11px] leading-4 font-normal'>
                                  {disabledLabel}
                                </span>
                              )}
                            </span>
                          </Button>
                        )

                        return belowMin ? (
                          <TooltipProvider key={methodKey}>
                            <Tooltip>
                              <TooltipTrigger render={button} />
                              <TooltipContent>{disabledReason}</TooltipContent>
                            </Tooltip>
                          </TooltipProvider>
                        ) : (
                          button
                        )
                      })}
                    </div>
                  </div>
                )}
            </>
          )}
        </div>
      ) : (
        <Alert>
          <AlertDescription>
            {t('Online topup is not enabled. Please contact administrator.')}
          </AlertDescription>
        </Alert>
      )}

      {/* Creem Products Section */}
      {enableCreemTopup &&
        Array.isArray(creemProducts) &&
        creemProducts.length > 0 &&
        onCreemProductSelect && (
          <div className='space-y-2.5 border-t pt-4 sm:space-y-3 sm:pt-6'>
            <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
              {t('Creem Payment')}
            </Label>
            <CreemProductsSection
              products={creemProducts}
              onProductSelect={onCreemProductSelect}
            />
          </div>
        )}
    </TitledCard>
  )
}

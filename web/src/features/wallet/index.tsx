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
import { useState, useEffect, useCallback, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { getSelf } from '@/lib/api'

import { BillingHistoryDialog } from './components/dialogs/billing-history-dialog'
import { CreemConfirmDialog } from './components/dialogs/creem-confirm-dialog'
import { PaymentConfirmDialog } from './components/dialogs/payment-confirm-dialog'
import { WechatPayQrDialog } from './components/dialogs/wechatpay-qr-dialog'
import { RechargeFormCard } from './components/recharge-form-card'
import { SubscriptionPlansCard } from './components/subscription-plans-card'
import { WalletStatsCard } from './components/wallet-stats-card'
import {
  DEFAULT_DISCOUNT_RATE,
  DEFAULT_TOPUP_AMOUNT,
  PAYMENT_TYPES,
} from './constants'
import {
  useTopupInfo,
  usePayment,
  useCreemPayment,
  useWaffoPayment,
  useWaffoPancakePayment,
  useWechatPayPayment,
} from './hooks'
import { getMinTopupAmount, dispatchSelectedPayment } from './lib'
import type {
  UserWalletData,
  PaymentMethod,
  CreemProduct,
  WaffoPayMethod,
} from './types'

interface WalletProps {
  initialShowHistory?: boolean
}

export function Wallet(props: WalletProps) {
  const { t } = useTranslation()
  const [user, setUser] = useState<UserWalletData | null>(null)
  const [userLoading, setUserLoading] = useState(true)
  const [topupAmount, setTopupAmount] = useState(0)
  const [customAmountSelected, setCustomAmountSelected] = useState(true)
  const [selectedPaymentMethod, setSelectedPaymentMethod] =
    useState<PaymentMethod>()
  const [selectedWaffoMethodIndex, setSelectedWaffoMethodIndex] = useState<
    number | null
  >(null)
  const [confirmDialogOpen, setConfirmDialogOpen] = useState(false)
  const [billingDialogOpen, setBillingDialogOpen] = useState(false)
  const [creemDialogOpen, setCreemDialogOpen] = useState(false)
  const [selectedCreemProduct, setSelectedCreemProduct] =
    useState<CreemProduct | null>(null)

  const { topupInfo, loading: topupLoading } = useTopupInfo()

  const { processing, processPayment } = usePayment()
  const { processing: creemProcessing, processCreemPayment } = useCreemPayment()
  const { processing: waffoProcessing, processWaffoPayment } = useWaffoPayment()
  const { processing: pancakeProcessing, processWaffoPancakePayment } =
    useWaffoPancakePayment()

  // Fetch and refresh user data
  const fetchUser = useCallback(async () => {
    try {
      setUserLoading(true)
      const response = await getSelf()
      if (response.success && response.data) {
        setUser(response.data as UserWalletData)
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to fetch user data:', error)
    } finally {
      setUserLoading(false)
    }
  }, [])

  const {
    dialogOpen: wechatPayDialogOpen,
    closeDialog: closeWechatPayDialog,
    order: wechatPayOrder,
    status: wechatPayStatus,
    creating: wechatPayCreating,
    checking: wechatPayChecking,
    pollTimedOut: wechatPayPollTimedOut,
    createOrder: createWechatPayOrder,
    refreshStatus: refreshWechatPayStatus,
  } = useWechatPayPayment({ onSuccess: fetchUser })

  useEffect(() => {
    fetchUser()
  }, [fetchUser])

  useEffect(() => {
    if (props.initialShowHistory) {
      setBillingDialogOpen(true)
      window.history.replaceState({}, '', window.location.pathname)
    }
  }, [props.initialShowHistory])

  // Initialize the topup amount (default custom amount 200) when topup info
  // is loaded, keeping it above the configured minimum. When the initial
  // amount is one of the configured options, start on the dropdown selection.
  const topupAmountInitializedRef = useRef(false)
  useEffect(() => {
    if (topupInfo && !topupAmountInitializedRef.current) {
      topupAmountInitializedRef.current = true
      const amountOptions = topupInfo.amount_options ?? []
      const initialAmount =
        amountOptions[0] ??
        Math.max(DEFAULT_TOPUP_AMOUNT, getMinTopupAmount(topupInfo))
      setTopupAmount(initialAmount)
      setCustomAmountSelected(amountOptions.length === 0)
    }
  }, [topupInfo])

  // Handle topup amount change (amount dropdown or custom input)
  const handleTopupAmountChange = (amount: number) => {
    setTopupAmount(amount)
  }

  // Handle payment method selection
  const handlePaymentMethodSelect = (method: PaymentMethod) => {
    setSelectedPaymentMethod(method)
    setSelectedWaffoMethodIndex(null)

    // Validate minimum topup before showing the confirmation dialog
    const minTopup = getMinTopupAmount(topupInfo)
    if (topupAmount < minTopup) {
      return
    }

    setConfirmDialogOpen(true)
  }

  // Handle payment confirmation
  const handlePaymentConfirm = async () => {
    if (!selectedPaymentMethod) return

    const success = await dispatchSelectedPayment(
      selectedPaymentMethod,
      topupAmount,
      selectedWaffoMethodIndex,
      {
        regular: processPayment,
        waffo: processWaffoPayment,
        waffoPancake: processWaffoPancakePayment,
        wechatpay: createWechatPayOrder,
      }
    )

    if (success) {
      setConfirmDialogOpen(false)
      await fetchUser()
    }
  }

  // Handle Creem product selection
  const handleCreemProductSelect = (product: CreemProduct) => {
    setSelectedCreemProduct(product)
    setCreemDialogOpen(true)
  }

  // Handle Creem payment confirmation
  const handleCreemConfirm = async () => {
    if (!selectedCreemProduct) return

    const success = await processCreemPayment(selectedCreemProduct.productId)
    if (success) {
      setCreemDialogOpen(false)
      setSelectedCreemProduct(null)
      await fetchUser()
    }
  }

  const handleWaffoMethodSelect = (method: WaffoPayMethod, index: number) => {
    setSelectedPaymentMethod({
      name: method.name,
      type: PAYMENT_TYPES.WAFFO,
      icon: method.icon,
    })
    setSelectedWaffoMethodIndex(index)
    setConfirmDialogOpen(true)
  }

  // Get discount rate for current topup amount
  const getDiscountRate = useCallback(() => {
    return topupInfo?.discount?.[topupAmount] || DEFAULT_DISCOUNT_RATE
  }, [topupInfo, topupAmount])

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Wallet')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='mx-auto flex w-full max-w-7xl flex-col gap-4 sm:gap-5'>
            <WalletStatsCard user={user} loading={userLoading} />

            <div className='grid gap-4 lg:grid-cols-2 lg:items-start'>
              <div id='wallet-add-funds' className='scroll-mt-4'>
                <RechargeFormCard
                  topupInfo={topupInfo}
                  topupAmount={topupAmount}
                  onTopupAmountChange={handleTopupAmountChange}
                  customSelected={customAmountSelected}
                  onCustomSelectedChange={setCustomAmountSelected}
                  onPaymentMethodSelect={handlePaymentMethodSelect}
                  loading={topupLoading}
                  onOpenBilling={() => setBillingDialogOpen(true)}
                  creemProducts={topupInfo?.creem_products}
                  enableCreemTopup={topupInfo?.enable_creem_topup}
                  onCreemProductSelect={handleCreemProductSelect}
                  enableWaffoTopup={topupInfo?.enable_waffo_topup}
                  waffoPayMethods={topupInfo?.waffo_pay_methods}
                  waffoMinTopup={topupInfo?.waffo_min_topup}
                  onWaffoMethodSelect={handleWaffoMethodSelect}
                  enableWaffoPancakeTopup={
                    topupInfo?.enable_waffo_pancake_topup
                  }
                />
              </div>

              <SubscriptionPlansCard
                topupInfo={topupInfo}
                userQuota={user?.quota}
                onPurchaseSuccess={fetchUser}
              />
            </div>
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <PaymentConfirmDialog
        open={confirmDialogOpen}
        onOpenChange={setConfirmDialogOpen}
        onConfirm={handlePaymentConfirm}
        topupAmount={topupAmount}
        paymentMethod={selectedPaymentMethod}
        processing={
          processing ||
          waffoProcessing ||
          pancakeProcessing ||
          wechatPayCreating
        }
        discountRate={getDiscountRate()}
      />

      <BillingHistoryDialog
        open={billingDialogOpen}
        onOpenChange={setBillingDialogOpen}
      />

      <CreemConfirmDialog
        open={creemDialogOpen}
        onOpenChange={setCreemDialogOpen}
        onConfirm={handleCreemConfirm}
        product={selectedCreemProduct}
        processing={creemProcessing}
      />

      <WechatPayQrDialog
        open={wechatPayDialogOpen}
        onOpenChange={(open) => {
          if (!open) closeWechatPayDialog()
        }}
        order={wechatPayOrder}
        status={wechatPayStatus}
        checking={wechatPayChecking}
        pollTimedOut={wechatPayPollTimedOut}
        amountYuan={topupAmount}
        quotaPerYuan={topupInfo?.wechatpay_quota_per_yuan}
        onRefresh={refreshWechatPayStatus}
      />
    </>
  )
}

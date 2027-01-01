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
import { lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'

import { RiskAcknowledgementDialog } from '@/components/risk-acknowledgement-dialog'
import { Skeleton } from '@/components/ui/skeleton'

const Markdown = lazy(() =>
  import('@/components/ui/markdown').then((module) => ({
    default: module.Markdown,
  }))
)

interface StatusCodeRiskDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  detailItems: string[]
  onConfirm: () => void
}

const CHECKLIST_KEYS = [
  'High-risk status code retry risk check 1',
  'High-risk status code retry risk check 2',
  'High-risk status code retry risk check 3',
  'High-risk status code retry risk check 4',
] as const

export function StatusCodeRiskDialog(props: StatusCodeRiskDialogProps) {
  const { t } = useTranslation()
  if (!props.open) return null
  return (
    <RiskAcknowledgementDialog
      open
      onOpenChange={props.onOpenChange}
      onConfirm={props.onConfirm}
      title={t('High-risk operation confirmation')}
      checklist={CHECKLIST_KEYS.map((key) => t(key))}
      requiredText={t('High-risk status code retry confirmation text')}
      inputPrompt={t('Action confirmation')}
      inputPlaceholder={t('High-risk status code retry input placeholder')}
      mismatchHint={t('High-risk status code retry input mismatch')}
      confirmText={t('I confirm enabling high-risk retry')}
      destructive
    >
      <div className='border-warning/40 bg-warning/5 rounded-lg border p-3 sm:p-4'>
        <Suspense fallback={<Skeleton className='h-32' />}>
          <Markdown className='[&_h3]:text-warning text-sm [&_h3]:text-base'>
            {t('High-risk status code retry risk disclaimer')}
          </Markdown>
        </Suspense>
      </div>
      {props.detailItems.length > 0 && (
        <div className='border-destructive/30 bg-destructive/5 space-y-2 rounded-lg border p-3'>
          <p className='text-sm font-medium'>
            {t('Detected high-risk status code redirect rules')}
          </p>
          <ul className='list-inside list-disc text-sm'>
            {props.detailItems.map((item) => (
              <li key={item} className='font-mono text-xs wrap-anywhere'>
                {item}
              </li>
            ))}
          </ul>
        </div>
      )}
    </RiskAcknowledgementDialog>
  )
}

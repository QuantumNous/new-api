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
import { useQuery } from '@tanstack/react-query'
import { History, X } from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { TitledCard } from '@/components/ui/titled-card'
import { maasQueryKeys } from '@/features/maas-tenant/query-keys'
import { toIntlLocale } from '@/i18n/languages'

import {
  listAdminBindingVerifications,
  type AdminCapabilityVerification,
  type AdminEndpointBinding,
} from './api'
import {
  getEvidenceKindLabel,
  getVerificationResultLabel,
} from './helpers'

export interface BindingVerificationsPanelProps {
  binding: AdminEndpointBinding
  onClose: () => void
}

export function BindingVerificationsPanel(
  props: BindingVerificationsPanelProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const verificationsQuery = useQuery({
    queryKey: maasQueryKeys.adminBindingVerifications(props.binding.public_id),
    queryFn: ({ signal }) =>
      listAdminBindingVerifications(props.binding.public_id, signal),
  })

  const columns = React.useMemo<
    StaticDataTableColumn<AdminCapabilityVerification>[]
  >(
    () => [
      {
        id: 'operation_scenario',
        header: t('Operation Scenario'),
        cell: (row) => (
          <Badge variant='secondary'>{`${row.operation}:${row.scenario}`}</Badge>
        ),
      },
      {
        id: 'evidence_kind',
        header: t('Verification Method'),
        cell: (row) => (
          <Badge variant='outline'>
            {getEvidenceKindLabel(t, row.evidence_kind)}
          </Badge>
        ),
      },
      {
        id: 'result',
        header: t('Verification Result'),
        cell: (row) => (
          <StatusBadge
            label={getVerificationResultLabel(t, row.result)}
            variant={row.result === 'passed' ? 'success' : 'danger'}
            copyable={false}
          />
        ),
      },
      {
        id: 'evidence_ref',
        header: t('Evidence Reference'),
        cell: (row) => (
          <span className='text-muted-foreground font-mono text-xs'>
            {row.evidence_ref || '—'}
          </span>
        ),
      },
      {
        id: 'verified_at',
        header: t('Verified At'),
        cell: (row) => (
          <span className='text-muted-foreground text-xs'>
            {row.verified_at > 0
              ? new Date(row.verified_at * 1000).toLocaleString(locale)
              : '—'}
          </span>
        ),
      },
    ],
    [locale, t]
  )

  const renderContent = () => {
    if (verificationsQuery.isLoading) {
      return <LoadingState message={t('Loading verification history...')} />
    }
    if (verificationsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load verification history')}
          onRetry={() => void verificationsQuery.refetch()}
        />
      )
    }
    return (
      <StaticDataTable
        columns={columns}
        data={verificationsQuery.data?.items ?? []}
        getRowKey={(row) => String(row.id)}
        emptyContent={
          <EmptyState
            className='min-h-[120px]'
            title={t('No verification records yet')}
          />
        }
      />
    )
  }

  return (
    <TitledCard
      title={t('Verification History')}
      description={t('Recorded verification evidence for {{model}}', {
        model: props.binding.upstream_model,
      })}
      icon={<History className='size-5' aria-hidden='true' />}
      action={
        <Button
          type='button'
          size='sm'
          variant='ghost'
          aria-label={t('Close verification history')}
          onClick={props.onClose}
        >
          <X className='size-4' aria-hidden='true' />
        </Button>
      }
    >
      <div data-testid='maas-binding-verifications-panel'>{renderContent()}</div>
    </TitledCard>
  )
}

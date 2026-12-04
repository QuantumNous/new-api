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
import { AlertTriangle, Boxes, ShieldAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { TitledCard } from '@/components/ui/titled-card'
import { maasQueryKeys } from '@/features/maas-tenant/query-keys'

import { getCatalogModelCapabilities } from './api'
import type { CatalogScopeParams } from './types'

export interface MaaSModelDetailProps {
  modelId: string
  scope?: CatalogScopeParams
}

function getReasonLabel(reason: string, t: (key: string) => string): string {
  switch (reason) {
    case 'preview_revision_not_ready':
      return t('Preview revision not ready')
    case 'evidence_not_ready':
      return t('Trusted verification evidence not ready')
    case 'pricing_not_ready':
      return t('Pricing not ready')
    case 'funding_not_ready':
      return t('Funding not ready')
    case 'route_not_ready':
      return t('Route not ready')
    case 'schema_not_validated':
      return t('Schema not validated')
    case 'delivery_not_ready':
      return t('Delivery not ready')
    default:
      return reason
  }
}

export function MaaSModelDetail(props: MaaSModelDetailProps) {
  const { t } = useTranslation()
  const scopeKey = {
    organizationId: props.scope?.organization_id ?? null,
    projectId: props.scope?.project_id ?? null,
  }

  const capabilitiesQuery = useQuery({
    queryKey: maasQueryKeys.catalogModelCapabilities(scopeKey, props.modelId),
    queryFn: ({ signal }) =>
      getCatalogModelCapabilities(props.modelId, props.scope, signal),
    enabled: Boolean(props.modelId),
  })

  if (capabilitiesQuery.isLoading) {
    return <LoadingState message={t('Loading model capabilities...')} />
  }

  if (capabilitiesQuery.isError) {
    return (
      <ErrorState
        title={t('Failed to load model details')}
        onRetry={() => {
          void capabilitiesQuery.refetch()
        }}
      />
    )
  }

  const capabilities = capabilitiesQuery.data
  if (!capabilities) {
    return (
      <EmptyState
        title={t('Model not found')}
        description={t(
          'This model is unavailable in the current catalog view.'
        )}
      />
    )
  }

  const isProjectScoped = Boolean(props.scope?.project_id)
  const notReadyReasons = capabilities.not_ready_reasons ?? []
  const operationScenarios = capabilities.operation_scenarios ?? []
  const hasPreviewMissing = notReadyReasons.includes(
    'preview_revision_not_ready'
  )
  const hasEvidenceNotReady = notReadyReasons.includes('evidence_not_ready')

  return (
    <TitledCard
      title={capabilities.public_model_id || props.modelId}
      description={
        capabilities.revision_id
          ? `${t('Approved Preview Revision')}: ${capabilities.revision_id}`
          : t('No preview revision selected')
      }
      icon={<Boxes className='size-5' aria-hidden='true' />}
      action={
        <StatusBadge
          label={
            capabilities.callable
              ? t('Callable')
              : t('Not Callable')
          }
          variant={capabilities.callable ? 'success' : 'warning'}
          copyable={false}
        />
      }
    >
      <div className='flex flex-col gap-4'>
        {/* Access & Visibility Summary */}
        <div className='flex flex-wrap items-center gap-2 text-sm'>
          <Badge variant='outline'>
            {t('Catalog Visible')}:{' '}
            {capabilities.catalog_visible ? t('Yes') : t('No')}
          </Badge>
          {isProjectScoped && (
            <Badge variant='outline'>
              {t('Project Allowed')}:{' '}
              {capabilities.project_allowed ? t('Yes') : t('No')}
            </Badge>
          )}
          {capabilities.revision_id && (
            <Badge variant='secondary' data-testid='maas-preview-revision-id'>
              {capabilities.revision_id}
            </Badge>
          )}
        </div>

        {/* Preview Revision Missing Alert */}
        {hasPreviewMissing && (
          <Alert variant='destructive' data-testid='maas-preview-not-ready'>
            <AlertTriangle className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Preview revision not ready')}</AlertTitle>
            <AlertDescription>
              {t(
                'No validated preview revision is currently assigned to this model.'
              )}
            </AlertDescription>
          </Alert>
        )}

        {/* Evidence Not Ready Alert */}
        {hasEvidenceNotReady && (
          <Alert variant='destructive' data-testid='maas-evidence-not-ready'>
            <ShieldAlert className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Trusted verification evidence not ready')}</AlertTitle>
            <AlertDescription>
              {t(
                'Effective scenarios remain empty and invocation is disabled until trusted contract verification passes.'
              )}
            </AlertDescription>
          </Alert>
        )}

        {/* All Not-Ready Reasons */}
        {notReadyReasons.length > 0 && (
          <div className='flex flex-col gap-1.5'>
            <span className='text-muted-foreground text-xs font-medium uppercase'>
              {t('Not Ready Reasons')}
            </span>
            <div className='flex flex-wrap gap-1.5'>
              {notReadyReasons.map((reason) => (
                <Badge key={reason} variant='destructive' title={reason}>
                  {getReasonLabel(reason, t)}
                </Badge>
              ))}
            </div>
          </div>
        )}

        {/* Effective Operation Scenarios */}
        <div className='flex flex-col gap-2'>
          <span className='text-muted-foreground text-xs font-medium uppercase'>
            {t('Effective Operation Scenarios')}
          </span>
          {operationScenarios.length > 0 ? (
            <div className='flex flex-wrap gap-1.5'>
              {operationScenarios.map((sc) => (
                <Badge
                  key={`${sc.operation}:${sc.scenario}`}
                  variant='secondary'
                >
                  {sc.operation}:{sc.scenario}
                </Badge>
              ))}
            </div>
          ) : (
            <p
              data-testid='maas-empty-effective-scenarios'
              className='text-muted-foreground text-sm'
            >
              {t('No effective operation scenarios available.')}
            </p>
          )}
        </div>

        {/* Strict P1 rule: Never render an invocation entry when callable=false */}
        {!capabilities.callable && (
          <p
            data-testid='maas-invocation-disabled-note'
            className='text-muted-foreground text-xs'
          >
            {t(
              'Invocation is currently unavailable for this model in the selected scope.'
            )}
          </p>
        )}
      </div>
    </TitledCard>
  )
}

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
import { Boxes } from 'lucide-react'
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
import { Label } from '@/components/ui/label'
import {
  NativeSelect,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { TitledCard } from '@/components/ui/titled-card'
import { maasQueryKeys } from '@/features/maas-tenant/query-keys'
import type { MaaSModality, MaaSOperation } from '@/features/maas-tenant/types'

import { listCatalogModels } from './api'
import { MaaSModelDetail } from './model-detail'
import type { CatalogModelSummary, CatalogScopeParams } from './types'

export interface MaaSCatalogWorkspaceProps {
  scope?: CatalogScopeParams
  initialSelectedModelId?: string | null
  onSelectModel?: (modelId: string) => void
}

const OPERATIONS: MaaSOperation[] = [
  'chat',
  'responses',
  'image.generate',
  'image.edit',
  'video.generate',
  'audio.synthesize',
  'audio.transcribe',
]

const MODALITIES: MaaSModality[] = ['text', 'image', 'video', 'audio']

export function MaaSCatalogWorkspace(props: MaaSCatalogWorkspaceProps) {
  const { t } = useTranslation()
  const [operation, setOperation] = React.useState<MaaSOperation | ''>('')
  const [modality, setModality] = React.useState<MaaSModality | ''>('')
  const [selectedModelId, setSelectedModelId] = React.useState<string | null>(
    props.initialSelectedModelId ?? null
  )

  const scopeKey = React.useMemo(
    () => ({
      organizationId: props.scope?.organization_id ?? null,
      projectId: props.scope?.project_id ?? null,
    }),
    [props.scope?.organization_id, props.scope?.project_id]
  )

  // Clear selected model detail when project/org scope changes so previous project data is never leaked.
  React.useEffect(() => {
    setSelectedModelId(props.initialSelectedModelId ?? null)
  }, [
    props.scope?.organization_id,
    props.scope?.project_id,
    props.initialSelectedModelId,
  ])

  const modelsQuery = useQuery({
    queryKey: maasQueryKeys.catalogModels(scopeKey, { operation, modality }),
    queryFn: ({ signal }) =>
      listCatalogModels(
        {
          organization_id: props.scope?.organization_id,
          project_id: props.scope?.project_id,
          operation,
          modality,
        },
        signal
      ),
  })

  const handleSelectModel = React.useCallback(
    (modelId: string) => {
      setSelectedModelId(modelId)
      props.onSelectModel?.(modelId)
    },
    [props]
  )

  const columns = React.useMemo<StaticDataTableColumn<CatalogModelSummary>[]>(
    () => [
      {
        id: 'public_model_id',
        header: t('Model'),
        cell: (row) => (
          <span className='font-mono text-sm font-medium'>
            {row.public_model_id}
          </span>
        ),
      },
      {
        id: 'visibility',
        header: t('Visibility'),
        cell: (row) => <Badge variant='outline'>{row.visibility}</Badge>,
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={row.status}
            variant={row.status === 'active' ? 'success' : 'neutral'}
            copyable={false}
          />
        ),
      },
      {
        id: 'actions',
        header: t('Actions'),
        cell: (row) => (
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => handleSelectModel(row.model_id)}
          >
            {t('Inspect Capabilities')}
          </Button>
        ),
      },
    ],
    [handleSelectModel, t]
  )

  const renderModelsContent = () => {
    if (modelsQuery.isLoading) {
      return <LoadingState message={t('Loading model catalog...')} />
    }
    if (modelsQuery.isError) {
      return (
        <ErrorState
          title={t('Failed to load model catalog')}
          onRetry={() => void modelsQuery.refetch()}
        />
      )
    }
    return (
      <StaticDataTable
        columns={columns}
        data={modelsQuery.data?.items ?? []}
        getRowKey={(row) => row.model_id}
        emptyContent={
          <EmptyState
            className='min-h-[160px]'
            title={t('No catalog models found')}
            description={t(
              'Adjust the filters or check project model permissions.'
            )}
          />
        }
      />
    )
  }

  return (
    <div className='flex flex-col gap-6'>
      <TitledCard
        title={t('Model Catalog')}
        description={
          props.scope?.project_id
            ? t('Project-scoped catalog view with dynamic effective scenarios.')
            : t('Public model catalog view.')
        }
        icon={<Boxes className='size-5' aria-hidden='true' />}
      >
        <div className='mb-4 grid gap-4 sm:grid-cols-2'>
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-catalog-op-filter'>{t('Operation')}</Label>
            <NativeSelect
              id='maas-catalog-op-filter'
              aria-label={t('Operation')}
              className='w-full'
              value={operation}
              onChange={(event) =>
                setOperation(event.target.value as MaaSOperation | '')
              }
            >
              <NativeSelectOption value=''>
                {t('All operations')}
              </NativeSelectOption>
              {OPERATIONS.map((op) => (
                <NativeSelectOption key={op} value={op}>
                  {op}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>

          <div className='flex flex-col gap-1.5'>
            <Label htmlFor='maas-catalog-mod-filter'>{t('Modality')}</Label>
            <NativeSelect
              id='maas-catalog-mod-filter'
              aria-label={t('Modality')}
              className='w-full'
              value={modality}
              onChange={(event) =>
                setModality(event.target.value as MaaSModality | '')
              }
            >
              <NativeSelectOption value=''>
                {t('All modalities')}
              </NativeSelectOption>
              {MODALITIES.map((mod) => (
                <NativeSelectOption key={mod} value={mod}>
                  {mod}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        </div>

        {renderModelsContent()}
      </TitledCard>

      {selectedModelId && (
        <MaaSModelDetail modelId={selectedModelId} scope={props.scope} />
      )}
    </div>
  )
}

export { MaaSModelDetail } from './model-detail'

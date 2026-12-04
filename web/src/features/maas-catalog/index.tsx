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
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { listCatalogModels } from './api'
import { MaaSModelDetail } from './model-detail'
import type {
  CatalogModelSummary,
  CatalogScopeParams,
  CatalogStatus,
  CatalogVisibility,
} from './types'

export interface MaaSCatalogWorkspaceProps {
  scope?: CatalogScopeParams
  initialSelectedModelId?: string | null
  onSelectModel?: (modelId: string) => void
}

const CATALOG_PAGE_SIZE = 20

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

function getVisibilityLabel(
  visibility: CatalogVisibility,
  t: (key: string) => string
): string {
  switch (visibility) {
    case 'public':
      return t('Public')
    case 'private':
      return t('Private')
    case 'unlisted':
      return t('Unlisted')
    default:
      return t(visibility)
  }
}

function getCatalogStatusLabel(
  status: CatalogStatus,
  t: (key: string) => string
): string {
  switch (status) {
    case 'active':
      return t('Active')
    case 'disabled':
      return t('Disabled')
    case 'archived':
      return t('Archived')
    default:
      return t(status)
  }
}

function getModalityLabel(
  modality: MaaSModality,
  t: (key: string) => string
): string {
  switch (modality) {
    case 'text':
      return t('Text')
    case 'image':
      return t('Image')
    case 'video':
      return t('Video')
    case 'audio':
      return t('Audio')
    default:
      return t(modality)
  }
}

export function MaaSCatalogWorkspace(props: MaaSCatalogWorkspaceProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [operation, setOperation] = React.useState<MaaSOperation | ''>('')
  const [modality, setModality] = React.useState<MaaSModality | ''>('')
  const [page, setPage] = React.useState(1)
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

  // Clear selected model detail and reset pagination when project/org scope changes.
  React.useEffect(() => {
    setSelectedModelId(props.initialSelectedModelId ?? null)
    setPage(1)
  }, [
    props.scope?.organization_id,
    props.scope?.project_id,
    props.initialSelectedModelId,
  ])

  const modelsQuery = useQuery({
    queryKey: maasQueryKeys.catalogModels(scopeKey, {
      operation,
      modality,
      page,
      size: CATALOG_PAGE_SIZE,
    }),
    queryFn: ({ signal }) =>
      listCatalogModels(
        {
          organization_id: props.scope?.organization_id,
          project_id: props.scope?.project_id,
          operation,
          modality,
          page,
          size: CATALOG_PAGE_SIZE,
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
        id: 'developer_key',
        header: t('Developer'),
        cell: (row) => (
          <span className='text-muted-foreground text-sm'>
            {row.developer_key || '—'}
          </span>
        ),
      },
      {
        id: 'operations',
        header: t('Operations'),
        cell: (row) => {
          const ops = row.operations ?? []
          if (ops.length === 0) {
            return <span className='text-muted-foreground text-sm'>—</span>
          }
          return (
            <div className='flex flex-wrap gap-1'>
              {ops.map((op) => (
                <Badge key={op} variant='secondary'>
                  {op}
                </Badge>
              ))}
            </div>
          )
        },
      },
      {
        id: 'modalities',
        header: t('Modalities'),
        cell: (row) => {
          const mods = row.modalities ?? []
          if (mods.length === 0) {
            return <span className='text-muted-foreground text-sm'>—</span>
          }
          return (
            <div className='flex flex-wrap gap-1'>
              {mods.map((mod) => (
                <Badge key={mod} variant='outline'>
                  {getModalityLabel(mod, t)}
                </Badge>
              ))}
            </div>
          )
        },
      },
      {
        id: 'visibility',
        header: t('Visibility'),
        cell: (row) => (
          <Badge variant='outline'>
            {getVisibilityLabel(row.visibility, t)}
          </Badge>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (row) => (
          <StatusBadge
            label={getCatalogStatusLabel(row.status, t)}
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

  const totalModels = modelsQuery.data?.total ?? 0
  const pageSize = modelsQuery.data?.size || CATALOG_PAGE_SIZE
  const totalPages = Math.max(1, Math.ceil(totalModels / pageSize))
  const showPagination = totalModels > pageSize || page > 1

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
      <div className='flex flex-col gap-3'>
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
        {showPagination && (
          <div
            className='flex flex-wrap items-center justify-between gap-2 border-t pt-3 text-sm'
            data-testid='maas-catalog-pagination'
          >
            <span className='text-muted-foreground'>
              {t('Page {{page}} of {{totalPages}} ({{total}} total)', {
                page: formatNumber(page, locale),
                totalPages: formatNumber(totalPages, locale),
                total: formatNumber(totalModels, locale),
              })}
            </span>
            <div className='flex items-center gap-2'>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={page <= 1}
                onClick={() => setPage((prev) => Math.max(1, prev - 1))}
              >
                {t('Previous')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={page >= totalPages}
                onClick={() =>
                  setPage((prev) => Math.min(totalPages, prev + 1))
                }
              >
                {t('Next')}
              </Button>
            </div>
          </div>
        )}
      </div>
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
              onChange={(event) => {
                setOperation(event.target.value as MaaSOperation | '')
                setPage(1)
              }}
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
              onChange={(event) => {
                setModality(event.target.value as MaaSModality | '')
                setPage(1)
              }}
            >
              <NativeSelectOption value=''>
                {t('All modalities')}
              </NativeSelectOption>
              {MODALITIES.map((mod) => (
                <NativeSelectOption key={mod} value={mod}>
                  {getModalityLabel(mod, t)}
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

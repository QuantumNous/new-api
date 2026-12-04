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
import { ChevronLeft, ChevronRight, X } from 'lucide-react'
import * as React from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  NativeSelect,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import type {
  CatalogStatus,
  CatalogVisibility,
} from '@/features/maas-catalog/types'
import type {
  MaaSOperation,
  OperationScenario,
} from '@/features/maas-tenant/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  parseOperationScenarios,
  type AdminCatalogModel,
  type AdminEndpointBinding,
  type AdminModelProduct,
  type AdminModelRevision,
  type BindingStatus,
} from './api'
import {
  COMMON_PROTOCOLS,
  formatJsonString,
  isCommonProtocol,
  STANDARD_OPERATIONS,
  validateJsonObject,
} from './helpers'

export interface TablePaginationProps {
  page: number
  pageSize: number
  total: number
  onPageChange: (nextPage: number) => void
  testId?: string
}

export function TablePagination(props: TablePaginationProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const totalPages = Math.max(1, Math.ceil(props.total / props.pageSize))

  if (totalPages <= 1) {
    return null
  }

  return (
    <div
      className='mt-3 flex items-center justify-between gap-2'
      data-testid={props.testId}
    >
      <span className='text-muted-foreground text-xs'>
        {t('Page {{page}} of {{totalPages}} ({{total}} items)', {
          page: formatNumber(props.page, locale),
          totalPages: formatNumber(totalPages, locale),
          total: formatNumber(props.total, locale),
        })}
      </span>
      <div className='flex items-center gap-1.5'>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={props.page <= 1}
          onClick={() => props.onPageChange(Math.max(1, props.page - 1))}
        >
          <ChevronLeft className='mr-1 size-3.5' aria-hidden='true' />
          {t('Previous')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={props.page >= totalPages}
          onClick={() =>
            props.onPageChange(Math.min(totalPages, props.page + 1))
          }
        >
          {t('Next')}
          <ChevronRight className='ml-1 size-3.5' aria-hidden='true' />
        </Button>
      </div>
    </div>
  )
}

export interface ProtocolFieldProps {
  idPrefix: string
  value: string
  onChange: (protocol: string) => void
}

export function ProtocolField(props: ProtocolFieldProps) {
  const { t } = useTranslation()
  const [useCustom, setUseCustom] = React.useState(
    () => Boolean(props.value) && !isCommonProtocol(props.value)
  )

  React.useEffect(() => {
    if (props.value && !isCommonProtocol(props.value)) {
      setUseCustom(true)
    } else if (isCommonProtocol(props.value)) {
      setUseCustom(false)
    }
  }, [props.value])

  const selectValue = useCustom ? 'custom' : props.value || 'openai'

  return (
    <div className='flex flex-col gap-2'>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={`${props.idPrefix}-protocol`}>{t('Protocol')}</Label>
        <NativeSelect
          id={`${props.idPrefix}-protocol`}
          aria-label={t('Protocol')}
          className='w-full'
          value={selectValue}
          onChange={(event) => {
            const next = event.target.value
            if (next === 'custom') {
              setUseCustom(true)
              if (isCommonProtocol(props.value)) {
                props.onChange('')
              }
            } else {
              setUseCustom(false)
              props.onChange(next)
            }
          }}
        >
          {COMMON_PROTOCOLS.map((proto) => (
            <NativeSelectOption key={proto} value={proto}>
              {proto}
            </NativeSelectOption>
          ))}
          <NativeSelectOption value='custom'>{t('Custom')}</NativeSelectOption>
        </NativeSelect>
      </div>
      {useCustom && (
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor={`${props.idPrefix}-protocol-custom`}>
            {t('Custom Protocol')}
          </Label>
          <Input
            id={`${props.idPrefix}-protocol-custom`}
            value={props.value}
            onChange={(event) => props.onChange(event.target.value)}
            placeholder={t('e.g. bedrock-converse')}
            required
          />
        </div>
      )}
    </div>
  )
}

export interface OperationScenariosEditorProps {
  idPrefix: string
  scenarios: OperationScenario[]
  onChange: React.Dispatch<React.SetStateAction<OperationScenario[]>>
  testId?: string
}

export function OperationScenariosEditor(props: OperationScenariosEditorProps) {
  const { t } = useTranslation()
  const [customOp, setCustomOp] = React.useState<MaaSOperation>('chat')
  const [customScenario, setCustomScenario] = React.useState('')

  const handleToggleDefault = (operation: MaaSOperation, checked: boolean) => {
    props.onChange((prev) => {
      const exists = prev.some(
        (sc) => sc.operation === operation && sc.scenario === 'default'
      )
      if (checked) {
        return exists ? prev : [...prev, { operation, scenario: 'default' }]
      }
      return prev.filter(
        (sc) => !(sc.operation === operation && sc.scenario === 'default')
      )
    })
  }

  const handleAddCustom = () => {
    const trimmed = customScenario.trim()
    if (!trimmed) return
    props.onChange((prev) => {
      const exists = prev.some(
        (sc) => sc.operation === customOp && sc.scenario === trimmed
      )
      if (exists) return prev
      return [...prev, { operation: customOp, scenario: trimmed }]
    })
    setCustomScenario('')
  }

  const handleRemove = (target: OperationScenario) => {
    props.onChange((prev) =>
      prev.filter(
        (sc) =>
          !(
            sc.operation === target.operation && sc.scenario === target.scenario
          )
      )
    )
  }

  return (
    <div className='flex flex-col gap-2'>
      <Label>{t('Operation Scenarios')}</Label>
      <div className='flex flex-wrap gap-3 rounded-md border p-3'>
        {STANDARD_OPERATIONS.map((op) => {
          const inputId = `${props.idPrefix}-op-${op}`
          const checked = props.scenarios.some(
            (sc) => sc.operation === op && sc.scenario === 'default'
          )
          return (
            <label
              key={op}
              htmlFor={inputId}
              className='inline-flex cursor-pointer items-center gap-1.5 text-xs'
            >
              <Checkbox
                id={inputId}
                checked={checked}
                onCheckedChange={(next) =>
                  handleToggleDefault(op, Boolean(next))
                }
              />
              <span>{`${op}:default`}</span>
            </label>
          )
        })}
      </div>
      <div className='flex flex-wrap items-end gap-2'>
        <div className='flex min-w-[140px] flex-1 flex-col gap-1'>
          <Label htmlFor={`${props.idPrefix}-custom-op`}>
            {t('Operation')}
          </Label>
          <NativeSelect
            id={`${props.idPrefix}-custom-op`}
            aria-label={t('Operation')}
            className='w-full'
            value={customOp}
            onChange={(event) =>
              setCustomOp(event.target.value as MaaSOperation)
            }
          >
            {STANDARD_OPERATIONS.map((op) => (
              <NativeSelectOption key={op} value={op}>
                {op}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <div className='flex min-w-[140px] flex-1 flex-col gap-1'>
          <Label htmlFor={`${props.idPrefix}-custom-scenario`}>
            {t('Scenario')}
          </Label>
          <Input
            id={`${props.idPrefix}-custom-scenario`}
            value={customScenario}
            onChange={(event) => setCustomScenario(event.target.value)}
            placeholder={t('e.g. streaming')}
          />
        </div>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={!customScenario.trim()}
          onClick={handleAddCustom}
        >
          {t('Add Scenario')}
        </Button>
      </div>
      {props.scenarios.length > 0 && (
        <div className='flex flex-wrap gap-1.5' data-testid={props.testId}>
          {props.scenarios.map((sc) => {
            const label = `${sc.operation}:${sc.scenario}`
            return (
              <Badge
                key={label}
                variant='secondary'
                className='inline-flex items-center gap-1'
              >
                <span>{label}</span>
                <button
                  type='button'
                  className='hover:text-foreground text-muted-foreground rounded-sm p-0.5'
                  aria-label={t('Remove scenario {{scenario}}', {
                    scenario: label,
                  })}
                  onClick={() => handleRemove(sc)}
                >
                  <X className='size-3' aria-hidden='true' />
                </button>
              </Badge>
            )
          })}
        </div>
      )}
    </div>
  )
}

export interface EditProductDialogProps {
  product: AdminModelProduct | null
  isPending: boolean
  onClose: () => void
  onSubmit: (input: {
    product: AdminModelProduct
    name: string
    developer_key: string
    description: string
    status: CatalogStatus
  }) => void
}

export function EditProductDialog(props: EditProductDialogProps) {
  const { t } = useTranslation()
  const [name, setName] = React.useState('')
  const [developerKey, setDeveloperKey] = React.useState('')
  const [description, setDescription] = React.useState('')
  const [status, setStatus] = React.useState<CatalogStatus>('active')

  React.useEffect(() => {
    if (props.product) {
      setName(props.product.name)
      setDeveloperKey(props.product.developer_key)
      setDescription(props.product.description ?? '')
      setStatus(props.product.status)
    }
  }, [props.product])

  return (
    <Dialog
      open={props.product !== null}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Edit Product')}
      description={
        props.product
          ? t('Update metadata and status for {{key}}.', {
              key: props.product.product_key,
            })
          : undefined
      }
    >
      <form
        className='flex flex-col gap-4'
        onSubmit={(event) => {
          event.preventDefault()
          if (!props.product) return
          const trimmedName = name.trim()
          const trimmedDeveloper = developerKey.trim()
          if (!trimmedName || !trimmedDeveloper) return
          props.onSubmit({
            product: props.product,
            name: trimmedName,
            developer_key: trimmedDeveloper,
            description: description.trim(),
            status,
          })
        }}
      >
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-product-name'>{t('Name')}</Label>
          <Input
            id='maas-edit-product-name'
            value={name}
            onChange={(event) => setName(event.target.value)}
            required
          />
        </div>
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-product-developer'>
            {t('Developer Key')}
          </Label>
          <Input
            id='maas-edit-product-developer'
            value={developerKey}
            onChange={(event) => setDeveloperKey(event.target.value)}
            required
          />
        </div>
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-product-description'>
            {t('Description')}
          </Label>
          <Textarea
            id='maas-edit-product-description'
            value={description}
            onChange={(event) => setDescription(event.target.value)}
          />
        </div>
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-product-status'>{t('Status')}</Label>
          <NativeSelect
            id='maas-edit-product-status'
            aria-label={t('Status')}
            className='w-full'
            value={status}
            onChange={(event) => setStatus(event.target.value as CatalogStatus)}
          >
            <NativeSelectOption value='active'>{t('Active')}</NativeSelectOption>
            <NativeSelectOption value='disabled'>
              {t('Disabled')}
            </NativeSelectOption>
            <NativeSelectOption value='archived'>
              {t('Archived')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='flex justify-end gap-2 pt-2'>
          <Button type='button' variant='outline' onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            disabled={
              props.isPending || !name.trim() || !developerKey.trim()
            }
          >
            {t('Save Changes')}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

export interface EditCatalogModelDialogProps {
  model: AdminCatalogModel | null
  isPending: boolean
  onClose: () => void
  onSubmit: (input: {
    model: AdminCatalogModel
    visibility: CatalogVisibility
    status: CatalogStatus
  }) => void
}

export function EditCatalogModelDialog(props: EditCatalogModelDialogProps) {
  const { t } = useTranslation()
  const [visibility, setVisibility] =
    React.useState<CatalogVisibility>('private')
  const [status, setStatus] = React.useState<CatalogStatus>('active')

  React.useEffect(() => {
    if (props.model) {
      setVisibility(props.model.visibility)
      setStatus(props.model.status)
    }
  }, [props.model])

  return (
    <Dialog
      open={props.model !== null}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Edit Catalog Model')}
      description={
        props.model
          ? t('Update visibility and lifecycle status for {{model}}.', {
              model: props.model.public_model_id,
            })
          : undefined
      }
    >
      <form
        className='flex flex-col gap-4'
        onSubmit={(event) => {
          event.preventDefault()
          if (!props.model) return
          props.onSubmit({
            model: props.model,
            visibility,
            status,
          })
        }}
      >
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-model-visibility'>{t('Visibility')}</Label>
          <NativeSelect
            id='maas-edit-model-visibility'
            aria-label={t('Visibility')}
            className='w-full'
            value={visibility}
            onChange={(event) =>
              setVisibility(event.target.value as CatalogVisibility)
            }
          >
            <NativeSelectOption value='private'>
              {t('Private')}
            </NativeSelectOption>
            <NativeSelectOption value='unlisted'>
              {t('Unlisted')}
            </NativeSelectOption>
            <NativeSelectOption value='public'>
              {t('Public')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-model-status'>{t('Status')}</Label>
          <NativeSelect
            id='maas-edit-model-status'
            aria-label={t('Status')}
            className='w-full'
            value={status}
            onChange={(event) => setStatus(event.target.value as CatalogStatus)}
          >
            <NativeSelectOption value='active'>{t('Active')}</NativeSelectOption>
            <NativeSelectOption value='disabled'>
              {t('Disabled')}
            </NativeSelectOption>
            <NativeSelectOption value='archived'>
              {t('Archived')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='flex justify-end gap-2 pt-2'>
          <Button type='button' variant='outline' onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button type='submit' disabled={props.isPending}>
            {t('Save Changes')}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

export interface EditRevisionSchemaDialogProps {
  revision: AdminModelRevision | null
  canWrite: boolean
  isPending: boolean
  onClose: () => void
  onSubmit: (input: {
    revision: AdminModelRevision
    capability_schema: string
  }) => void
}

export function EditRevisionSchemaDialog(props: EditRevisionSchemaDialogProps) {
  const { t } = useTranslation()
  const [schemaText, setSchemaText] = React.useState('')
  const [schemaError, setSchemaError] = React.useState<string | null>(null)

  const isEditable =
    props.revision?.lifecycle === 'draft' && props.canWrite

  React.useEffect(() => {
    if (props.revision) {
      setSchemaText(formatJsonString(props.revision.capability_schema))
      setSchemaError(null)
    }
  }, [props.revision])

  let description: string | undefined
  if (props.revision) {
    description = isEditable
      ? t('Edit the JSON capability schema for draft revision {{rev}}.', {
          rev: props.revision.revision,
        })
      : t('Read-only capability schema for revision {{rev}}.', {
          rev: props.revision.revision,
        })
  }

  return (
    <Dialog
      open={props.revision !== null}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={
        isEditable
          ? t('Edit Capability Schema')
          : t('View Capability Schema')
      }
      description={description}
    >
      <form
        className='flex flex-col gap-4'
        onSubmit={(event) => {
          event.preventDefault()
          if (!props.revision || !isEditable) return
          const trimmed = schemaText.trim()
          if (!trimmed) return
          const result = validateJsonObject(trimmed)
          if (!result.ok) {
            setSchemaError(
              result.reason === 'not_object'
                ? t('Capability schema must be a valid JSON object')
                : t('Capability schema must be valid JSON')
            )
            return
          }
          setSchemaError(null)
          props.onSubmit({
            revision: props.revision,
            capability_schema: trimmed,
          })
        }}
      >
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-revision-schema'>
            {t('Capability Schema (JSON)')}
          </Label>
          <Textarea
            id='maas-edit-revision-schema'
            className='min-h-[240px] font-mono text-xs'
            value={schemaText}
            readOnly={!isEditable}
            onChange={(event) => {
              setSchemaText(event.target.value)
              if (schemaError) setSchemaError(null)
            }}
            required
          />
          {schemaError && (
            <p className='text-destructive text-xs'>{schemaError}</p>
          )}
        </div>
        <div className='flex justify-end gap-2 pt-2'>
          <Button type='button' variant='outline' onClick={props.onClose}>
            {isEditable ? t('Cancel') : t('Close')}
          </Button>
          {isEditable && (
            <Button
              type='submit'
              disabled={props.isPending || !schemaText.trim()}
            >
              {t('Save Schema')}
            </Button>
          )}
        </div>
      </form>
    </Dialog>
  )
}

export interface EditBindingDialogProps {
  binding: AdminEndpointBinding | null
  isPending: boolean
  onClose: () => void
  onSubmit: (input: {
    binding: AdminEndpointBinding
    upstream_model: string
    protocol: string
    status: BindingStatus
    operation_scenarios: OperationScenario[]
    execution_config?: Record<string, unknown>
  }) => void
}

export function EditBindingDialog(props: EditBindingDialogProps) {
  const { t } = useTranslation()
  const [upstreamModel, setUpstreamModel] = React.useState('')
  const [protocol, setProtocol] = React.useState('openai')
  const [status, setStatus] = React.useState<BindingStatus>('active')
  const [scenarios, setScenarios] = React.useState<OperationScenario[]>([])
  const [executionConfigText, setExecutionConfigText] = React.useState('')
  const [executionConfigError, setExecutionConfigError] = React.useState<
    string | null
  >(null)

  React.useEffect(() => {
    if (props.binding) {
      setUpstreamModel(props.binding.upstream_model)
      setProtocol(props.binding.protocol)
      setStatus(props.binding.status)
      setScenarios(parseOperationScenarios(props.binding.operation_scenarios))
      setExecutionConfigText('')
      setExecutionConfigError(null)
    }
  }, [props.binding])

  return (
    <Dialog
      open={props.binding !== null}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Edit Endpoint Binding')}
      description={
        props.binding
          ? t('Update upstream routing and status for channel #{{channelId}}.', {
              channelId: props.binding.channel_id,
            })
          : undefined
      }
    >
      <form
        className='flex flex-col gap-4'
        onSubmit={(event) => {
          event.preventDefault()
          if (!props.binding) return
          const trimmedUpstream = upstreamModel.trim()
          const trimmedProtocol = protocol.trim()
          if (!trimmedUpstream || !trimmedProtocol || scenarios.length === 0) {
            return
          }
          let executionConfig: Record<string, unknown> | undefined
          const trimmedExecConfig = executionConfigText.trim()
          if (trimmedExecConfig) {
            const result = validateJsonObject(trimmedExecConfig)
            if (!result.ok) {
              setExecutionConfigError(
                result.reason === 'not_object'
                  ? t('Execution config must be a valid JSON object')
                  : t('Execution config must be valid JSON')
              )
              return
            }
            executionConfig = result.value
          }
          setExecutionConfigError(null)
          props.onSubmit({
            binding: props.binding,
            upstream_model: trimmedUpstream,
            protocol: trimmedProtocol,
            status,
            operation_scenarios: scenarios,
            execution_config: executionConfig,
          })
        }}
      >
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-binding-upstream-model'>
            {t('Upstream Model')}
          </Label>
          <Input
            id='maas-edit-binding-upstream-model'
            value={upstreamModel}
            onChange={(event) => setUpstreamModel(event.target.value)}
            required
          />
        </div>
        <ProtocolField
          idPrefix='maas-edit-binding'
          value={protocol}
          onChange={setProtocol}
        />
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-binding-status'>{t('Status')}</Label>
          <NativeSelect
            id='maas-edit-binding-status'
            aria-label={t('Status')}
            className='w-full'
            value={status}
            onChange={(event) => setStatus(event.target.value as BindingStatus)}
          >
            <NativeSelectOption value='active'>{t('Active')}</NativeSelectOption>
            <NativeSelectOption value='disabled'>
              {t('Disabled')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <OperationScenariosEditor
          idPrefix='maas-edit-binding'
          scenarios={scenarios}
          onChange={setScenarios}
          testId='maas-edit-binding-selected-scenarios'
        />
        <div className='flex flex-col gap-1.5'>
          <Label htmlFor='maas-edit-binding-exec-config'>
            {t('Execution Config (Optional JSON)')}
          </Label>
          <Textarea
            id='maas-edit-binding-exec-config'
            className='min-h-[90px] font-mono text-xs'
            value={executionConfigText}
            onChange={(event) => {
              setExecutionConfigText(event.target.value)
              if (executionConfigError) setExecutionConfigError(null)
            }}
            placeholder={t('Leave empty to keep existing config')}
          />
          {executionConfigError && (
            <p className='text-destructive text-xs'>{executionConfigError}</p>
          )}
        </div>
        <div className='flex justify-end gap-2 pt-2'>
          <Button type='button' variant='outline' onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            disabled={
              props.isPending ||
              !upstreamModel.trim() ||
              !protocol.trim() ||
              scenarios.length === 0
            }
          >
            {t('Save Changes')}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

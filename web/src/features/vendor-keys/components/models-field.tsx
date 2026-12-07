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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { MultiSelect } from '@/components/multi-select'
import { Label } from '@/components/ui/label'

import { usePoolModelsQuery } from '../hooks/use-vendor-keys'
import { joinModels, splitModels, unavailableModels } from '../lib/models'

type ModelsFieldProps = {
  id: string
  /** The models as the forms and the backend keep them: comma separated. */
  value: string
  onChange: (value: string) => void
  /** Pool cloud type of the key (aws, azure, ...); it picks the options. */
  cloudType: string
  /** An admin reads the model map; a vendor the models of its own route. */
  admin?: boolean
}

/**
 * The models of a key, picked from the ones the platform has mapped for the
 * cloud type of the key. A name can still be typed or a comma separated list
 * pasted: the list may fail to load, and the backend checks every name
 * anyway. A vendor is told at once which chosen names it would refuse.
 */
export function ModelsField(props: ModelsFieldProps) {
  const { t } = useTranslation()
  const query = usePoolModelsQuery(props.admin === true)
  const loaded = query.data !== undefined && !query.isError
  const available = useMemo(
    () => query.data?.[props.cloudType] ?? [],
    [query.data, props.cloudType]
  )
  const options = useMemo(
    () => available.map((name) => ({ label: name, value: name })),
    [available]
  )
  const selected = useMemo(() => splitModels(props.value), [props.value])
  // An admin upload is not checked against the model map.
  const unavailable =
    loaded && !props.admin ? unavailableModels(selected, available) : []

  return (
    <div className='grid gap-2'>
      <Label htmlFor={props.id}>{t('Models')}</Label>
      <MultiSelect
        id={props.id}
        options={options}
        selected={selected}
        onChange={(names) => props.onChange(joinModels(names))}
        placeholder={t('Select models')}
        allowCreate
      />
      {unavailable.length > 0 ? (
        <p className='text-destructive text-xs' role='alert'>
          {t('Not available for this type: {{models}}', {
            models: unavailable.join(', '),
          })}
        </p>
      ) : (
        <p className='text-muted-foreground text-xs'>
          {t(
            'Choose the models this key supports. No model redirect is needed.'
          )}
        </p>
      )}
    </div>
  )
}

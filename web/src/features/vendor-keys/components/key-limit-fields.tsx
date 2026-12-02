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
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import {
  KEY_LIMIT_FIELDS,
  type KeyLimitField,
  type KeyLimitFormValues,
} from '../lib/edit-key'

const LIMIT_LABEL_KEYS: Record<KeyLimitField, string> = {
  tpmLimit: 'TPM limit',
  tpmStart: 'Starting TPM',
  rpmLimit: 'RPM limit',
  dailyUsdLimit: 'Daily USD limit',
}

type KeyLimitFieldsProps = {
  /** Prefix of the input ids, unique per dialog. */
  idPrefix: string
  values: Partial<KeyLimitFormValues>
  invalid: KeyLimitField[]
  onChange: (field: KeyLimitField, value: string) => void
}

/** The per-key limits of the add and edit dialogs, with their errors. */
export function KeyLimitFields(props: KeyLimitFieldsProps) {
  const { t } = useTranslation()
  return (
    <div className='grid gap-2'>
      <div className='grid gap-4 sm:grid-cols-2'>
        {KEY_LIMIT_FIELDS.map((field) => {
          const id = `${props.idPrefix}-${field}`
          const isInvalid = props.invalid.includes(field)
          return (
            <div className='grid gap-2' key={field}>
              <Label htmlFor={id}>{t(LIMIT_LABEL_KEYS[field])}</Label>
              <Input
                id={id}
                inputMode='decimal'
                aria-invalid={isInvalid}
                aria-describedby={isInvalid ? `${id}-error` : undefined}
                value={props.values[field] ?? ''}
                onChange={(event) => props.onChange(field, event.target.value)}
              />
              {isInvalid && (
                <p
                  id={`${id}-error`}
                  className='text-destructive text-xs'
                  role='alert'
                >
                  {field === 'dailyUsdLimit'
                    ? t('Enter an amount of at least 0 and below 1e12.')
                    : t('Enter a whole number of at least 0.')}
                </p>
              )}
            </div>
          )
        })}
      </div>
      <p className='text-muted-foreground text-xs'>
        {t('0 means no limit of its own.')}
      </p>
    </div>
  )
}

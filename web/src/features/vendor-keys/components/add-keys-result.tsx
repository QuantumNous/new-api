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

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'

import { rejectionLabelKey } from '../lib/add-keys'
import type { AddKeysResult } from '../types'

/** What an upload did: how many keys were added and why each other failed. */
export function AddKeysResultPanel(props: { result: AddKeysResult }) {
  const { t } = useTranslation()
  const created = props.result.ids?.length ?? 0
  const rejected = props.result.rejected ?? []

  return (
    <Alert
      variant={rejected.length > 0 ? 'destructive' : 'default'}
      data-testid='add-keys-result'
    >
      <AlertTitle>
        {t('{{created}} added, {{rejected}} rejected', {
          created,
          rejected: rejected.length,
        })}
      </AlertTitle>
      {rejected.length > 0 && (
        <AlertDescription>
          <ul className='mt-1 list-disc space-y-0.5 pl-4'>
            {rejected.map((item) => (
              <li key={`${item.input_index}-${item.reason}`}>
                {t('Entry #{{index}}', { index: item.input_index + 1 })}
                {': '}
                {t(rejectionLabelKey(item.reason))}{' '}
                <code className='text-xs'>({item.reason})</code>
              </li>
            ))}
          </ul>
        </AlertDescription>
      )}
    </Alert>
  )
}

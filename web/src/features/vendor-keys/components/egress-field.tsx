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

import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import { invalidEgress } from '../lib/add-keys'

/** What an edit dialog knows of the stored proxy: never the URL itself. */
export type StoredEgress = {
  hasEgress: boolean
  /** scheme://host:port, or '' when there is none or it cannot be read. */
  host: string
}

type EgressFieldProps = {
  idPrefix: string
  value: string
  onChange: (value: string) => void
  /** Edit dialogs only: the proxy the key has now. */
  stored?: StoredEgress
  /** Edit dialogs only: the stored proxy is to be removed. */
  clear?: boolean
  onClearChange?: (clear: boolean) => void
}

/**
 * The egress proxy URL of one key, optional. It is typed masked and never
 * prefilled: the stored URL is not sent to the browser.
 */
export function EgressField(props: EgressFieldProps) {
  const { t } = useTranslation()
  const id = `${props.idPrefix}-egress`
  const clear = props.clear === true
  const bad = !clear && invalidEgress(props.value)
  const stored = props.stored

  return (
    <div className='grid gap-2'>
      <Label htmlFor={id}>{t('Egress proxy URL')}</Label>
      <Input
        id={id}
        type='password'
        autoComplete='new-password'
        spellCheck={false}
        placeholder='http://user:password@host:port'
        disabled={clear}
        aria-invalid={bad}
        aria-describedby={bad ? `${id}-error` : `${id}-hint`}
        value={clear ? '' : props.value}
        onChange={(event) => props.onChange(event.target.value)}
      />
      <p id={`${id}-hint`} className='text-muted-foreground text-xs'>
        {stored === undefined ? (
          t(
            'Optional. With a proxy, the requests of the key leave through it only; without one they leave through the default egress of the platform. Several keys may share one. It is stored encrypted and never shown again.'
          )
        ) : (
          <>
            {stored.host ? (
              <>
                {t('Current egress:')}{' '}
                <span className='font-mono'>{stored.host}</span>.
              </>
            ) : (
              t(
                stored.hasEgress
                  ? 'The stored egress proxy cannot be read.'
                  : 'No egress proxy of its own.'
              )
            )}{' '}
            {t(
              'Leave empty to keep it. With a new proxy the key is verified again and takes no traffic until it passes.'
            )}
          </>
        )}
      </p>
      {bad && (
        <p id={`${id}-error`} className='text-destructive text-xs' role='alert'>
          {t(
            'Enter an http, https, socks5 or socks5h proxy URL with no path, for example http://user:password@host:8080'
          )}
        </p>
      )}
      {stored?.hasEgress && props.onClearChange && (
        <div className='flex items-center gap-2'>
          <Checkbox
            id={`${id}-clear`}
            checked={clear}
            onCheckedChange={(checked) =>
              props.onClearChange?.(checked === true)
            }
          />
          <Label htmlFor={`${id}-clear`} className='font-normal'>
            {t('Remove the egress proxy of this key')}
          </Label>
        </div>
      )}
    </div>
  )
}

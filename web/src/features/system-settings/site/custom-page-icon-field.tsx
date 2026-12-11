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

import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  CUSTOM_PAGE_ICON_OPTIONS,
  customPageIcon,
} from '@/features/custom-pages/lib/icons'

type CustomPageIconFieldProps = {
  value?: string
  disabled?: boolean
  onBlur?: () => void
  onChange: (value: string) => void
  id?: string
  'aria-describedby'?: string
  'aria-invalid'?: boolean
}

export function CustomPageIconField(props: CustomPageIconFieldProps) {
  const { t } = useTranslation()
  const SelectedIcon = customPageIcon(props.value)
  const items = CUSTOM_PAGE_ICON_OPTIONS.map((option) => ({
    value: option.value as string,
    label: t(option.label),
  }))

  return (
    <Select
      items={items}
      value={props.value ?? 'pages'}
      onValueChange={(value) => props.onChange(value ?? 'pages')}
      disabled={props.disabled}
    >
      <SelectTrigger
        id={props.id}
        aria-label={t('Menu icon')}
        aria-describedby={props['aria-describedby']}
        aria-invalid={props['aria-invalid']}
        className='w-full sm:w-48'
        onBlur={props.onBlur}
      >
        <SelectedIcon aria-hidden='true' />
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false}>
        <SelectGroup>
          {CUSTOM_PAGE_ICON_OPTIONS.map((option) => (
            <SelectItem key={option.value} value={option.value}>
              <option.Icon aria-hidden='true' />
              {t(option.label)}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}

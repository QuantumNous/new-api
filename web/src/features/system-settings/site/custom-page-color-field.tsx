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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  CUSTOM_PAGE_HIGHLIGHT_PRESETS,
  customPageHighlightHex,
  isCustomPageHexColor,
} from '@/lib/custom-pages'
import { cn } from '@/lib/utils'

const CUSTOM_COLOR_FALLBACK = '#3b82f6'

type CustomPageColorFieldProps = {
  value: string
  disabled?: boolean
  onBlur?: () => void
  onChange: (value: string) => void
  id?: string
  'aria-describedby'?: string
  'aria-invalid'?: boolean
}

function ColorDot(props: { color: string }) {
  return (
    <span
      aria-hidden='true'
      className='size-3 shrink-0 rounded-full border border-black/10 dark:border-white/20'
      style={{ backgroundColor: props.color }}
    />
  )
}

function CustomColorSwatch(props: {
  value: string
  disabled?: boolean
  onBlur?: () => void
  onChange: (value: string) => void
}) {
  const { t } = useTranslation()
  const isCustom = isCustomPageHexColor(props.value)

  return (
    <div className='flex items-center gap-2'>
      <label
        className={cn(
          'relative inline-flex size-9 shrink-0 cursor-pointer items-center justify-center overflow-hidden rounded-md border focus-within:ring-2 focus-within:ring-ring',
          props.disabled && 'pointer-events-none opacity-50'
        )}
        style={
          isCustom
            ? { backgroundColor: props.value }
            : {
                backgroundImage:
                  'conic-gradient(#ef4444, #f97316, #eab308, #22c55e, #06b6d4, #3b82f6, #a855f7, #ef4444)',
              }
        }
        title={t('Custom color')}
      >
        <input
          type='color'
          className='sr-only'
          value={isCustom ? props.value : CUSTOM_COLOR_FALLBACK}
          disabled={props.disabled}
          aria-label={t('Custom color')}
          onBlur={props.onBlur}
          onChange={(event) => props.onChange(event.target.value)}
        />
      </label>
      <Input
        value={props.value.startsWith('#') ? props.value : ''}
        disabled={props.disabled}
        aria-label={t('Custom color')}
        placeholder='#RRGGBB'
        maxLength={7}
        className='w-28 font-mono'
        onBlur={props.onBlur}
        onChange={(event) => props.onChange(event.target.value.trim())}
      />
    </div>
  )
}

export function CustomPageColorField(props: CustomPageColorFieldProps) {
  const { t } = useTranslation()
  const isCustom = isCustomPageHexColor(props.value)
  const items = [
    { value: '', label: t('Follow theme') },
    ...CUSTOM_PAGE_HIGHLIGHT_PRESETS.map((preset) => ({
      value: preset.value as string,
      label: t(preset.label),
    })),
    ...(isCustom ? [{ value: props.value, label: props.value }] : []),
  ]

  return (
    <div className='flex flex-wrap items-center gap-2'>
      <Select
        items={items}
        name='highlightColor'
        value={props.value}
        onValueChange={(value) => props.onChange(value ?? '')}
        disabled={props.disabled}
      >
        <SelectTrigger
          id={props.id}
          aria-label={t('Highlight color')}
          aria-describedby={props['aria-describedby']}
          aria-invalid={props['aria-invalid']}
          className='w-full sm:w-48'
          onBlur={props.onBlur}
        >
          {props.value !== '' && (
            <ColorDot
              color={
                customPageHighlightHex(props.value) ?? CUSTOM_COLOR_FALLBACK
              }
            />
          )}
          <SelectValue />
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false}>
          <SelectGroup>
            {items.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.value === '' ? (
                  <span
                    aria-hidden='true'
                    className='bg-primary/20 border-primary/40 size-3 shrink-0 rounded-full border'
                  />
                ) : (
                  <ColorDot
                    color={
                      customPageHighlightHex(item.value) ??
                      CUSTOM_COLOR_FALLBACK
                    }
                  />
                )}
                {item.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
      <CustomColorSwatch
        value={props.value}
        disabled={props.disabled}
        onBlur={props.onBlur}
        onChange={props.onChange}
      />
    </div>
  )
}

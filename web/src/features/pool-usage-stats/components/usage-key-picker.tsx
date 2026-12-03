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
import { ArrowDown01Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'

import type { UsageKeyOption } from '../types'

type UsageKeyPickerProps = {
  keys: UsageKeyOption[]
  /** Applied selection; empty means every key. */
  value: number[]
  /** Called once, when the panel closes, with the new selection. */
  onCommit: (ids: number[]) => void
}

function matchesSearch(key: UsageKeyOption, search: string): boolean {
  const query = search.trim().toLowerCase().replace(/^#/, '')
  if (!query) return true
  return (
    String(key.id).includes(query) || key.name.toLowerCase().includes(query)
  )
}

/**
 * Multi-select of keys with a search box. Ticking keys only changes the
 * panel; the page asks for new figures once, when the panel closes.
 */
export function UsageKeyPicker(props: UsageKeyPickerProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [pending, setPending] = useState<number[]>(props.value)
  const [search, setSearch] = useState('')
  const names = useMemo(
    () => new Map(props.keys.map((key) => [key.id, key.name])),
    [props.keys]
  )
  const visible = props.keys.filter((key) => matchesSearch(key, search))

  const handleOpenChange = (next: boolean) => {
    if (next) {
      setPending(props.value)
      setSearch('')
    } else {
      // Every key ticked is the same as no key filter.
      const all = props.keys.length > 0 && pending.length >= props.keys.length
      props.onCommit(all ? [] : pending)
    }
    setOpen(next)
  }

  const toggle = (id: number, checked: boolean) => {
    setPending((current) => {
      const next = new Set(current)
      if (checked) next.add(id)
      else next.delete(id)
      return [...next].sort((a, b) => a - b)
    })
  }

  const shown = open ? pending : props.value
  let label = t('All keys')
  if (shown.length === 1) {
    const name = names.get(shown[0])
    label = name ? `#${shown[0]} ${name}` : `#${shown[0]}`
  } else if (shown.length > 1) {
    label = t('{{n}} selected: {{ids}}', {
      n: shown.length,
      ids: shown.map((id) => `#${id}`).join(', '),
    })
  }

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        render={
          <Button
            variant='outline'
            size='sm'
            aria-label={t('Key', { context: 'poolUsage' })}
            className='w-64 justify-between font-normal'
          />
        }
      >
        <span className='truncate'>{label}</span>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          strokeWidth={2}
          className='text-muted-foreground size-4 shrink-0'
          aria-hidden='true'
        />
      </PopoverTrigger>
      <PopoverContent align='start' className='w-72 gap-2 p-2'>
        <Input
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          placeholder={t('Search key ID or name')}
          aria-label={t('Search key ID or name')}
          className='h-8'
        />
        <div
          className='max-h-64 overflow-y-auto'
          role='group'
          aria-label={t('Keys', { context: 'poolUsage' })}
        >
          {visible.length === 0 && (
            <div className='text-muted-foreground px-2 py-1.5 text-xs'>
              {t('No matching keys')}
            </div>
          )}
          {visible.map((key) => (
            <label
              key={key.id}
              className='hover:bg-muted flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-sm'
            >
              <Checkbox
                aria-label={`#${key.id} ${key.name}`}
                checked={pending.includes(key.id)}
                onCheckedChange={(checked) => toggle(key.id, checked === true)}
              />
              <span className='text-primary font-mono text-xs font-semibold'>
                #{key.id}
              </span>
              <span className='truncate'>{key.name}</span>
            </label>
          ))}
        </div>
        <div className='flex items-center justify-between border-t pt-2'>
          <Button variant='ghost' size='sm' onClick={() => setPending([])}>
            {t('All keys')}
          </Button>
          <Button size='sm' onClick={() => handleOpenChange(false)}>
            {t('Done')}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  )
}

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
import { Check, ChevronsUpDown, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { useDebounce } from '@/hooks'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { searchShareableUsers } from '../api'
import { ERROR_MESSAGES } from '../constants'
import type { SharedUser } from '../types'

type ApiKeyShareUserComboboxProps = {
  value: SharedUser | null
  onValueChange: (value: SharedUser | null) => void
  disabled?: boolean
  // Supplied by FormControl and forwarded to the trigger.
  id?: string
  'aria-describedby'?: string
  'aria-invalid'?: boolean
}

function sharedUserLabel(user: SharedUser) {
  return user.display_name
    ? `${user.username} (${user.display_name})`
    : user.username
}

export function ApiKeyShareUserCombobox({
  value,
  onValueChange,
  disabled,
  id,
  'aria-describedby': ariaDescribedBy,
  'aria-invalid': ariaInvalid,
}: ApiKeyShareUserComboboxProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [searchValue, setSearchValue] = useState('')
  const keyword = useDebounce(searchValue.trim(), 300)

  const { data: options = [], isFetching: searching } = useQuery({
    queryKey: ['shareable-users', keyword],
    queryFn: async () => {
      const res = await searchShareableUsers(keyword)
      if (!res.success) {
        throw createServerError(res, t(ERROR_MESSAGES.SEARCH_USER_FAILED))
      }
      return res.data || []
    },
    enabled: open && keyword.length >= 2,
    placeholderData: (previousData) => previousData,
  })

  const handleSelect = (user: SharedUser) => {
    onValueChange(user)
    setOpen(false)
    setSearchValue('')
  }

  return (
    <div className='flex items-center gap-2'>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger
          id={id}
          aria-describedby={ariaDescribedBy}
          aria-invalid={ariaInvalid}
          render={
            <Button
              type='button'
              variant='outline'
              role='combobox'
              aria-expanded={open}
              disabled={disabled}
              className='w-full justify-between font-normal'
            />
          }
        >
          <span className='truncate'>
            {value ? sharedUserLabel(value) : t('Search for a user')}
          </span>
          <ChevronsUpDown
            aria-hidden='true'
            className='size-4 shrink-0 opacity-50'
          />
        </PopoverTrigger>
        <PopoverContent
          className='w-[var(--anchor-width)] overflow-hidden rounded-xl p-0'
          onWheel={(event) => event.stopPropagation()}
          onTouchMove={(event) => event.stopPropagation()}
          onPointerDown={(event) => event.stopPropagation()}
        >
          <Command shouldFilter={false}>
            <CommandInput
              placeholder={t('Search by username or display name')}
              value={searchValue}
              onValueChange={setSearchValue}
            />
            <CommandList className='max-h-[360px]'>
              <CommandEmpty>
                {searching ? t('Loading...') : t('No user found.')}
              </CommandEmpty>
              <CommandGroup>
                {options.map((user) => (
                  <CommandItem
                    key={user.id}
                    value={String(user.id)}
                    onSelect={() => handleSelect(user)}
                    className='data-[selected=true]:bg-muted items-start gap-3 rounded-lg px-3 py-3 transition-colors'
                  >
                    <Check
                      aria-hidden='true'
                      className={cn(
                        'mt-0.5 size-4',
                        value?.id === user.id ? 'opacity-100' : 'opacity-0'
                      )}
                    />
                    <span className='min-w-0 flex-1'>
                      <span className='block truncate font-medium'>
                        {user.username}
                      </span>
                      {user.display_name && (
                        <span className='text-muted-foreground block truncate text-xs'>
                          {user.display_name}
                        </span>
                      )}
                    </span>
                  </CommandItem>
                ))}
              </CommandGroup>
            </CommandList>
          </Command>
        </PopoverContent>
      </Popover>
      {value && (
        <Button
          type='button'
          variant='ghost'
          size='icon'
          aria-label={t('Remove shared user')}
          onClick={() => onValueChange(null)}
        >
          <X className='size-4' />
        </Button>
      )}
    </div>
  )
}

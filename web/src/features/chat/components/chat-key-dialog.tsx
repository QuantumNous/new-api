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
import { KeyRound } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import type { ChatKeyOption } from '../hooks/use-active-chat-key'

export function ChatKeyDialog({
  name,
  choices,
  onSelect,
  onCancel,
}: {
  name: string
  choices: ChatKeyOption[]
  onSelect: (choice: ChatKeyOption) => void
  onCancel: () => void
}) {
  const { t } = useTranslation()
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onCancel()
      }}
    >
      <DialogContent className='sm:max-w-md'>
        <DialogHeader>
          <DialogTitle>{t('Choose an API key')}</DialogTitle>
          <DialogDescription className='break-words'>
            {t('Only the selected key will be shared with {{name}}.', { name })}
          </DialogDescription>
        </DialogHeader>
        <div className='flex max-h-[50dvh] flex-col gap-2 overflow-y-auto p-1'>
          {choices.map((choice) => (
            <Button
              key={choice.id}
              variant='outline'
              className='h-auto min-h-11 w-full shrink-0 justify-start gap-3 py-2'
              onClick={() => onSelect(choice)}
            >
              <KeyRound aria-hidden='true' />
              <span className='min-w-0 flex-1 truncate text-start'>
                {choice.name}
              </span>
              {choice.group && (
                <span className='text-muted-foreground max-w-1/3 truncate text-xs'>
                  {choice.group}
                </span>
              )}
              <span className='text-muted-foreground text-xs tabular-nums'>
                #{choice.id}
              </span>
            </Button>
          ))}
        </div>
        <DialogFooter>
          <Button variant='outline' onClick={onCancel}>
            {t('Cancel')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

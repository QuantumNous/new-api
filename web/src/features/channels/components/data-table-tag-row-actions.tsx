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
import { useQueryClient } from '@tanstack/react-query'
import type { Row } from '@tanstack/react-table'
import {
  Edit,
  ListChecks,
  MoreHorizontal,
  Pencil,
  PlugZap,
  Power,
  PowerOff,
  RefreshCw,
  SlidersHorizontal,
  Tag,
  Unlink,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTableRowActionMenu } from '@/components/data-table/core/row-action-menu'
import { Button } from '@/components/ui/button'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { handleServerError } from '@/lib/handle-server-error'
import { cn } from '@/lib/utils'

import { editTagChannels } from '../api'
import {
  channelsQueryKeys,
  handleDisableTagChannels,
  handleEnableTagChannels,
} from '../lib'
import type { Channel } from '../types'
import { useChannels } from './channels-provider'

interface DataTableTagRowActionsProps {
  row: Row<Channel>
  /** Leaves Edit Tag only in the menu, where space is short. */
  hideEdit?: boolean
  /** Shows a quick icon button for batch testing tag channels. */
  showTestAction?: boolean
  /** Shows a quick icon button for batch priority & weight settings. */
  showPriorityAction?: boolean
  className?: string
}

export function DataTableTagRowActions(props: DataTableTagRowActionsProps) {
  const { t } = useTranslation()
  const tag = props.row.original.tag
  const { setOpen, setCurrentTag } = useChannels()
  const queryClient = useQueryClient()
  const [disbandOpen, setDisbandOpen] = useState(false)
  const [isDisbanding, setIsDisbanding] = useState(false)

  if (!tag) return null

  const openTagDialog = (
    dialog:
      | 'edit-tag'
      | 'tag-members'
      | 'tag-rename'
      | 'tag-priority'
      | 'tag-test'
      | 'tag-upstream'
  ) => {
    setCurrentTag(tag)
    setOpen(dialog)
  }

  const handleEnableAll = () => {
    void handleEnableTagChannels(tag, queryClient)
  }

  const handleDisableAll = () => {
    void handleDisableTagChannels(tag, queryClient)
  }

  const runDisbandTag = async () => {
    setIsDisbanding(true)
    try {
      const response = await editTagChannels({ tag, new_tag: '' })
      if (response.success) {
        toast.success(t('Tag "{{tag}}" removed', { tag }))
        void queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.lists(),
        })
      } else {
        handleServerError(response, t('Failed to remove tag'))
      }
    } catch (error) {
      handleServerError(error, t('Failed to remove tag'))
    } finally {
      setIsDisbanding(false)
      setDisbandOpen(false)
    }
  }

  return (
    <div className={cn('-ml-1.5 flex items-center gap-1', props.className)}>
      {props.showTestAction && (
        <Tooltip>
          <TooltipTrigger
            delay={100}
            render={
              <Button
                variant='ghost'
                size='icon-sm'
                onClick={() => openTagDialog('tag-test')}
                aria-label={t('Batch test channels')}
              />
            }
          >
            <PlugZap />
          </TooltipTrigger>
          <TooltipContent>{t('Batch test channels')}</TooltipContent>
        </Tooltip>
      )}

      {props.showPriorityAction && (
        <Tooltip>
          <TooltipTrigger
            delay={100}
            render={
              <Button
                variant='ghost'
                size='icon-sm'
                onClick={() => openTagDialog('tag-priority')}
                aria-label={t('Batch set priority and weight')}
              />
            }
          >
            <SlidersHorizontal />
          </TooltipTrigger>
          <TooltipContent>{t('Batch set priority and weight')}</TooltipContent>
        </Tooltip>
      )}

      {!props.hideEdit && (
        <Tooltip>
          <TooltipTrigger
            delay={100}
            render={
              <Button
                variant='ghost'
                size='icon-sm'
                onClick={() => openTagDialog('edit-tag')}
                aria-label={t('Edit Tag')}
              />
            }
          >
            <Edit />
          </TooltipTrigger>
          <TooltipContent>{t('Edit Tag')}</TooltipContent>
        </Tooltip>
      )}

      <DataTableRowActionMenu
        ariaLabel={t('Open menu')}
        contentClassName='w-56'
        trigger={
          <Button
            variant='ghost'
            size='icon-sm'
            className='data-popup-open:bg-muted'
          >
            <MoreHorizontal aria-hidden='true' />
          </Button>
        }
      >
        <DropdownMenuItem onClick={() => openTagDialog('edit-tag')}>
          {t('Edit Tag')}
          <DropdownMenuShortcut>
            <Pencil size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => openTagDialog('tag-rename')}>
          {t('Rename tag')}
          <DropdownMenuShortcut>
            <Tag size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => openTagDialog('tag-members')}>
          {t('Manage tag members')}
          <DropdownMenuShortcut>
            <ListChecks size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuSeparator />

        <DropdownMenuItem onClick={() => openTagDialog('tag-test')}>
          {t('Batch test channels')}
          <DropdownMenuShortcut>
            <PlugZap size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => openTagDialog('tag-upstream')}>
          {t('Detect upstream model updates')}
          <DropdownMenuShortcut>
            <RefreshCw size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => openTagDialog('tag-priority')}>
          {t('Batch set priority and weight')}
          <DropdownMenuShortcut>
            <SlidersHorizontal size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuSeparator />

        <DropdownMenuItem onClick={handleEnableAll}>
          {t('Enable All')}
          <DropdownMenuShortcut className='text-success!'>
            <Power size={16} className='text-success!' />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={handleDisableAll}>
          {t('Disable All')}
          <DropdownMenuShortcut className='text-destructive!'>
            <PowerOff size={16} className='text-destructive!' />
          </DropdownMenuShortcut>
        </DropdownMenuItem>

        <DropdownMenuSeparator />

        <DropdownMenuItem
          variant='destructive'
          onClick={() => setDisbandOpen(true)}
        >
          {t('Remove tag')}
          <DropdownMenuShortcut className='text-destructive!'>
            <Unlink size={16} className='text-destructive!' />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
      </DataTableRowActionMenu>

      <ConfirmDialog
        open={disbandOpen}
        onOpenChange={(open) => !open && !isDisbanding && setDisbandOpen(false)}
        title={t('Remove tag')}
        desc={t(
          'Are you sure you want to remove tag "{{tag}}"? Channels under this tag will become untagged, while their settings and status will stay unchanged.',
          { tag }
        )}
        confirmText={t('Remove')}
        destructive
        isLoading={isDisbanding}
        handleConfirm={() => void runDisbandTag()}
      />
    </div>
  )
}

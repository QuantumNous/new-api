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
import { AlertTriangle, RotateCcw } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { handleServerError } from '@/lib/handle-server-error'

import { editTagChannels } from '../../api'
import { useAllTagCounts } from '../../hooks/use-tag-channels'
import { channelsQueryKeys } from '../../lib'

const TOOLTIP_DELAY_MS = 100

type TagRenameDialogProps = {
  tag: string
  onOpenChange: (open: boolean) => void
}

/**
 * Renames a channel tag (or merges it into an existing tag when the target name
 * already exists) without altering channel settings or runtime status.
 */
export function TagRenameDialog(props: TagRenameDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const tagCountsQuery = useAllTagCounts(true)
  const [value, setValue] = useState(props.tag)
  const [touched, setTouched] = useState(false)
  const [saving, setSaving] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)

  const tagCounts = tagCountsQuery.data ?? {}
  const currentCount = tagCounts[props.tag]
  const trimmed = value.trim()
  const isDirty = value !== props.tag
  const hasEdgeSpaces = value !== trimmed && trimmed !== ''
  const isEmpty = trimmed === ''
  const isUnchanged = trimmed === props.tag
  const conflictCount =
    !isEmpty && !isUnchanged && trimmed in tagCounts
      ? tagCounts[trimmed]
      : undefined
  const isConflict = conflictCount !== undefined
  const canSubmit = !isEmpty && !isUnchanged && !saving

  const handleReset = () => {
    setValue(props.tag)
    setTouched(false)
    requestAnimationFrame(() => inputRef.current?.focus())
  }

  const handleSubmit = async () => {
    if (!canSubmit) return
    setSaving(true)
    try {
      const response = await editTagChannels({
        tag: props.tag,
        new_tag: trimmed,
      })
      if (!response.success) {
        handleServerError(response, t('Rename failed'))
        return
      }
      if (isConflict) {
        toast.success(
          t('Merged tag "{{from}}" into "{{to}}"', {
            from: props.tag,
            to: trimmed,
          })
        )
      } else {
        toast.success(
          t('Renamed tag "{{from}}" to "{{to}}"', {
            from: props.tag,
            to: trimmed,
          })
        )
      }
      props.onOpenChange(false)
    } catch (error) {
      handleServerError(error, t('Rename failed'))
    } finally {
      setSaving(false)
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    }
  }

  let helperNode: ReactNode = (
    <p className='text-muted-foreground text-xs'>
      {t(
        'If the name matches an existing tag, channels under both tags will be merged automatically.'
      )}
    </p>
  )

  if (isEmpty && touched) {
    helperNode = (
      <p className='text-destructive text-xs'>{t('Please enter a tag name')}</p>
    )
  } else if (isConflict) {
    const mergeMessage =
      currentCount !== undefined
        ? t(
            'This tag already exists and will be merged on save: current {{current}} channels will merge into "{{target}}" ({{existing}} existing, {{total}} total).',
            {
              current: currentCount,
              target: trimmed,
              existing: conflictCount,
              total: currentCount + conflictCount,
            }
          )
        : t(
            'This tag already exists and will be merged into "{{target}}" ({{existing}} existing channels) on save.',
            {
              target: trimmed,
              existing: conflictCount,
            }
          )
    helperNode = (
      <p className='text-warning flex items-start gap-1.5 text-xs leading-relaxed break-all'>
        <AlertTriangle className='mt-0.5 size-3.5 shrink-0' />
        <span>{mergeMessage}</span>
      </p>
    )
  } else if (hasEdgeSpaces) {
    helperNode = (
      <p className='text-muted-foreground text-xs break-all'>
        {t(
          'Leading and trailing spaces will be trimmed; saving as "{{tag}}".',
          {
            tag: trimmed,
          }
        )}
      </p>
    )
  } else if (!isUnchanged && !isEmpty && currentCount !== undefined) {
    helperNode = (
      <p className='text-muted-foreground text-xs break-all'>
        {t('Will update the tag for all {{count}} channels to "{{tag}}".', {
          count: currentCount,
          tag: trimmed,
        })}
      </p>
    )
  }

  let submitButtonContent: ReactNode = t('Rename')
  if (saving) {
    submitButtonContent = (
      <>
        <Spinner />
        {t('Saving...')}
      </>
    )
  } else if (isConflict) {
    submitButtonContent = t('Merge tag')
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && !saving && props.onOpenChange(false)}
      title={t('Rename tag')}
      description={t(
        'Change the tag name without affecting existing channel settings or status.'
      )}
      contentClassName='sm:max-w-md'
      footer={
        <>
          <Button
            variant='outline'
            disabled={saving}
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button disabled={!canSubmit} onClick={() => void handleSubmit()}>
            {submitButtonContent}
          </Button>
        </>
      }
    >
      <div className='space-y-2'>
        <div className='flex min-h-5 items-center gap-1'>
          <Label htmlFor='tag-rename-input'>{t('Tag Name')}</Label>
          {isDirty && (
            <Tooltip>
              <TooltipTrigger
                delay={TOOLTIP_DELAY_MS}
                render={
                  <Button
                    type='button'
                    variant='ghost'
                    size='icon-xs'
                    disabled={saving}
                    onClick={handleReset}
                    aria-label={t('Restore original name')}
                    className='text-muted-foreground hover:text-foreground size-5'
                  />
                }
              >
                <RotateCcw className='size-3' />
              </TooltipTrigger>
              <TooltipContent side='top'>
                {t('Restore original name')}
              </TooltipContent>
            </Tooltip>
          )}
        </div>
        <Input
          id='tag-rename-input'
          ref={inputRef}
          value={value}
          disabled={saving}
          aria-invalid={isEmpty && touched}
          onChange={(e) => {
            setValue(e.target.value)
            setTouched(true)
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && canSubmit) {
              e.preventDefault()
              void handleSubmit()
            }
          }}
          placeholder={t('Please enter a tag name')}
          autoComplete='off'
        />
        <div className='min-h-4'>{helperNode}</div>
      </div>
    </Dialog>
  )
}

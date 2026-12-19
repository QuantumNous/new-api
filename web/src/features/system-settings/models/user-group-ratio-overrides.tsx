import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Plus, Trash2, UserPlus, Users, X } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { api } from '@/lib/api'

import { searchUsers } from '../../users/api'
import type { User } from '../../users/types'

export type UserGroupRatioOverride = {
  user_id: number
  billing_group: string
  ratio: number
  email?: string
  username?: string
  display_name?: string
  status?: number
  updated_at?: number
}

async function getOverrides(group: string) {
  const res = await api.get(
    `/api/group/${encodeURIComponent(group)}/rate-multipliers`
  )
  return (res.data?.data ?? []) as UserGroupRatioOverride[]
}

async function saveOverrides(group: string, entries: UserGroupRatioOverride[]) {
  const res = await api.put(
    `/api/group/${encodeURIComponent(group)}/rate-multipliers`,
    {
      entries: entries.map((entry) => ({
        user_id: entry.user_id,
        ratio: entry.ratio,
      })),
    }
  )
  if (!res.data?.success) throw new Error(res.data?.message || 'Request failed')
  return res.data
}

type UserGroupRatioOverridesProps = {
  group: string
  baseRatio?: number
  compact?: boolean
  disabled?: boolean
}

export function UserGroupRatioOverrides({
  group,
  baseRatio,
  compact = false,
  disabled = false,
}: UserGroupRatioOverridesProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [entries, setEntries] = useState<UserGroupRatioOverride[]>([])
  const [keyword, setKeyword] = useState('')
  const [selectedUsers, setSelectedUsers] = useState<User[]>([])
  const [ratio, setRatio] = useState('')

  const overridesQuery = useQuery({
    queryKey: ['user-group-ratio-overrides', group],
    queryFn: () => getOverrides(group),
    enabled: open,
  })

  useEffect(() => {
    if (overridesQuery.data) setEntries(overridesQuery.data)
  }, [overridesQuery.data])

  const usersQuery = useQuery({
    queryKey: ['ratio-override-user-search', keyword],
    queryFn: () => searchUsers({ keyword, p: 1, page_size: 10 }),
    enabled: open && keyword.trim().length > 0,
  })

  const availableUsers = useMemo(() => {
    const existing = new Set(entries.map((entry) => entry.user_id))
    return (usersQuery.data?.data?.items ?? []).filter(
      (user) => !existing.has(user.id)
    )
  }, [entries, usersQuery.data?.data?.items])

  const selectedUserIds = useMemo(
    () => new Set(selectedUsers.map((user) => user.id)),
    [selectedUsers]
  )

  const saveMutation = useMutation({
    mutationFn: () => saveOverrides(group, entries),
    onSuccess: () => {
      toast.success(t('User-specific ratios saved successfully'))
      queryClient.invalidateQueries({
        queryKey: ['user-group-ratio-overrides', group],
      })
      setOpen(false)
    },
    onError: (error: Error) => toast.error(error.message),
  })

  const addEntry = () => {
    if (selectedUsers.length === 0) return
    const parsed = Number(ratio)
    if (!Number.isFinite(parsed) || parsed < 0) {
      toast.error(t('Please enter a valid ratio'))
      return
    }
    setEntries((current) => [
      ...current,
      ...selectedUsers.map((user) => ({
        user_id: user.id,
        billing_group: group,
        ratio: parsed,
        email: user.email,
        username: user.username,
        display_name: user.display_name,
        status: user.status,
      })),
    ])
    setSelectedUsers([])
    setKeyword('')
    setRatio('')
  }

  return (
    <>
      <Button
        variant={compact ? 'ghost' : 'outline'}
        size={compact ? 'icon' : 'sm'}
        onClick={() => setOpen(true)}
        disabled={disabled}
        aria-label={t('User-specific ratios')}
        title={t('User-specific ratios')}
      >
        {compact ? (
          <UserPlus className='h-4 w-4' />
        ) : (
          <Users className='mr-2 h-4 w-4' />
        )}
        {!compact && t('User-specific ratios')}
      </Button>

      <Dialog
        open={open}
        onOpenChange={setOpen}
        title={t('User-specific ratios: {{group}}', { group })}
        description={t(
          'A user-specific ratio replaces the normal ratio for this billing group.'
        )}
        contentClassName='sm:max-w-3xl'
        bodyClassName='space-y-4 overflow-y-auto'
        footer={
          <>
            <Button variant='outline' onClick={() => setOpen(false)}>
              {t('Cancel')}
            </Button>
            <Button
              onClick={() => saveMutation.mutate()}
              disabled={saveMutation.isPending}
            >
              {saveMutation.isPending ? t('Saving...') : t('Save')}
            </Button>
          </>
        }
      >
        <div className='space-y-2'>
          <Label>{t('Search user by ID, email, or username')}</Label>
          <Input
            value={keyword}
            onChange={(event) => setKeyword(event.target.value)}
            placeholder={t('Enter user ID or email')}
          />
          {availableUsers.length > 0 && (
            <div className='max-h-36 overflow-y-auto rounded-md border'>
              {availableUsers.map((user) => (
                <button
                  key={user.id}
                  type='button'
                  aria-pressed={selectedUserIds.has(user.id)}
                  className={`hover:bg-muted flex w-full items-center justify-between px-3 py-2 text-left text-sm ${selectedUserIds.has(user.id) ? 'bg-muted' : ''}`}
                  onClick={() =>
                    setSelectedUsers((current) => {
                      const isSelected = current.some(
                        (item) => item.id === user.id
                      )
                      return isSelected
                        ? current.filter((item) => item.id !== user.id)
                        : [...current, user]
                    })
                  }
                >
                  <span className='flex min-w-0 items-center gap-2'>
                    {selectedUserIds.has(user.id) && (
                      <Check className='text-primary h-4 w-4 shrink-0' />
                    )}
                    <span className='truncate'>
                      {user.email || user.username || user.display_name}
                    </span>
                  </span>
                  <span className='text-muted-foreground shrink-0'>
                    #{user.id}
                  </span>
                </button>
              ))}
            </div>
          )}
        </div>

        {selectedUsers.length > 0 && (
          <div className='flex flex-col gap-3 rounded-md border p-3 sm:flex-row sm:items-end'>
            <div className='min-w-0 flex-1'>
              <Label>
                {t('Selected user')} ({selectedUsers.length})
              </Label>
              <div className='mt-2 max-h-24 space-y-1 overflow-y-auto text-sm'>
                {selectedUsers.map((user) => (
                  <div
                    key={user.id}
                    className='bg-muted/50 flex items-center gap-2 rounded px-2 py-1'
                  >
                    <span className='min-w-0 flex-1 truncate'>
                      {user.email || user.username || user.display_name} #
                      {user.id}
                    </span>
                    <Button
                      type='button'
                      variant='ghost'
                      size='icon'
                      className='h-6 w-6 shrink-0'
                      onClick={() =>
                        setSelectedUsers((current) =>
                          current.filter((item) => item.id !== user.id)
                        )
                      }
                      aria-label={t('Delete')}
                    >
                      <X className='h-3.5 w-3.5' />
                    </Button>
                  </div>
                ))}
              </div>
            </div>
            <div className='w-full shrink-0 sm:w-28'>
              <Label>{t('Override ratio')}</Label>
              <Input
                type='number'
                min={0}
                step='0.01'
                value={ratio}
                onChange={(event) => setRatio(event.target.value)}
                placeholder={baseRatio == null ? '0.9' : String(baseRatio)}
              />
            </div>
            <Button
              type='button'
              size='sm'
              className='shrink-0'
              onClick={addEntry}
            >
              <Plus className='mr-1 h-4 w-4' />
              {t('Add')}
            </Button>
          </div>
        )}

        <div className='space-y-2'>
          {entries.length === 0 ? (
            <p className='text-muted-foreground py-6 text-center text-sm'>
              {t('No user-specific ratios configured')}
            </p>
          ) : (
            entries.map((entry) => (
              <div
                key={entry.user_id}
                className='flex items-center gap-3 rounded-md border px-3 py-2 text-sm'
              >
                <div className='min-w-0 flex-1'>
                  <div className='truncate'>
                    {entry.email ||
                      entry.username ||
                      entry.display_name ||
                      t('User #{{id}}', { id: entry.user_id })}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    ID: {entry.user_id}
                  </div>
                </div>
                <span className='text-muted-foreground line-through'>
                  {baseRatio == null ? '-' : `${baseRatio}x`}
                </span>
                <Input
                  className='w-24'
                  type='number'
                  min={0}
                  step='0.01'
                  value={entry.ratio}
                  onChange={(event) => {
                    const next = Number(event.target.value)
                    if (!Number.isFinite(next) || next < 0) return
                    setEntries((current) =>
                      current.map((item) =>
                        item.user_id === entry.user_id
                          ? { ...item, ratio: next }
                          : item
                      )
                    )
                  }}
                />
                <span className='text-primary font-medium'>x</span>
                <Button
                  variant='ghost'
                  size='icon'
                  onClick={() =>
                    setEntries((current) =>
                      current.filter((item) => item.user_id !== entry.user_id)
                    )
                  }
                  aria-label={t('Delete')}
                >
                  <Trash2 className='h-4 w-4' />
                </Button>
              </div>
            ))
          )}
        </div>
      </Dialog>
    </>
  )
}

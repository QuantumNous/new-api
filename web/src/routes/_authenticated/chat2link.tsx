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
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { Loader2 } from 'lucide-react'
import { useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ChatKeyDialog } from '@/features/chat/components/chat-key-dialog'
import { useActiveChatKey } from '@/features/chat/hooks/use-active-chat-key'
import { useChatPresets } from '@/features/chat/hooks/use-chat-presets'
import {
  chatLinkRequiresApiKey,
  resolveChatUrl,
} from '@/features/chat/lib/chat-links'
import { handleServerError } from '@/lib/handle-server-error'

export const Route = createFileRoute('/_authenticated/chat2link')({
  component: Chat2LinkPage,
})

function Chat2LinkPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { chatPresets, serverAddress } = useChatPresets()

  const firstWebPreset = useMemo(
    () => chatPresets.find((p) => p.type === 'web'),
    [chatPresets]
  )

  const {
    data: activeKey,
    error: keyError,
    picker,
    isPending,
  } = useActiveChatKey(firstWebPreset, serverAddress)

  useEffect(() => {
    if (!firstWebPreset) {
      if (chatPresets.length > 0) {
        toast.error(t('No available Web chat links'))
      }
      return
    }

    if (isPending) return

    if (
      keyError ||
      (chatLinkRequiresApiKey(firstWebPreset.url) && !activeKey)
    ) {
      const message =
        keyError instanceof Error
          ? keyError.message
          : t('No enabled tokens available')
      handleServerError(keyError, message)
      navigate({ to: '/keys' })
      return
    }

    const url = resolveChatUrl({
      template: firstWebPreset.url,
      apiKey: activeKey,
      serverAddress,
    })

    if (!url) {
      toast.error(t('Invalid chat link. Please contact the administrator.'))
      void navigate({ to: '/keys' })
      return
    }
    window.location.href = url
  }, [
    firstWebPreset,
    activeKey,
    keyError,
    isPending,
    serverAddress,
    chatPresets.length,
    navigate,
    t,
  ])

  if (picker && firstWebPreset) {
    return (
      <ChatKeyDialog
        name={firstWebPreset.name}
        choices={picker.choices}
        onSelect={picker.select}
        onCancel={() => void navigate({ to: '/dashboard' })}
      />
    )
  }

  return (
    <div className='flex h-full flex-col items-center justify-center gap-3'>
      <Loader2 className='text-muted-foreground h-8 w-8 animate-spin' />
      <p className='text-muted-foreground text-sm'>
        {t('Redirecting to chat page...')}
      </p>
    </div>
  )
}

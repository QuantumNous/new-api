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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { ChatKeyDialog } from '../components/chat-key-dialog'
import {
  chatLinkRequiresApiKey,
  desktopImportClient,
  parseImportServer,
  resolveChatUrl,
  type ChatPreset,
} from '../lib/chat-links'
import { useActiveChatKey } from './use-active-chat-key'

type Launch = {
  preset: ChatPreset
  serverAddress: string
  userId: number
  rowKeyId?: number
  confirmed: boolean
}

export function useChatLaunch(
  presets: ChatPreset[],
  serverAddress: string,
  options: { rowKeyId?: number; onOpened?: () => void } = {}
) {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const [pending, setPending] = useState<Launch>()
  // Discard the click itself, not just the result of its first lookup.
  const current =
    pending &&
    pending.userId === userId &&
    pending.serverAddress === serverAddress &&
    pending.rowKeyId === options.rowKeyId &&
    presets.some(
      (p) =>
        p.id === pending.preset.id &&
        p.url === pending.preset.url &&
        p.name === pending.preset.name
    )
  if (pending && !current) setPending(undefined)
  const launch = current ? pending : undefined
  const approved = launch?.confirmed ? launch : undefined

  function cancel() {
    setPending(undefined)
  }

  function openClient(preset: ChatPreset, address: string, key?: string) {
    const url = resolveChatUrl({
      template: preset.url,
      serverAddress: address,
      apiKey: key,
    })
    if (!url) {
      toast.error(t('Invalid chat link. Please contact the administrator.'))
      return
    }
    window.open(url, '_blank', 'noopener')
    options.onOpened?.()
  }

  function start(preset: ChatPreset) {
    if (preset.type !== 'custom-protocol') return
    if (!chatLinkRequiresApiKey(preset.url)) {
      return openClient(preset, serverAddress)
    }
    if (!userId || pending) {
      toast.info(t('Preparing your chat link, please try again in a moment.'))
      return
    }
    const client = desktopImportClient(preset.url)
    if (client && !parseImportServer(serverAddress)) {
      toast.error(t('Invalid chat link. Please contact the administrator.'))
      return
    }
    setPending({
      preset,
      serverAddress,
      userId,
      rowKeyId: options.rowKeyId,
      confirmed: !client,
    })
  }

  const { picker } = useActiveChatKey(
    approved?.preset,
    serverAddress,
    ({ data, error }) => {
      if (!approved) return
      cancel()
      if (error) handleServerError(error, error.message)
      else openClient(approved.preset, approved.serverAddress, data)
    },
    approved?.rowKeyId
  )

  let dialog
  if (launch && !launch.confirmed) {
    const client = desktopImportClient(launch.preset.url)
    const gateway = parseImportServer(launch.serverAddress)?.root
    dialog = (
      <ConfirmDialog
        open
        onOpenChange={(open) => {
          if (!open) cancel()
        }}
        title={t('Share an API key with {{client}}?', { client })}
        desc={
          <>
            <bdi className='block font-mono break-all'>{gateway}</bdi>
            {t(
              'The app registered for {{client}} links will receive a reusable API key. Your browser cannot verify the app. Continue only if you trust the app and gateway.',
              { client }
            )}
          </>
        }
        confirmText={t('Share API key')}
        handleConfirm={() =>
          setPending((previous) =>
            previous === launch ? { ...launch, confirmed: true } : previous
          )
        }
      />
    )
  } else if (approved && picker) {
    dialog = (
      <ChatKeyDialog
        name={desktopImportClient(approved.preset.url) ?? approved.preset.name}
        choices={picker.choices}
        onSelect={picker.select}
        onCancel={cancel}
      />
    )
  }
  return { start, dialog, loadingPresetId: launch?.preset.id }
}

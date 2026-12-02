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

import { removeVendorKey } from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import type { VendorKey } from '../types'

type RemoveKeyDialogProps = {
  vendorKey: VendorKey | null
  onOpenChange: (open: boolean) => void
  onRemoved: () => void
}

/** Takes a key off the pool for good; the backend cannot bring it back. */
export function RemoveKeyDialog(props: RemoveKeyDialogProps) {
  const { t } = useTranslation()
  const [removing, setRemoving] = useState(false)
  const key = props.vendorKey

  const confirm = async () => {
    if (!key) return
    setRemoving(true)
    try {
      await removeVendorKey(key.id)
      toast.success(t(SUCCESS_MESSAGES.KEY_REMOVED))
      props.onRemoved()
      props.onOpenChange(false)
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.REMOVE_KEY))
    } finally {
      setRemoving(false)
    }
  }

  return (
    <ConfirmDialog
      open={key !== null}
      onOpenChange={props.onOpenChange}
      destructive
      isLoading={removing}
      title={t('Remove key {{name}}?', { name: key?.name || key?.id || '' })}
      desc={t(
        'The key leaves the pool for good and cannot be restored. To use it again, upload it as a new key.'
      )}
      confirmText={t('Remove')}
      handleConfirm={() => void confirm()}
    />
  )
}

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
import { toast } from 'sonner'

import {
  PromptInputAttachment,
  usePromptInputAttachments,
  type PromptInputFile,
} from '@/components/ai-elements/prompt-input'
import { ImageEditorDialog } from '@/components/image-editor/image-editor-dialog'
import { isEditableImageType } from '@/lib/image'

import { MAX_PLAYGROUND_IMAGE_BYTES } from '../../lib'

type PlaygroundAttachmentProps = {
  data: PromptInputFile
}

/**
 * Attachment chip that opens the image editor on click. The edited image
 * replaces the attachment in place, so the decoded bitmap never leaves the
 * dialog and no extra base64 copy is created here.
 */
export function PlaygroundAttachment({ data }: PlaygroundAttachmentProps) {
  const attachments = usePromptInputAttachments()
  const [editing, setEditing] = useState(false)
  const editable = Boolean(data.file) && isEditableImageType(data.mediaType)

  return (
    <>
      <PromptInputAttachment
        data={data}
        onEdit={editable ? () => setEditing(true) : undefined}
      />
      {editable ? (
        <ImageEditorDialog
          file={editing ? (data.file ?? null) : null}
          maxOutputBytes={MAX_PLAYGROUND_IMAGE_BYTES}
          onApply={(next) => attachments.replace(data.id, next)}
          onError={(message) => toast.error(message)}
          onOpenChange={setEditing}
          open={editing}
        />
      ) : null}
    </>
  )
}

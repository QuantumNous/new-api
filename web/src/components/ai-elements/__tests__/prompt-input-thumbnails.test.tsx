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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'

import {
  PromptInput,
  PromptInputAttachment,
  PromptInputAttachments,
  PromptInputProvider,
  PromptInputTextarea,
  usePromptInputAttachments,
} from '../prompt-input'

type PendingThumbnail = {
  file: File
  resolve: (url: string | null) => void
}

const pending = vi.hoisted(() => [] as PendingThumbnail[])

vi.mock('@/lib/image', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/image')>()
  return {
    ...actual,
    createThumbnailDataUrl: vi.fn(
      (file: File) =>
        new Promise<string | null>((resolve) => {
          pending.push({ file, resolve })
        })
    ),
  }
})

afterEach(() => {
  pending.length = 0
  vi.unstubAllGlobals()
})

function imageFile(name: string) {
  return new File(['image'], name, { type: 'image/png' })
}

/** Distinct blob URLs per attachment so id + url identity can be exercised. */
function stubObjectUrl() {
  let count = 0
  vi.stubGlobal(
    'URL',
    class extends URL {
      static createObjectURL() {
        count += 1
        return `blob:${count}`
      }
      static revokeObjectURL() {}
    }
  )
}

function ReplaceButton({ name }: { name: string }) {
  const attachments = usePromptInputAttachments()
  return (
    <button
      onClick={() => {
        const current = attachments.files[0]
        if (current) attachments.replace(current.id, imageFile(name))
      }}
      type='button'
    >
      replace
    </button>
  )
}

function upload(file: File) {
  fireEvent.change(screen.getByLabelText('Upload files'), {
    target: { files: [file] },
  })
}

/**
 * The old thumbnail resolves after the replacement's thumbnail. Because the
 * replacement keeps the attachment id, only the blob URL check stops the
 * stale thumbnail from overwriting the new preview.
 */
async function expectStaleThumbnailIgnored() {
  upload(imageFile('old.png'))
  await waitFor(() => expect(pending).toHaveLength(1))
  const oldThumbnail = pending[0]

  fireEvent.click(screen.getByRole('button', { name: 'replace' }))
  await waitFor(() => expect(pending).toHaveLength(2))
  const newThumbnail = pending[1]
  expect(newThumbnail.file.name).toBe('new.png')

  newThumbnail.resolve('data:image/webp;base64,NEW')
  await waitFor(() =>
    expect(screen.getByAltText('new.png')).toHaveAttribute(
      'src',
      'data:image/webp;base64,NEW'
    )
  )

  oldThumbnail.resolve('data:image/webp;base64,OLD')
  await new Promise((resolve) => setTimeout(resolve, 0))
  expect(screen.getByAltText('new.png')).toHaveAttribute(
    'src',
    'data:image/webp;base64,NEW'
  )
}

describe('PromptInput thumbnails', () => {
  test('ignores a stale thumbnail for provider-managed attachments', async () => {
    stubObjectUrl()
    render(
      <PromptInputProvider>
        <PromptInput onSubmit={() => undefined}>
          <PromptInputAttachments>
            {(file) => <PromptInputAttachment data={file} />}
          </PromptInputAttachments>
          <PromptInputTextarea />
          <ReplaceButton name='new.png' />
        </PromptInput>
      </PromptInputProvider>
    )

    await expectStaleThumbnailIgnored()
  })

  test('ignores a stale thumbnail for locally managed attachments', async () => {
    stubObjectUrl()
    render(
      <PromptInput onSubmit={() => undefined}>
        <PromptInputAttachments>
          {(file) => <PromptInputAttachment data={file} />}
        </PromptInputAttachments>
        <PromptInputTextarea />
        <ReplaceButton name='new.png' />
      </PromptInput>
    )

    await expectStaleThumbnailIgnored()
  })
})

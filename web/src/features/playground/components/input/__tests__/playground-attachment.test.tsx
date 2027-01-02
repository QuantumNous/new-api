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
  PromptInputAttachments,
  PromptInputProvider,
  PromptInputTextarea,
  usePromptInputAttachments,
} from '@/components/ai-elements/prompt-input'

import { PlaygroundAttachment } from '../playground-attachment'

afterEach(() => {
  vi.unstubAllGlobals()
})

/** PNG header only: `readImageDimensions` reports the size without decoding. */
function pngFile(width: number, height: number, name = 'shot.png') {
  const bytes = new Uint8Array(24)
  bytes.set([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a], 0)
  bytes.set([0x00, 0x00, 0x00, 0x0d], 8)
  bytes.set([0x49, 0x48, 0x44, 0x52], 12)
  const view = new DataView(bytes.buffer)
  view.setUint32(16, width)
  view.setUint32(20, height)
  return new File([bytes], name, { type: 'image/png' })
}

function stubEnvironment() {
  let urlCount = 0
  vi.stubGlobal(
    'URL',
    class extends URL {
      static createObjectURL() {
        urlCount += 1
        return `blob:${urlCount}`
      }
      static revokeObjectURL() {}
    }
  )
  vi.stubGlobal(
    'createImageBitmap',
    vi.fn((_blob: Blob, options?: ImageBitmapOptions) => {
      let width = 400
      let height = 200
      if (options?.resizeWidth) {
        height = Math.round((height * options.resizeWidth) / width)
        width = options.resizeWidth
      } else if (options?.resizeHeight) {
        width = Math.round((width * options.resizeHeight) / height)
        height = options.resizeHeight
      }
      return Promise.resolve({
        width,
        height,
        close: vi.fn(),
      } as unknown as ImageBitmap)
    })
  )

  const proto = HTMLCanvasElement.prototype
  const originalGetContext = Object.getOwnPropertyDescriptor(
    proto,
    'getContext'
  )
  const originalToBlob = Object.getOwnPropertyDescriptor(proto, 'toBlob')
  const context = {
    save: vi.fn(),
    restore: vi.fn(),
    scale: vi.fn(),
    translate: vi.fn(),
    rotate: vi.fn(),
    drawImage: vi.fn(),
  }
  Object.defineProperty(proto, 'getContext', {
    configurable: true,
    writable: true,
    value: () => context,
  })
  Object.defineProperty(proto, 'toBlob', {
    configurable: true,
    writable: true,
    value: (callback: BlobCallback, type?: string) => {
      callback(new Blob([new Uint8Array(8)], { type: type ?? 'image/png' }))
    },
  })
  return () => {
    if (originalGetContext) {
      Object.defineProperty(proto, 'getContext', originalGetContext)
    } else {
      delete (proto as { getContext?: unknown }).getContext
    }
    if (originalToBlob) {
      Object.defineProperty(proto, 'toBlob', originalToBlob)
    } else {
      delete (proto as { toBlob?: unknown }).toBlob
    }
  }
}

function AttachmentProbe() {
  const attachments = usePromptInputAttachments()
  return (
    <ul data-testid='attachments'>
      {attachments.files.map((file) => (
        <li key={file.id}>{`${file.id}|${file.filename}|${file.url}`}</li>
      ))}
    </ul>
  )
}

function renderComposer() {
  return render(
    <PromptInputProvider>
      <PromptInput onSubmit={() => undefined}>
        <PromptInputAttachments>
          {(file) => <PlaygroundAttachment data={file} />}
        </PromptInputAttachments>
        <PromptInputTextarea />
      </PromptInput>
      <AttachmentProbe />
    </PromptInputProvider>
  )
}

describe('PlaygroundAttachment', () => {
  test('opens the editor on click, keeps the attachment on cancel and replaces it on apply', async () => {
    const restoreCanvas = stubEnvironment()
    try {
      renderComposer()

      fireEvent.change(screen.getByLabelText('Upload files'), {
        target: { files: [pngFile(400, 200)] },
      })
      await waitFor(() =>
        expect(screen.getByTestId('attachments').children).toHaveLength(1)
      )
      const before = screen.getByTestId('attachments').textContent ?? ''
      const [id, filename, url] = before.split('|')
      expect(filename).toBe('shot.png')
      expect(url).toBe('blob:1')

      const chip = screen.getByRole('button', { name: /shot\.png/ })
      fireEvent.click(chip)

      const apply = await screen.findByRole('button', { name: 'Apply' })
      await waitFor(() => expect(apply).toBeEnabled())

      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      await waitFor(() =>
        expect(
          screen.queryByRole('button', { name: 'Apply' })
        ).not.toBeInTheDocument()
      )
      expect(screen.getByTestId('attachments').textContent).toBe(before)

      fireEvent.click(screen.getByRole('button', { name: /shot\.png/ }))
      const applyAgain = await screen.findByRole('button', { name: 'Apply' })
      await waitFor(() => expect(applyAgain).toBeEnabled())
      fireEvent.click(applyAgain)

      await waitFor(() =>
        expect(screen.getByTestId('attachments').textContent).toBe(
          `${id}|shot.png|blob:2`
        )
      )
      expect(screen.getByTestId('attachments').children).toHaveLength(1)
    } finally {
      restoreCanvas()
    }
  })
})

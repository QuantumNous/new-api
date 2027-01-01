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
import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'

import type { Message, MessageImage } from '../../../types'
import { PlaygroundMessageContent } from '../playground-message-content'

const createdAt = 1_700_000_000_000

function imageMessage(images: MessageImage[]): Message {
  return {
    key: 'msg-1',
    from: 'user',
    versions: [{ id: 'v1', content: '' }],
    images,
    createdAt,
  }
}

function renderContent(
  message: Message,
  alignment: 'left' | 'right' = 'right'
) {
  return render(
    <PlaygroundMessageContent
      actions={<button type='button'>message-action</button>}
      alignment={alignment}
      message={message}
      versionContent=''
    />
  )
}

describe('PlaygroundMessageContent images', () => {
  test('renders the inline preview for an image-only message and keeps its actions', () => {
    renderContent(
      imageMessage([
        {
          id: 'img-1',
          dataUrl: 'data:image/png;base64,AAA',
          previewUrl: 'data:image/webp;base64,BBB',
        },
      ])
    )

    const image = screen.getByRole('img')
    expect(image).toHaveAttribute('src', 'data:image/webp;base64,BBB')
    expect(image).toHaveAttribute('alt', 'Image')
    expect(
      screen.getByRole('button', { name: 'message-action' })
    ).toBeInTheDocument()
    expect(document.querySelector('time')).not.toBeNull()
  })

  test('falls back to the data URL and uses the image name as alt text', () => {
    renderContent(
      imageMessage([
        {
          id: 'img-2',
          name: 'diagram.png',
          dataUrl: 'data:image/png;base64,CCC',
        },
      ])
    )

    const image = screen.getByRole('img')
    expect(image).toHaveAttribute('src', 'data:image/png;base64,CCC')
    expect(image).toHaveAttribute('alt', 'diagram.png')
  })

  test('aligns image-only messages with the message alignment', () => {
    renderContent(
      imageMessage([
        {
          id: 'img-3',
          dataUrl: 'data:image/png;base64,DDD',
        },
      ]),
      'left'
    )

    const root = document
      .querySelector('img')
      ?.closest('.flex.w-full') as HTMLElement | null
    expect(root).not.toBeNull()
    expect(root?.className).toContain('items-start')
  })
})

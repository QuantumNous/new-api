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
  PromptInputProvider,
  usePromptInputAttachments,
} from '@/components/ai-elements/prompt-input'

import type { GroupOption, ModelOption } from '../../../types'
import { PlaygroundInputControls } from '../playground-input-controls'

vi.mock('@/components/model-group-selector', () => ({
  ModelGroupSelector: () => <div data-testid='model-selector' />,
}))

afterEach(() => {
  vi.unstubAllGlobals()
})

const groups: GroupOption[] = [{ label: 'default', value: 'default', ratio: 1 }]
const models: ModelOption[] = [{ label: 'gpt-4o', value: 'gpt-4o' }]

function imageFile(name = 'shot.png') {
  return new File([new Uint8Array(24)], name, { type: 'image/png' })
}

function AttachmentActions() {
  const attachments = usePromptInputAttachments()
  return (
    <>
      <button onClick={() => attachments.add([imageFile()])} type='button'>
        add-image
      </button>
      <button onClick={() => attachments.clear()} type='button'>
        clear-images
      </button>
    </>
  )
}

function renderControls(options: { models?: ModelOption[]; text?: string }) {
  return render(
    <PromptInputProvider>
      <AttachmentActions />
      <PlaygroundInputControls
        groupValue='default'
        groups={groups}
        modelValue='gpt-4o'
        models={options.models ?? models}
        onGroupChange={() => undefined}
        onModelChange={() => undefined}
        text={options.text ?? ''}
        tools={null}
      />
    </PromptInputProvider>
  )
}

function sendButtons() {
  return screen.getAllByRole('button', { name: /Send/ })
}

describe('PlaygroundInputControls', () => {
  test('enables Send for an image attachment with an empty draft', async () => {
    const stub = vi.fn().mockReturnValue('blob:attachment')
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = stub
        static revokeObjectURL() {}
      }
    )
    vi.stubGlobal(
      'createImageBitmap',
      vi.fn().mockRejectedValue(new Error('not available'))
    )
    renderControls({ text: '   ' })

    for (const button of sendButtons()) {
      expect(button).toBeDisabled()
    }

    fireEvent.click(screen.getByRole('button', { name: 'add-image' }))
    await waitFor(() => {
      for (const button of sendButtons()) expect(button).toBeEnabled()
    })

    fireEvent.click(screen.getByRole('button', { name: 'clear-images' }))
    await waitFor(() => {
      for (const button of sendButtons()) expect(button).toBeDisabled()
    })
  })

  test('keeps Send disabled when no model is available', async () => {
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL() {
          return 'blob:attachment'
        }
        static revokeObjectURL() {}
      }
    )
    vi.stubGlobal(
      'createImageBitmap',
      vi.fn().mockRejectedValue(new Error('not available'))
    )
    renderControls({ models: [], text: 'hello' })

    fireEvent.click(screen.getByRole('button', { name: 'add-image' }))
    await waitFor(() => {
      for (const button of sendButtons()) expect(button).toBeDisabled()
    })
  })
})

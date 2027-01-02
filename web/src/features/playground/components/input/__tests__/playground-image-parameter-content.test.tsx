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
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import { DEFAULT_CONFIG, IMAGE_ASPECT_RATIO_OPTIONS } from '../../../constants'
import type { PlaygroundConfig } from '../../../types'
import { PlaygroundImageParameterContent } from '../playground-image-parameter-content'

function renderPanel(
  overrides: Partial<PlaygroundConfig> = {},
  sizeOptions?: readonly string[]
) {
  const onConfigChange = vi.fn()
  render(
    <PlaygroundImageParameterContent
      config={{ ...DEFAULT_CONFIG, ...overrides }}
      onConfigChange={onConfigChange}
      sizeOptions={sizeOptions}
    />
  )
  return { onConfigChange }
}

function chipLabels() {
  return screen
    .queryAllByRole('button')
    .map((button) => button.textContent)
    .filter((label): label is string => Boolean(label))
}

function ratioChip(label: string) {
  return screen.getByRole('button', { name: label })
}

describe('PlaygroundImageParameterContent aspect ratio control', () => {
  test('renders one chip per ratio and marks the current one', () => {
    renderPanel({ size: '1024x1024' })

    for (const option of IMAGE_ASPECT_RATIO_OPTIONS) {
      expect(ratioChip(option.id)).toHaveAttribute(
        'aria-pressed',
        option.id === '1:1' ? 'true' : 'false'
      )
    }
  })

  test('keeps the square preset when it is already selected', () => {
    renderPanel({ size: '1328x1328' })

    expect(ratioChip('1:1')).toHaveAttribute('aria-pressed', 'true')
  })

  test('selects the matching size preset when a ratio chip is clicked', () => {
    const { onConfigChange } = renderPanel({ size: '1024x1024' })

    fireEvent.click(ratioChip('16:9'))

    expect(onConfigChange).toHaveBeenCalledWith('size', '1664x928')
  })

  test('keeps the current square when 1:1 is clicked on a landscape size', () => {
    const { onConfigChange } = renderPanel({ size: '1664x928' })

    fireEvent.click(ratioChip('1:1'))

    expect(onConfigChange).toHaveBeenCalledWith('size', '1024x1024')
  })

  test('leaves every chip unpressed when the stored size has no ratio', () => {
    renderPanel({ size: 'auto' })

    for (const option of IMAGE_ASPECT_RATIO_OPTIONS) {
      expect(ratioChip(option.id)).toHaveAttribute('aria-pressed', 'false')
    }
  })
})

describe('PlaygroundImageParameterContent seed control', () => {
  test('edits only the image seed', () => {
    const { onConfigChange } = renderPanel()

    fireEvent.change(screen.getByLabelText('Seed'), { target: { value: '7' } })

    expect(onConfigChange).toHaveBeenCalledWith('image_seed', 7)
  })
})

describe('PlaygroundImageParameterContent model-published sizes', () => {
  const modelSizes = ['1536x1024', '1024x1536', '1024x1024'] as const

  test('derives the ratio chips from the model size list', () => {
    renderPanel({ size: '1024x1024' }, modelSizes)

    expect(chipLabels()).toEqual(['3:2', '2:3', '1:1'])
    expect(ratioChip('1:1')).toHaveAttribute('aria-pressed', 'true')
  })

  test('picks a model size when its ratio chip is clicked', () => {
    const { onConfigChange } = renderPanel({ size: '1024x1024' }, modelSizes)

    fireEvent.click(ratioChip('3:2'))

    expect(onConfigChange).toHaveBeenCalledWith('size', '1536x1024')
  })

  test('does not rewrite an unsupported stored size on its own', () => {
    // Normalizing the stored size against the model list lives in the
    // always-mounted Playground root, so this panel (only rendered while the
    // parameter panel is open) must not fire a config update merely by mounting.
    const { onConfigChange } = renderPanel({ size: '1664x928' }, modelSizes)

    expect(onConfigChange).not.toHaveBeenCalled()
  })

  test('keeps the stored size when the model publishes it', () => {
    const { onConfigChange } = renderPanel({ size: '1024x1536' }, modelSizes)

    expect(onConfigChange).not.toHaveBeenCalled()
  })

  test('keeps the built-in presets when the model publishes nothing', () => {
    renderPanel({ size: '1024x1024' }, undefined)

    expect(chipLabels()).toEqual(
      IMAGE_ASPECT_RATIO_OPTIONS.map((option) => option.id)
    )
  })

  test('drops the chips for a model size list without usable ratios', () => {
    renderPanel({ size: 'auto' }, ['auto'])

    expect(chipLabels()).toEqual([])
  })
})

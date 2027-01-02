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

import type { GeneratedImage } from '../../../types'
import { PlaygroundGeneratedImages } from '../playground-generated-images'

const images: GeneratedImage[] = [
  { id: 'img-1', url: 'https://example.com/generated-1.png' },
  {
    id: 'img-2',
    url: 'https://example.com/generated-2.png',
    revisedPrompt: 'a cat under the moon',
  },
]

const TILE_CLASS = 'aspect-square'

function queryTiles() {
  return [...document.querySelectorAll('button')].filter((button) =>
    button.className.includes(TILE_CLASS)
  )
}

function queryAllTiles() {
  return [...document.querySelectorAll('button')].filter((button) =>
    button.className.includes('cursor-zoom-in')
  )
}

function setNaturalSize(img: HTMLImageElement, width: number, height: number) {
  Object.defineProperty(img, 'naturalWidth', {
    configurable: true,
    value: width,
  })
  Object.defineProperty(img, 'naturalHeight', {
    configurable: true,
    value: height,
  })
}

describe('PlaygroundGeneratedImages', () => {
  // Regression: the grid used to be content sized, so until the remote image
  // bytes arrived the tiles collapsed to a couple of pixels and the finished
  // generation looked like it never rendered.
  test('sizes the grid and every tile independently of the image payload', () => {
    render(<PlaygroundGeneratedImages images={images} />)

    const grid = document.querySelector('div.grid')
    expect(grid).not.toBeNull()
    expect(grid?.className).toContain('w-full')

    const tiles = queryTiles()
    expect(tiles).toHaveLength(2)
    for (const tile of tiles) {
      expect(tile.className).toContain('w-full')
      expect(tile.className).toContain('aspect-square')
    }
  })

  test('keeps the tile box while the image is still downloading', () => {
    render(<PlaygroundGeneratedImages images={images} />)

    const [first] = queryTiles()
    const img = first.querySelector('img')
    expect(img).not.toBeNull()
    expect(img).toHaveAttribute('src', images[0].url)
    expect(img?.className).toContain('opacity-0')
    expect(first).toHaveAttribute('aria-label', 'Preview')
    expect(first).not.toBeDisabled()
  })

  test('reveals the image once it finishes downloading', () => {
    render(<PlaygroundGeneratedImages images={images} />)

    const img = queryTiles()[0].querySelector('img') as HTMLImageElement
    fireEvent.load(img)

    expect(img.className).toContain('opacity-100')
    expect(screen.queryByText('Expired')).not.toBeInTheDocument()
  })

  test('flags a dead link as expired and reports it upward', () => {
    const onImageExpired = vi.fn()
    render(
      <PlaygroundGeneratedImages
        images={images}
        onImageExpired={onImageExpired}
      />
    )

    const tiles = queryTiles()
    fireEvent.error(tiles[0].querySelector('img') as HTMLImageElement)

    expect(onImageExpired).toHaveBeenCalledWith('img-1')
    expect(screen.getByText('Expired')).toBeInTheDocument()
    expect(tiles[0]).toBeDisabled()
    expect(tiles[0].querySelector('img')).toBeNull()
    // The healthy sibling is untouched.
    expect(tiles[1].querySelector('img')).not.toBeNull()
    expect(tiles[1]).not.toBeDisabled()
  })

  test('adopts the real aspect ratio once the image loads', () => {
    render(<PlaygroundGeneratedImages images={images} />)

    const [tile] = queryTiles()
    const img = tile.querySelector('img') as HTMLImageElement
    setNaturalSize(img, 1472, 1140)
    fireEvent.load(img)

    // The square placeholder is dropped so a 4:3 output is not cropped.
    expect(tile.className).not.toContain('aspect-square')
    expect(Number.parseFloat(tile.style.aspectRatio)).toBeCloseTo(1472 / 1140, 5)
  })

  test('keeps the square placeholder while the image has not loaded', () => {
    render(<PlaygroundGeneratedImages images={images} />)

    const [tile] = queryTiles()
    expect(tile.className).toContain('aspect-square')
    expect(tile.style.aspectRatio).toBe('')
  })

  test('uses the requested size as the initial aspect ratio before load', () => {
    render(
      <PlaygroundGeneratedImages
        images={[
          {
            id: 'img-sized',
            url: 'https://example.com/wide.png',
            size: '1664x928',
          },
        ]}
      />
    )

    const [tile] = queryAllTiles()
    expect(tile.className).not.toContain('aspect-square')
    expect(Number.parseFloat(tile.style.aspectRatio)).toBeCloseTo(
      1664 / 928,
      5
    )
  })

  test('ignores an unparseable requested size', () => {
    render(
      <PlaygroundGeneratedImages
        images={[
          { id: 'img-auto', url: 'https://example.com/auto.png', size: 'auto' },
        ]}
      />
    )

    const [tile] = queryTiles()
    expect(tile.className).toContain('aspect-square')
    expect(tile.style.aspectRatio).toBe('')
  })

  test('lets the loaded natural size override the requested size', () => {
    render(
      <PlaygroundGeneratedImages
        images={[
          {
            id: 'img-sized',
            url: 'https://example.com/wide.png',
            size: '1664x928',
          },
        ]}
      />
    )

    const [tile] = queryAllTiles()
    const img = tile.querySelector('img') as HTMLImageElement
    setNaturalSize(img, 1024, 1536)
    fireEvent.load(img)

    expect(Number.parseFloat(tile.style.aspectRatio)).toBeCloseTo(1024 / 1536, 5)
  })

  test('keeps the requested size when the loaded image reports no dimensions', () => {
    render(
      <PlaygroundGeneratedImages
        images={[
          {
            id: 'img-sized',
            url: 'https://example.com/wide.png',
            size: '1664x928',
          },
        ]}
      />
    )

    const [tile] = queryAllTiles()
    const img = tile.querySelector('img') as HTMLImageElement
    setNaturalSize(img, 0, 0)
    fireEvent.load(img)

    expect(Number.parseFloat(tile.style.aspectRatio)).toBeCloseTo(
      1664 / 928,
      5
    )
  })

  test('renders a persisted expired link without requesting it again', () => {
    render(
      <PlaygroundGeneratedImages
        images={[{ id: 'img-3', url: 'https://example.com/dead.png', expired: true }]}
      />
    )

    const [tile] = queryTiles()
    expect(screen.getByText('Expired')).toBeInTheDocument()
    expect(tile.querySelector('img')).toBeNull()
    expect(tile).toBeDisabled()
  })
})

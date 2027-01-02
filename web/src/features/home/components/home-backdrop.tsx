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
import type { CSSProperties } from 'react'

const STAR_COUNT = 72

type Star = {
  left: number
  top: number
  size: number
  opacity: number
  duration: number
  delay: number
}

/* mulberry32: a tiny deterministic PRNG so the star field is identical on
 * every render (and between the dev server and a production build).
 * Math.random() would reshuffle the sky on each mount. */
function createStars(count: number): Star[] {
  let seed = 0x9e3779b9
  const next = () => {
    seed = (seed + 0x6d2b79f5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }

  return Array.from({ length: count }, () => ({
    left: next() * 100,
    top: next() * 100,
    size: 1 + next() * 1.6,
    opacity: 0.22 + next() * 0.6,
    duration: 3.4 + next() * 4.6,
    delay: next() * 6,
  }))
}

const STARS = createStars(STAR_COUNT)

/**
 * Landing-page-only night sky painted behind the home content.
 *
 * The shared dark canvas is a flat neutral charcoal, which makes the landing
 * page read as plain grey. These layers add a dedicated backdrop instead: an
 * indigo wash derived from `--primary` (so colour presets still tint it), a
 * horizon glow, a faint grid and a star field.
 *
 * Every layer is `dark:`-gated, so light mode and the rest of the app are
 * untouched. The backdrop is purely decorative: `aria-hidden`, no pointer
 * events and no layout impact (`absolute` + `-z-10` inside the home wrapper).
 * Star sizes, positions and timings live in CSS custom properties; the
 * twinkle animation is disabled under `prefers-reduced-motion`.
 */
export function HomeBackdrop() {
  return (
    <div
      aria-hidden
      data-slot='home-backdrop'
      className='pointer-events-none absolute inset-0 -z-10 overflow-hidden'
    >
      <div className='home-night-sky hidden dark:block' />
      <div className='home-night-field hidden dark:block'>
        <div className='home-night-grid' />
        {STARS.map((star) => (
          <span
            key={`${star.left}-${star.top}`}
            className='home-night-star'
            style={
              {
                left: `${star.left}%`,
                top: `${star.top}%`,
                width: `${star.size}px`,
                height: `${star.size}px`,
                '--star-opacity': star.opacity,
                '--star-duration': `${star.duration}s`,
                '--star-delay': `${star.delay}s`,
              } as CSSProperties
            }
          />
        ))}
      </div>
    </div>
  )
}

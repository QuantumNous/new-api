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

const STAR_COUNT = 64

type Star = {
  left: number
  top: number
  size: number
  opacity: number
  duration: number
  delay: number
}

/* mulberry32: deterministic PRNG so the star field stays identical between
 * renders and between the dev server and a production build. */
function createStars(count: number): Star[] {
  let seed = 0x51f15e
  const next = () => {
    seed = (seed + 0x6d2b79f5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }

  return Array.from({ length: count }, () => ({
    left: next() * 100,
    top: next() * 100,
    size: 1 + next() * 1.4,
    opacity: 0.2 + next() * 0.55,
    duration: 3.2 + next() * 4.4,
    delay: next() * 6,
  }))
}

const STARS = createStars(STAR_COUNT)

/**
 * Decorative backdrop for the authentication screens (sign-in, sign-up,
 * recovery). Dark mode paints a night sky with a glowing crescent planet and
 * a soft orb, echoing the landing page; light mode keeps a pale wash with the
 * same geometry. Layers are `aria-hidden`, non-interactive and have no layout
 * impact. Star twinkle stops under `prefers-reduced-motion`.
 */
export function AuthBackdrop() {
  return (
    <div
      aria-hidden
      data-slot='auth-backdrop'
      className='pointer-events-none absolute inset-0 overflow-hidden'
    >
      <div className='auth-cosmos-sky' />
      <div className='auth-cosmos-planet' />
      <div className='auth-cosmos-orb' />
      <div className='auth-cosmos-stars hidden dark:block'>
        {STARS.map((star) => (
          <span
            key={`${star.left}-${star.top}`}
            className='auth-cosmos-star'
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

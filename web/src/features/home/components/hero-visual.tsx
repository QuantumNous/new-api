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
import { Waypoints } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

interface HeroVisualProps {
  className?: string
}

/**
 * Hero constellation geometry, expressed in the units of the 100×80 SVG
 * viewBox. The box is `aspect-[5/4]`, so `x` maps directly to a percentage of
 * the width and `y / 80` to a percentage of the height.
 */
const HUB = { x: 37, y: 34.2, r: 23 }
const ENDPOINT_ANCHOR_X = 74

// Model providers orbit the gateway planet on two tilted rings.
const PROVIDERS = [
  { name: 'OpenAI', x: 7.5, y: 37.8 },
  { name: 'Claude', x: 23.3, y: 13.3 },
  { name: 'Gemini', x: 58.6, y: 16.1 },
  { name: 'DeepSeek', x: 15.4, y: 52.3 },
  { name: 'Qwen', x: 50.7, y: 55.1 },
  { name: 'Doubao', x: 66.3, y: 53.2 },
] as const

// Unified API endpoints leaving the gateway on the right-hand side.
const ENDPOINTS = [
  { path: '/v1/chat/completions', top: 26 },
  { path: '/v1/responses', top: 42 },
  { path: '/v1/messages', top: 58 },
  { path: '/v1beta/models', top: 74 },
] as const

const ENDPOINT_CHIP =
  'border-border/70 bg-background/70 dark:border-white/10 dark:bg-white/[0.045] flex items-center gap-1.5 rounded-lg border px-2 py-1 font-mono text-[10px] whitespace-nowrap backdrop-blur-sm'

function connectorPath(top: number): string {
  const targetY = top * 0.8
  const dx = ENDPOINT_ANCHOR_X - HUB.x
  const dy = targetY - HUB.y
  const length = Math.hypot(dx, dy)
  const startX = HUB.x + (dx / length) * HUB.r
  const startY = HUB.y + (dy / length) * HUB.r
  return [
    `M ${startX.toFixed(1)} ${startY.toFixed(1)}`,
    `C ${(startX + 7).toFixed(1)} ${startY.toFixed(1)},`,
    `${(ENDPOINT_ANCHOR_X - 9).toFixed(1)} ${targetY.toFixed(1)},`,
    `${ENDPOINT_ANCHOR_X} ${targetY.toFixed(1)}`,
  ].join(' ')
}

/**
 * Landing hero key visual: model providers orbit a lit gateway planet and
 * leave through curved connectors as unified API endpoints. Everything is
 * drawn straight onto the page (no card, no window chrome) so the gateway
 * topology becomes part of the hero composition instead of a boxed diagram.
 */
export function HeroVisual(props: HeroVisualProps) {
  const { t } = useTranslation()

  return (
    <div className={cn('relative', props.className)}>
      <div aria-hidden className='hero-network-glow' />

      <div className='relative aspect-[5/4] w-full translate-x-[8%] sm:translate-x-0'>
        <div
          aria-hidden
          className='hero-planet absolute top-[14%] left-[14%] aspect-square w-[46%] rounded-full'
        />
        <div className='absolute top-[14%] left-[14%] flex aspect-square w-[46%] flex-col items-center justify-center gap-1.5'>
          <Waypoints className='text-primary size-5' strokeWidth={1.75} />
          <span className='text-[11px] font-semibold tracking-tight'>
            {t('New API')}
          </span>
        </div>

        <svg
          aria-hidden
          viewBox='0 0 100 80'
          preserveAspectRatio='none'
          fill='none'
          className='text-primary pointer-events-none absolute inset-0 h-full w-full'
        >
          {/* Provider orbits around the gateway planet */}
          <ellipse
            cx={HUB.x}
            cy={HUB.y}
            rx='35'
            ry='13.5'
            transform={`rotate(-22 ${HUB.x} ${HUB.y})`}
            stroke='currentColor'
            strokeOpacity={0.3}
            strokeWidth={1}
            vectorEffect='non-scaling-stroke'
          />
          <ellipse
            cx={HUB.x}
            cy={HUB.y}
            rx='39'
            ry='18'
            transform={`rotate(18 ${HUB.x} ${HUB.y})`}
            stroke='currentColor'
            strokeOpacity={0.18}
            strokeWidth={1}
            strokeDasharray='1 5'
            vectorEffect='non-scaling-stroke'
          />

          {/* Gateway → unified endpoints */}
          {ENDPOINTS.map((endpoint, index) => (
            <g key={endpoint.path}>
              <path
                d={connectorPath(endpoint.top)}
                stroke='currentColor'
                strokeOpacity={0.26}
                strokeWidth={1}
                vectorEffect='non-scaling-stroke'
              />
              {index % 2 === 1 && (
                <path
                  d={connectorPath(endpoint.top)}
                  className='landing-flow-line'
                  stroke='currentColor'
                  strokeOpacity={0.65}
                  strokeWidth={1.25}
                  vectorEffect='non-scaling-stroke'
                />
              )}
            </g>
          ))}
        </svg>

        <span className='text-muted-foreground absolute top-0 left-0 hidden text-[10px] font-medium tracking-wide sm:block'>
          {t('Upstream providers')}
        </span>
        <span className='text-muted-foreground absolute top-[10%] right-0 hidden text-[10px] font-medium tracking-wide sm:block'>
          {t('Unified API endpoints')}
        </span>

        {PROVIDERS.map((provider) => (
          <div
            key={provider.name}
            className='absolute -translate-x-1/2 -translate-y-1/2'
            style={{
              left: `${provider.x}%`,
              top: `${(provider.y / 80) * 100}%`,
            }}
          >
            <span className='relative flex size-2'>
              <span className='bg-primary/25 absolute -inset-1.5 rounded-full' />
              <span className='bg-primary relative size-2 rounded-full' />
            </span>
            <span className='text-foreground/85 absolute bottom-full left-1/2 mb-2 -translate-x-1/2 text-[11px] font-medium whitespace-nowrap'>
              {provider.name}
            </span>
          </div>
        ))}

        {ENDPOINTS.map((endpoint) => (
          <div
            key={endpoint.path}
            className={cn(
              ENDPOINT_CHIP,
              'absolute right-0 hidden -translate-y-1/2 sm:flex'
            )}
            style={{ top: `${endpoint.top}%` }}
          >
            <span className='text-[9px] font-semibold text-emerald-600 dark:text-emerald-400'>
              POST
            </span>
            <span className='text-muted-foreground'>{endpoint.path}</span>
          </div>
        ))}
      </div>

      {/* Endpoints read better as a static row once the network gets narrow */}
      <div className='mt-4 flex flex-wrap gap-1.5 sm:hidden'>
        {ENDPOINTS.map((endpoint) => (
          <div key={endpoint.path} className={ENDPOINT_CHIP}>
            <span className='text-[9px] font-semibold text-emerald-600 dark:text-emerald-400'>
              POST
            </span>
            <span className='text-muted-foreground'>{endpoint.path}</span>
          </div>
        ))}
      </div>
    </div>
  )
}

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

import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

interface HeroVisualProps {
  className?: string
}

interface Point {
  x: number
  y: number
}

const PROVIDERS = [
  { name: 'OpenAI', icon: 'OpenAI' },
  { name: 'Claude', icon: 'Claude.Color' },
  { name: 'Gemini', icon: 'Gemini.Color' },
  { name: 'DeepSeek', icon: 'DeepSeek.Color' },
  { name: 'Qwen', icon: 'Qwen.Color' },
  { name: 'Doubao', icon: 'Doubao.Color' },
] as const

// Percent coordinates inside the diagram box (md and up).
const PROVIDER_POINTS: Point[] = [
  { x: 13, y: 24 },
  { x: 29, y: 24 },
  { x: 13, y: 52 },
  { x: 29, y: 52 },
  { x: 13, y: 80 },
  { x: 29, y: 80 },
]

const ENDPOINTS = [
  '/v1/chat/completions',
  '/v1/responses',
  '/v1/messages',
  '/v1beta/models',
] as const

const ENDPOINT_POINTS: Point[] = [
  { x: 80, y: 22 },
  { x: 80, y: 42 },
  { x: 80, y: 62 },
  { x: 80, y: 82 },
]

const HUB: Point = { x: 50, y: 50 }

function connectorPath(from: Point, to: Point): string {
  const midX = (from.x + to.x) / 2
  return `M ${from.x} ${from.y} C ${midX} ${from.y}, ${midX} ${to.y}, ${to.x} ${to.y}`
}

/**
 * Original key visual for the landing hero: model providers flow through a
 * single gateway core and out to a unified set of API endpoints.
 */
export function HeroVisual(props: HeroVisualProps) {
  const { t } = useTranslation()

  return (
    <div className={cn('relative', props.className)}>
      <div className='border-border/80 bg-card relative overflow-hidden rounded-2xl border shadow-[0_1px_2px_rgba(0,0,0,0.03),0_24px_60px_-32px_rgba(15,23,42,0.25)]'>
        {/* Soft wash + dot grid */}
        <div
          aria-hidden
          className='pointer-events-none absolute inset-0 bg-[radial-gradient(circle_at_50%_45%,color-mix(in_oklch,var(--primary)_12%,transparent),transparent_62%)]'
        />
        <div
          aria-hidden
          className='pointer-events-none absolute inset-0 bg-[radial-gradient(circle,var(--border)_1px,transparent_1px)] bg-[size:22px_22px] opacity-70'
        />

        {/* Window chrome */}
        <div className='border-border/70 bg-muted/30 relative flex items-center justify-between gap-3 border-b px-4 py-2.5'>
          <div className='flex items-center gap-1.5' aria-hidden>
            <span className='bg-border size-2 rounded-full' />
            <span className='bg-border size-2 rounded-full' />
            <span className='bg-border size-2 rounded-full' />
          </div>
          <div className='bg-background/70 text-muted-foreground flex items-center gap-1.5 rounded-md px-2.5 py-0.5 font-mono text-[11px]'>
            <span className='size-1.5 rounded-full bg-emerald-500' />
            <span>api-gateway</span>
          </div>
          <span className='text-muted-foreground font-mono text-[11px]'>
            v1
          </span>
        </div>

        {/* Desktop diagram */}
        <div className='relative hidden h-[380px] md:block'>
          <svg
            aria-hidden
            className='text-primary absolute inset-0 h-full w-full'
            viewBox='0 0 100 100'
            preserveAspectRatio='none'
            fill='none'
          >
            {PROVIDER_POINTS.map((point, index) => (
              <path
                key={`provider-${PROVIDERS[index].name}`}
                d={connectorPath(point, HUB)}
                stroke='currentColor'
                strokeOpacity={0.22}
                strokeWidth={1}
                vectorEffect='non-scaling-stroke'
              />
            ))}
            {ENDPOINT_POINTS.map((point, index) => (
              <path
                key={`endpoint-${ENDPOINTS[index]}`}
                d={connectorPath(HUB, point)}
                stroke='currentColor'
                strokeOpacity={0.22}
                strokeWidth={1}
                vectorEffect='non-scaling-stroke'
              />
            ))}
            <path
              className='landing-flow-line'
              d={connectorPath(PROVIDER_POINTS[3], HUB)}
              stroke='currentColor'
              strokeOpacity={0.65}
              strokeWidth={1.5}
              vectorEffect='non-scaling-stroke'
            />
            <path
              className='landing-flow-line'
              d={connectorPath(HUB, ENDPOINT_POINTS[0])}
              stroke='currentColor'
              strokeOpacity={0.65}
              strokeWidth={1.5}
              vectorEffect='non-scaling-stroke'
            />
          </svg>

          <span className='text-muted-foreground absolute top-[5%] left-[5%] text-[11px] font-medium tracking-wide'>
            {t('Upstream providers')}
          </span>
          <span className='text-muted-foreground absolute top-[5%] right-[5%] text-[11px] font-medium tracking-wide'>
            {t('Unified API endpoints')}
          </span>

          {PROVIDERS.map((provider, index) => (
            <div
              key={provider.name}
              className='border-border/80 bg-background text-foreground absolute flex -translate-x-1/2 -translate-y-1/2 items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-[11px] font-medium whitespace-nowrap shadow-xs'
              style={{
                left: `${PROVIDER_POINTS[index].x}%`,
                top: `${PROVIDER_POINTS[index].y}%`,
              }}
            >
              {getLobeIcon(provider.icon, 14)}
              <span>{provider.name}</span>
            </div>
          ))}

          {ENDPOINTS.map((endpoint, index) => (
            <div
              key={endpoint}
              className='border-border/80 bg-background text-muted-foreground absolute flex -translate-x-1/2 -translate-y-1/2 items-center gap-1.5 rounded-lg border px-2.5 py-1.5 font-mono text-[11px] whitespace-nowrap shadow-xs'
              style={{
                left: `${ENDPOINT_POINTS[index].x}%`,
                top: `${ENDPOINT_POINTS[index].y}%`,
              }}
            >
              <span className='text-[10px] font-semibold text-emerald-600 dark:text-emerald-400'>
                POST
              </span>
              <span>{endpoint}</span>
            </div>
          ))}

          {/* Gateway core */}
          <div className='absolute top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2'>
            <div className='border-primary/25 flex size-44 items-center justify-center rounded-full border border-dashed'>
              <div className='border-border/80 bg-background flex size-32 items-center justify-center rounded-full border shadow-sm'>
                <div className='flex flex-col items-center gap-1'>
                  <Waypoints
                    className='text-primary size-5'
                    strokeWidth={1.75}
                  />
                  <span className='text-[11px] font-semibold tracking-tight'>
                    {t('New API')}
                  </span>
                </div>
              </div>
            </div>
          </div>
        </div>

        {/* Mobile stack */}
        <div className='relative grid gap-4 p-4 md:hidden'>
          <div>
            <p className='text-muted-foreground text-[11px] font-medium tracking-wide'>
              {t('Upstream providers')}
            </p>
            <div className='mt-2 flex flex-wrap gap-1.5'>
              {PROVIDERS.map((provider) => (
                <span
                  key={provider.name}
                  className='border-border/80 bg-background inline-flex items-center gap-1.5 rounded-lg border px-2 py-1 text-[11px] font-medium'
                >
                  {getLobeIcon(provider.icon, 14)}
                  {provider.name}
                </span>
              ))}
            </div>
          </div>
          <div className='flex items-center gap-2'>
            <span className='bg-border/70 h-px flex-1' />
            <span className='border-border/80 bg-background inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-[11px] font-semibold'>
              <Waypoints className='text-primary size-3.5' strokeWidth={1.75} />
              {t('New API')}
            </span>
            <span className='bg-border/70 h-px flex-1' />
          </div>
          <div>
            <p className='text-muted-foreground text-[11px] font-medium tracking-wide'>
              {t('Unified API endpoints')}
            </p>
            <div className='mt-2 grid gap-1.5'>
              {ENDPOINTS.map((endpoint) => (
                <span
                  key={endpoint}
                  className='border-border/80 bg-background text-muted-foreground rounded-lg border px-2.5 py-1.5 font-mono text-[11px]'
                >
                  {endpoint}
                </span>
              ))}
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

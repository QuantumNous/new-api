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
import { useTranslation } from 'react-i18next'

import { DocsButton } from '../docs-button'
import { HeroTerminalDemo } from '../hero-terminal-demo'

const ENDPOINTS = [
  '/v1/chat/completions',
  '/v1/responses',
  '/v1/messages',
  '/v1beta/models',
] as const

export function Developer() {
  const { t } = useTranslation()

  return (
    <section className='border-border/70 bg-muted/30 border-t py-16 md:py-24'>
      <div className='mx-auto grid w-full max-w-7xl items-center gap-10 px-6 lg:grid-cols-2 lg:gap-16'>
        <div>
          <p className='text-muted-foreground text-xs font-semibold tracking-[0.18em] uppercase'>
            {t('Developer Friendly')}
          </p>
          <h2 className='mt-3 text-2xl font-bold tracking-tight sm:text-3xl md:text-4xl'>
            {t('Multi-protocol Compatible')}
          </h2>
          <p className='text-muted-foreground mt-4 max-w-lg text-sm leading-relaxed md:text-base'>
            {t(
              'Connect through OpenAI, Claude, Gemini, and other compatible API routes'
            )}
          </p>

          <ul className='mt-8 grid gap-2 sm:grid-cols-2'>
            {ENDPOINTS.map((endpoint) => (
              <li
                key={endpoint}
                className='border-border/70 bg-background text-muted-foreground flex min-w-0 items-start gap-2 rounded-lg border px-3 py-2 font-mono text-[11px] leading-5'
              >
                <span className='mt-px shrink-0 rounded bg-emerald-500/10 px-1.5 text-[10px] font-semibold text-emerald-600 dark:text-emerald-400'>
                  POST
                </span>
                <span className='break-all'>{endpoint}</span>
              </li>
            ))}
          </ul>

          <div className='mt-8'>
            <DocsButton />
          </div>
        </div>

        <HeroTerminalDemo />
      </div>
    </section>
  )
}

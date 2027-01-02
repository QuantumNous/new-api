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
import { BarChart3, Settings, Zap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

export function HowItWorks() {
  const { t } = useTranslation()

  const steps = [
    {
      num: '01',
      title: t('Configure'),
      desc: t(
        'Add your API keys, set up channels and configure access permissions'
      ),
      icon: Settings,
    },
    {
      num: '02',
      title: t('Connect'),
      desc: t(
        'Connect through OpenAI, Claude, Gemini, and other compatible API routes'
      ),
      icon: Zap,
    },
    {
      num: '03',
      title: t('Monitor'),
      desc: t('Track usage, costs and performance with real-time analytics'),
      icon: BarChart3,
    },
  ]

  return (
    <section className='border-border/70 border-t py-16 md:py-24'>
      <div className='mx-auto w-full max-w-7xl px-6'>
        <div className='mx-auto max-w-2xl text-center'>
          <p className='text-muted-foreground text-xs font-semibold tracking-[0.18em] uppercase'>
            {t('How It Works')}
          </p>
          <h2 className='mt-3 text-2xl font-bold tracking-tight sm:text-3xl md:text-4xl'>
            {t('Three steps to get started')}
          </h2>
        </div>

        <ol className='mt-12 grid gap-4 md:grid-cols-3'>
          {steps.map((step) => {
            const Icon = step.icon
            return (
              <li
                key={step.num}
                className='border-border/70 bg-card hover:border-border rounded-xl border p-6 transition-colors'
              >
                <div className='flex items-center justify-between'>
                  <div className='bg-muted text-foreground flex size-10 items-center justify-center rounded-lg'>
                    <Icon className='size-5' strokeWidth={1.75} />
                  </div>
                  <span className='text-muted-foreground font-mono text-xs'>
                    {step.num}
                  </span>
                </div>
                <h3 className='mt-5 text-base font-semibold tracking-tight'>
                  {step.title}
                </h3>
                <p className='text-muted-foreground mt-2 text-sm leading-relaxed'>
                  {step.desc}
                </p>
              </li>
            )
          })}
        </ol>
      </div>
    </section>
  )
}

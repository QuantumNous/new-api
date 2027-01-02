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

import { cn } from '@/lib/utils'

interface StatsProps {
  className?: string
}

export function Stats(props: StatsProps) {
  const { t } = useTranslation()

  const stats = [
    { value: '50+', label: t('upstream services integrated') },
    { value: '100+', label: t('model billing support') },
    { value: '50+', label: t('compatible API routes') },
    { value: '10+', label: t('scheduling controls') },
  ]

  return (
    <section className={cn('border-border/70 border-t', props.className)}>
      <div className='mx-auto w-full max-w-7xl px-6 py-12 md:py-16'>
        <dl className='divide-border/70 grid grid-cols-2 gap-y-8 md:grid-cols-4 md:divide-x'>
          {stats.map((stat) => (
            <div
              key={stat.label}
              className='flex flex-col items-center gap-1.5 text-center'
            >
              <dd className='order-1 text-3xl font-bold tracking-tight tabular-nums md:text-4xl'>
                {stat.value}
              </dd>
              <dt className='text-muted-foreground order-2 text-xs md:text-sm'>
                {stat.label}
              </dt>
            </div>
          ))}
        </dl>
      </div>
    </section>
  )
}

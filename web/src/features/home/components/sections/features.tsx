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
import {
  Code,
  DollarSign,
  Gauge,
  Globe,
  HeartHandshake,
  Shield,
  Users,
  Zap,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

interface FeaturesProps {
  className?: string
}

const FEATURE_STYLES = {
  fast: 'bg-blue-500/10 text-blue-600 dark:bg-blue-400/10 dark:text-blue-400',
  secure:
    'bg-emerald-500/10 text-emerald-600 dark:bg-emerald-400/10 dark:text-emerald-400',
  global:
    'bg-violet-500/10 text-violet-600 dark:bg-violet-400/10 dark:text-violet-400',
  developer:
    'bg-amber-500/10 text-amber-600 dark:bg-amber-400/10 dark:text-amber-400',
  performance:
    'bg-cyan-500/10 text-cyan-600 dark:bg-cyan-400/10 dark:text-cyan-400',
  billing:
    'bg-rose-500/10 text-rose-600 dark:bg-rose-400/10 dark:text-rose-400',
  team: 'bg-indigo-500/10 text-indigo-600 dark:bg-indigo-400/10 dark:text-indigo-400',
  open: 'bg-teal-500/10 text-teal-600 dark:bg-teal-400/10 dark:text-teal-400',
} as const

const GATEWAY_CAPABILITIES = [
  'Cost Tracking',
  'Model Access',
  'Guardrails',
  'Observability',
  'Budgets',
  'Load Balancing',
  'Rate Limiting',
  'Token Mgmt',
  'Prompt Caching',
  'Pass-Through',
] as const

export function Features(_props: FeaturesProps) {
  const { t } = useTranslation()

  const features = [
    {
      id: 'fast',
      icon: Zap,
      title: t('Lightning Fast'),
      desc: t(
        'Optimized network architecture ensures millisecond response times'
      ),
    },
    {
      id: 'secure',
      icon: Shield,
      title: t('Secure & Reliable'),
      desc: t(
        'Enterprise-grade security with comprehensive permission management'
      ),
    },
    {
      id: 'global',
      icon: Globe,
      title: t('Global Coverage'),
      desc: t('Multi-region deployment for stable global access'),
    },
    {
      id: 'developer',
      icon: Code,
      title: t('Developer Friendly'),
      desc: t('Compatible API routes for common AI application workflows'),
    },
    {
      id: 'performance',
      icon: Gauge,
      title: t('High Performance'),
      desc: t('Support for high concurrency with automatic load balancing'),
    },
    {
      id: 'billing',
      icon: DollarSign,
      title: t('Transparent Billing'),
      desc: t('Pay-as-you-go with real-time usage monitoring'),
    },
    {
      id: 'team',
      icon: Users,
      title: t('Team Collaboration'),
      desc: t('Multi-user management with flexible permission allocation'),
    },
    {
      id: 'open',
      icon: HeartHandshake,
      title: t('Open Source'),
      desc: t('Community driven, self-hosted, and extensible'),
    },
  ] as const

  return (
    <section id='features' className={cn('py-16 md:py-24', _props.className)}>
      <div className='mx-auto w-full max-w-7xl px-6'>
        <div className='mx-auto max-w-2xl text-center'>
          <p className='text-muted-foreground text-xs font-semibold tracking-[0.18em] uppercase'>
            {t('Core Features')}
          </p>
          <h2 className='mt-3 text-2xl font-bold tracking-tight sm:text-3xl md:text-4xl'>
            {t('Built for developers,')}
            <br />
            {t('designed for scale')}
          </h2>
        </div>

        <div className='mt-12 grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
          {features.map((feature) => {
            const Icon = feature.icon
            return (
              <div
                key={feature.id}
                className='border-border/70 bg-card hover:border-border hover:bg-muted/30 rounded-xl border p-6 transition-colors'
              >
                <div
                  className={cn(
                    'flex size-10 items-center justify-center rounded-lg',
                    FEATURE_STYLES[feature.id]
                  )}
                >
                  <Icon className='size-5' strokeWidth={1.75} />
                </div>
                <h3 className='mt-5 text-base font-semibold tracking-tight'>
                  {feature.title}
                </h3>
                <p className='text-muted-foreground mt-2 text-sm leading-relaxed'>
                  {feature.desc}
                </p>
              </div>
            )
          })}
        </div>

        {/* Gateway capabilities */}
        <div className='mt-12 flex flex-col items-center gap-4'>
          <span className='text-muted-foreground text-[11px] font-semibold tracking-[0.18em] uppercase'>
            {t('Gateway capabilities')}
          </span>
          <div className='flex flex-wrap justify-center gap-2'>
            {GATEWAY_CAPABILITIES.map((capability) => (
              <span
                key={capability}
                className='border-border/70 bg-background text-muted-foreground rounded-full border px-3 py-1 text-xs'
              >
                {t(capability)}
              </span>
            ))}
          </div>
        </div>
      </div>
    </section>
  )
}

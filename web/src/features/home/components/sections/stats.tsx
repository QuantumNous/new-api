/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { useRef, useEffect, useCallback, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Activity, Gauge, Server, ShieldCheck } from 'lucide-react'

import { GlassCard } from '../glass-card'

interface CounterProps {
  end: number
  suffix?: string
  prefix?: string
  duration?: number
  decimals?: number
}

function Counter(props: CounterProps) {
  const { end, suffix = '', prefix = '', duration = 1600, decimals = 0 } = props
  const ref = useRef<HTMLSpanElement>(null)
  const startedRef = useRef(false)

  const formatValue = useCallback(
    (v: number) =>
      decimals > 0 ? v.toFixed(decimals) : Math.round(v).toLocaleString(),
    [decimals]
  )

  const animate = useCallback(() => {
    const el = ref.current
    if (!el) return
    const start = performance.now()
    const step = (now: number) => {
      const progress = Math.min((now - start) / duration, 1)
      const eased = 1 - Math.pow(1 - progress, 3)
      el.textContent = `${prefix}${formatValue(eased * end)}${suffix}`
      if (progress < 1) requestAnimationFrame(step)
    }
    requestAnimationFrame(step)
  }, [end, duration, prefix, suffix, formatValue])

  useEffect(() => {
    const el = ref.current
    if (!el) return

    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    if (mq.matches) {
      el.textContent = `${prefix}${formatValue(end)}${suffix}`
      return
    }

    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting && !startedRef.current) {
          startedRef.current = true
          animate()
          observer.unobserve(el)
        }
      },
      { threshold: 0.3 }
    )

    observer.observe(el)
    return () => observer.disconnect()
  }, [animate, end, prefix, suffix, formatValue])

  return (
    <span ref={ref} className='tabular-nums font-mono'>
      {prefix}0{suffix}
    </span>
  )
}

interface BentoStatItem {
  icon: ReactNode
  end: number
  prefix?: string
  suffix: string
  decimals?: number
  titleKey: string
  subtitleKey: string
}

export function Stats() {
  const { t } = useTranslation()

  const stats: BentoStatItem[] = [
    {
      icon: <Activity className='size-5 text-emerald-500' />,
      end: 99.99,
      suffix: '%',
      decimals: 2,
      titleKey: 'High Availability SLA',
      subtitleKey: 'Active-Active Multi-Cloud Resiliency',
    },
    {
      icon: <Gauge className='size-5 text-blue-500' />,
      end: 15,
      prefix: '< ',
      suffix: 'ms',
      titleKey: 'Ultra-Low Gateway Overhead',
      subtitleKey: 'Sub-millisecond dynamic routing dispatch',
    },
    {
      icon: <Server className='size-5 text-purple-500' />,
      end: 40,
      suffix: '+',
      titleKey: 'Aggregated Upstream Providers',
      subtitleKey: 'OpenAI, Claude, DeepSeek, & custom clusters',
    },
    {
      icon: <ShieldCheck className='size-5 text-amber-500' />,
      end: 100,
      suffix: '%',
      titleKey: 'Standard Protocol Parity',
      subtitleKey: 'Deterministic token metering & streaming',
    },
  ]

  return (
    <section className='relative z-10 mx-auto max-w-7xl px-6 py-6 md:py-10'>
      <div className='grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4'>
        {stats.map((s, idx) => (
          <GlassCard
            key={s.titleKey}
            interactive
            className='landing-animate-fade-up p-5'
            style={{ animationDelay: `${idx * 60}ms` }}
          >
            <div className='flex items-center justify-between mb-3'>
              <div className='flex size-9 items-center justify-center rounded-lg border border-border/50 bg-muted/30'>
                {s.icon}
              </div>
              <span className='font-mono text-[10px] uppercase tracking-wider text-muted-foreground/70'>
                Metrics
              </span>
            </div>
            <div className='text-3xl font-extrabold tracking-tight text-foreground'>
              <Counter
                end={s.end}
                prefix={s.prefix}
                suffix={s.suffix}
                decimals={s.decimals}
              />
            </div>
            <div className='mt-2 font-medium text-sm text-foreground/90'>
              {t(s.titleKey)}
            </div>
            <p className='mt-1 text-xs text-muted-foreground leading-normal'>
              {t(s.subtitleKey)}
            </p>
          </GlassCard>
        ))}
      </div>
    </section>
  )
}

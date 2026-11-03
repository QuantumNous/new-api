/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { Settings2, Zap, LineChart } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { GlassCard } from '../glass-card'

export function HowItWorks() {
  const { t } = useTranslation()

  const steps = [
    {
      num: '01',
      title: t('Configure Endpoints'),
      desc: t(
        'Bind multi-cloud upstream channels, set routing weights, and define custom token pricing rules in seconds.'
      ),
      icon: <Settings2 className='size-6 text-blue-500' strokeWidth={1.8} />,
    },
    {
      num: '02',
      title: t('Connect Seamlessly'),
      desc: t(
        'Switch your application API baseURL with 100% protocol compatibility across OpenAI, Claude, and local models.'
      ),
      icon: <Zap className='size-6 text-amber-500' strokeWidth={1.8} />,
    },
    {
      num: '03',
      title: t('Observe & Scale'),
      desc: t(
        'Real-time token telemetry, millisecond latency metrics, and automated fault failover without service interruption.'
      ),
      icon: <LineChart className='size-6 text-emerald-500' strokeWidth={1.8} />,
    },
  ]

  return (
    <section className='relative z-10 px-6 py-16 md:py-24 border-t border-border/40'>
      <div className='mx-auto max-w-7xl'>
        <div className='mx-auto max-w-2xl text-center mb-12 md:mb-16'>
          <div className='mb-3 inline-flex items-center gap-1.5 rounded-full border border-border/60 bg-muted/30 px-3 py-1 text-xs font-mono font-medium text-muted-foreground'>
            Workflow Pipeline
          </div>
          <h2 className='text-3xl font-extrabold tracking-tight text-foreground md:text-4xl'>
            {t('Three Steps to Production Readiness')}
          </h2>
          <p className='mt-3 text-base text-muted-foreground leading-relaxed'>
            {t('Zero code changes to your application layer. Start routing enterprise inference immediately.')}
          </p>
        </div>

        <div className='grid gap-6 md:grid-cols-3'>
          {steps.map((step) => (
            <GlassCard
              key={step.num}
              interactive
              className='relative flex flex-col items-start p-7'
            >
              <div className='flex items-center justify-between w-full mb-6'>
                <div className='flex size-12 items-center justify-center rounded-xl border border-border/50 bg-muted/30'>
                  {step.icon}
                </div>
                <span className='font-mono text-2xl font-extrabold text-muted-foreground/30'>
                  {step.num}
                </span>
              </div>
              <h3 className='mb-2.5 text-lg font-bold text-foreground tracking-tight'>
                {step.title}
              </h3>
              <p className='text-sm text-muted-foreground leading-relaxed'>
                {step.desc}
              </p>
            </GlassCard>
          ))}
        </div>
      </div>
    </section>
  )
}

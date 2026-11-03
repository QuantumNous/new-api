/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { Link } from '@tanstack/react-router'
import { ArrowRight, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { GlassCard } from '../glass-card'

interface CTAProps {
  className?: string
  isAuthenticated?: boolean
}

export function CTA(props: CTAProps) {
  const { t } = useTranslation()

  if (props.isAuthenticated) {
    return null
  }

  return (
    <section className='relative z-10 px-6 py-20 md:py-28'>
      <div className='mx-auto max-w-5xl'>
        <GlassCard glow className='relative overflow-hidden p-8 md:p-14 text-center'>
          {/* Subtle interior glow */}
          <div
            aria-hidden
            className='pointer-events-none absolute -top-24 left-1/2 -z-10 h-64 w-96 -translate-x-1/2 rounded-full opacity-30 blur-[90px] dark:opacity-20'
            style={{
              background: 'radial-gradient(circle, rgba(99, 102, 241, 0.6) 0%, transparent 70%)',
            }}
          />

          <div className='inline-flex items-center gap-2 rounded-full border border-primary/25 bg-primary/[0.06] px-3.5 py-1 text-xs font-mono font-medium text-primary mb-6'>
            <Sparkles className='size-3.5' />
            Enterprise-Ready In Minutes
          </div>

          <h2 className='text-3xl md:text-5xl font-extrabold tracking-tight text-foreground leading-[1.15]'>
            {t('Ready to orchestrate your')}
            <br />
            <span className='bg-gradient-to-r from-blue-500 via-indigo-500 to-purple-600 bg-clip-text text-transparent dark:from-blue-400 dark:via-indigo-300 dark:to-purple-400'>
              {t('Enterprise AI Infrastructure?')}
            </span>
          </h2>

          <p className='mx-auto mt-6 max-w-xl text-base text-muted-foreground leading-relaxed'>
            {t('Deploy intelligent multi-model routing, manage enterprise credentials, and gain real-time visibility across all AI workloads.')}
          </p>

          <div className='mt-8 flex flex-wrap items-center justify-center gap-3.5'>
            <Button
              size='lg'
              className='group h-11 rounded-xl px-7 text-sm font-semibold shadow-md shadow-primary/20 hover:shadow-primary/35'
              render={<Link to='/sign-up' />}
            >
              {t('Get Started')}
              <ArrowRight className='ml-2 size-4 transition-transform duration-200 group-hover:translate-x-1' />
            </Button>
            <Button
              variant='outline'
              size='lg'
              className='h-11 rounded-xl border-border/60 bg-background/50 hover:bg-muted/50 px-6 text-sm font-medium backdrop-blur-md'
              render={<Link to='/pricing' />}
            >
              {t('View Pricing')}
            </Button>
          </div>
        </GlassCard>
      </div>
    </section>
  )
}

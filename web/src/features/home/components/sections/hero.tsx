/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { Link } from '@tanstack/react-router'
import { ArrowRight, BookOpen, Layers, ShieldCheck, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'
import { AmbientMesh } from '../ambient-mesh'
import { RoutingVisualizer } from '../routing-visualizer'

interface HeroProps {
  className?: string
  isAuthenticated?: boolean
}

export function Hero(props: HeroProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const docsUrl =
    (status?.docs_link as string | undefined) || ''

  const renderDocsButton = () => {
    if (!docsUrl) {
      return null
    }
    const isExternal = docsUrl.startsWith('http')
    const content = (
      <>
        <BookOpen className='size-4 text-muted-foreground transition-colors group-hover:text-foreground' />
        <span>{t('Docs')}</span>
      </>
    )

    if (isExternal) {
      return (
        <Button
          variant='outline'
          className='group border-border/60 bg-background/50 hover:bg-muted/50 inline-flex h-11 items-center gap-2 rounded-xl px-5 text-sm font-medium backdrop-blur-md'
          render={<a href={docsUrl} target='_blank' rel='noopener noreferrer' />}
        >
          {content}
        </Button>
      )
    }
    return (
      <Button
        variant='outline'
        className='group border-border/60 bg-background/50 hover:bg-muted/50 inline-flex h-11 items-center gap-2 rounded-xl px-5 text-sm font-medium backdrop-blur-md'
        render={<Link to={docsUrl} />}
      >
        {content}
      </Button>
    )
  }

  return (
    <section className='relative z-10 overflow-hidden px-6 pt-24 pb-16 md:pt-32 md:pb-24 lg:pt-36 lg:pb-28'>
      {/* Dynamic ambient mesh & subtle blueprint grid */}
      <AmbientMesh />

      <div className='mx-auto grid max-w-7xl grid-cols-1 items-center gap-12 lg:grid-cols-12 lg:gap-10'>
        {/* Left Column: Brand, Vision, Strategic CTAs */}
        <div className='flex flex-col items-start text-left lg:col-span-6'>
          {/* Enterprise Pill Badge */}
          <div
            className='landing-animate-fade-up mb-6 inline-flex items-center gap-2 rounded-full border border-primary/25 bg-primary/[0.06] px-3.5 py-1.5 text-xs font-medium text-primary shadow-xs backdrop-blur-md dark:border-primary/30 dark:bg-primary/[0.1]'
            style={{ animationDelay: '0ms' }}
          >
            <Sparkles className='size-3.5 text-primary' />
            <span className='font-mono tracking-tight'>
              {t('Enterprise Model Routing & Reasoning Fabric')}
            </span>
          </div>

          <h1
            className='landing-animate-fade-up text-[clamp(2.4rem,5vw,3.6rem)] leading-[1.12] font-extrabold tracking-tight text-foreground'
            style={{ animationDelay: '60ms' }}
          >
            <span>{t('Unified Model Routing,')}</span>
            <br />
            <span className='bg-gradient-to-r from-blue-500 via-indigo-500 to-purple-600 bg-clip-text text-transparent dark:from-blue-400 dark:via-indigo-300 dark:to-purple-400'>
              {t('Accelerating Next-Gen AI')}
            </span>
          </h1>

          <p
            className='landing-animate-fade-up mt-6 max-w-xl text-base leading-relaxed text-muted-foreground/90 opacity-0 md:text-[15.5px]'
            style={{ animationDelay: '120ms' }}
          >
            {t(
              'Sub-millisecond dynamic model dispatching, cross-cloud automatic failover, and deterministic tiered settlement. Delivering robust, enterprise-grade AI inference infrastructure at scale.'
            )}
          </p>

          <div
            className='landing-animate-fade-up mt-8 flex flex-wrap items-center gap-3.5 opacity-0'
            style={{ animationDelay: '180ms' }}
          >
            {props.isAuthenticated ? (
              <>
                <Button
                  size='lg'
                  className='group relative h-11 rounded-xl px-6 text-sm font-semibold shadow-md shadow-primary/20 transition-all hover:shadow-primary/35'
                  render={<Link to='/dashboard' />}
                >
                  {t('Go to Dashboard')}
                  <ArrowRight className='ml-2 size-4 transition-transform duration-200 group-hover:translate-x-1' />
                </Button>
                {renderDocsButton()}
              </>
            ) : (
              <>
                <Button
                  size='lg'
                  className='group relative h-11 rounded-xl px-6 text-sm font-semibold shadow-md shadow-primary/20 transition-all hover:shadow-primary/35'
                  render={<Link to='/sign-up' />}
                >
                  {t('Get Started')}
                  <ArrowRight className='ml-2 size-4 transition-transform duration-200 group-hover:translate-x-1' />
                </Button>
                <Button
                  variant='outline'
                  className='border-border/60 bg-background/50 hover:bg-muted/50 h-11 rounded-xl px-5 text-sm font-medium backdrop-blur-md'
                  render={<Link to='/pricing' />}
                >
                  {t('View Pricing')}
                </Button>
                {renderDocsButton()}
              </>
            )}
          </div>

          {/* Standards & Ecosystem Compatible Badges */}
          <div
            className='landing-animate-fade-up mt-10 w-full opacity-0'
            style={{ animationDelay: '240ms' }}
          >
            <div className='flex items-center gap-2 mb-3'>
              <Layers className='size-3.5 text-muted-foreground/70' />
              <span className='font-mono text-[11px] font-semibold tracking-wider text-muted-foreground/70 uppercase'>
                {t('Standard Protocols & Ecosystem Compatible')}
              </span>
            </div>
            <div className='flex flex-wrap items-center gap-2 font-mono text-xs text-muted-foreground'>
              {['OpenAI SDK', 'Anthropic Claude', 'Gemini Native', 'LangChain', 'LlamaIndex', 'Dify'].map((name) => (
                <span
                  key={name}
                  className='rounded-lg border border-border/50 bg-muted/20 px-2.5 py-1 text-[11.5px] transition-colors hover:border-border hover:bg-muted/40 hover:text-foreground'
                >
                  {name}
                </span>
              ))}
            </div>
          </div>
        </div>

        {/* Right Column: Routing Visualizer Console */}
        <div
          className='landing-animate-fade-up flex w-full justify-center opacity-0 lg:col-span-6'
          style={{ animationDelay: '140ms' }}
        >
          <RoutingVisualizer />
        </div>
      </div>
    </section>
  )
}

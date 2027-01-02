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
import { CherryStudio } from '@lobehub/icons'
import { Link } from '@tanstack/react-router'
import { ArrowRight, Ellipsis } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { DocsButton } from '../docs-button'
import { HeroVisual } from '../hero-visual'

const CAPABILITIES = [
  'Model Access',
  'Smart Routing',
  'Unified Billing',
  'Service Monitoring',
] as const

interface HeroProps {
  className?: string
  isAuthenticated?: boolean
}

export function Hero(props: HeroProps) {
  const { t } = useTranslation()

  return (
    <section className={cn('relative overflow-hidden', props.className)}>
      <div className='relative mx-auto w-full max-w-7xl px-6 pt-28 pb-14 md:pt-36 md:pb-16'>
        <div className='grid items-center gap-12 xl:grid-cols-[minmax(0,0.92fr)_minmax(0,1.08fr)] xl:gap-10'>
          {/* Asymmetric copy column */}
          <div className='max-w-2xl'>
            <p className='text-muted-foreground text-xs font-semibold tracking-[0.18em] uppercase'>
              {t('AI Application Infrastructure Foundation')}
            </p>

            <h1 className='mt-4 text-[2rem] leading-[1.15] font-bold tracking-tight sm:text-5xl sm:leading-[1.08] xl:text-[2.55rem]'>
              {t('Unified API Gateway for')}{' '}
              <span className='text-primary sm:block'>
                {t('Vast Range of AI Models')}
              </span>
            </h1>

            <p className='text-muted-foreground mt-6 max-w-xl text-base leading-relaxed md:text-lg'>
              {t(
                'Access a vast selection of models via a standard, unified API protocol. Power AI applications, manage digital assets, and connect the Future.'
              )}
            </p>

            <div className='mt-9 flex flex-wrap items-center gap-3'>
              {props.isAuthenticated ? (
                <Button
                  className='h-11 rounded-lg px-5 text-sm font-medium'
                  render={<Link to='/dashboard' />}
                >
                  {t('Go to Dashboard')}
                  <ArrowRight className='size-4' />
                </Button>
              ) : (
                <Button
                  className='h-11 rounded-lg px-5 text-sm font-medium'
                  render={<Link to='/sign-up' />}
                >
                  {t('Get Started')}
                  <ArrowRight className='size-4' />
                </Button>
              )}
              <Button
                variant='outline'
                className='h-11 rounded-lg px-5 text-sm font-medium'
                render={<Link to='/pricing' />}
              >
                {t('View Pricing')}
              </Button>
              <DocsButton />
            </div>

            {/* Supported applications */}
            <div className='text-muted-foreground mt-10 flex flex-wrap items-center gap-x-6 gap-y-2 text-xs'>
              <span className='font-medium'>{t('Supported Applications')}</span>
              <a
                href='https://cherry-ai.com'
                target='_blank'
                rel='noopener noreferrer'
                className='hover:text-foreground inline-flex items-center gap-1.5 text-sm transition-colors'
              >
                <CherryStudio.Color size={18} />
                <span>Cherry Studio</span>
              </a>
              <a
                href='https://ccswitch.io'
                target='_blank'
                rel='noopener noreferrer'
                className='hover:text-foreground inline-flex items-center gap-1.5 text-sm transition-colors'
              >
                <img
                  src='https://ccswitch.io/favicon.png'
                  alt=''
                  aria-hidden
                  className='size-4 rounded-sm object-contain'
                  onError={(e) => {
                    e.currentTarget.style.display = 'none'
                  }}
                />
                <span>CC Switch</span>
              </a>
              <span className='inline-flex items-center gap-1.5 text-sm'>
                <Ellipsis className='size-4' />
                <span>{t('More Apps')}</span>
              </span>
            </div>
          </div>

          {/* Model network */}
          <HeroVisual className='mx-auto w-full max-w-[600px] xl:mx-0 xl:justify-self-end' />
        </div>

        {/* Gateway capability strip */}
        <div className='border-border/60 mt-14 grid grid-cols-2 gap-x-6 gap-y-4 border-t pt-7 sm:grid-cols-4 md:mt-16'>
          {CAPABILITIES.map((capability) => (
            <span
              key={capability}
              className='text-foreground/90 text-center text-sm font-medium sm:text-base'
            >
              {t(capability)}
            </span>
          ))}
        </div>
      </div>
    </section>
  )
}

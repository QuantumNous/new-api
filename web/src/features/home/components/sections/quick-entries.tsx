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
import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { useStatus } from '@/hooks/use-status'
import { parseHeaderNavModulesFromStatus } from '@/lib/nav-modules'

import { isExternalDocsUrl, useDocsUrl } from '../../hooks/use-docs-url'

type InternalTarget = '/pricing' | '/rankings' | '/dashboard'

interface QuickEntry {
  key: string
  title: string
  caption: string
  to?: InternalTarget
  href?: string
  external?: boolean
}

export function QuickEntries() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const docsUrl = useDocsUrl()

  const modules = useMemo(
    () =>
      parseHeaderNavModulesFromStatus(status as Record<string, unknown> | null),
    [status]
  )

  const entries: QuickEntry[] = []
  if (modules.pricing.enabled) {
    entries.push({
      key: 'pricing',
      title: t('Model Square'),
      caption: t('Browse models and compare pricing'),
      to: '/pricing',
    })
  }
  if (modules.rankings.enabled) {
    entries.push({
      key: 'rankings',
      title: t('Rankings'),
      caption: t('See what models and providers are trending'),
      to: '/rankings',
    })
  }
  if (modules.console !== false) {
    entries.push({
      key: 'console',
      title: t('Console'),
      caption: t('Manage channels, tokens and usage in the console'),
      to: '/dashboard',
    })
  }
  if (modules.docs !== false) {
    entries.push({
      key: 'docs',
      title: t('Docs'),
      caption: t('Read deployment, configuration and API guides'),
      href: docsUrl,
      external: isExternalDocsUrl(docsUrl),
    })
  }

  if (entries.length === 0) return null

  return (
    <section className='border-border/70 bg-muted/30 border-y'>
      <div className='divide-border/70 mx-auto grid w-full max-w-7xl grid-cols-1 divide-y px-6 sm:grid-cols-2 sm:divide-y-0 lg:grid-cols-4 lg:divide-x'>
        {entries.map((entry) => {
          const content = (
            <>
              <span className='flex items-center gap-1.5 text-sm font-semibold'>
                {entry.title}
                <ArrowRight className='text-muted-foreground size-3.5 transition-transform duration-200 group-hover:translate-x-0.5' />
              </span>
              <span className='text-muted-foreground mt-1 block text-xs leading-relaxed'>
                {entry.caption}
              </span>
            </>
          )
          const itemClass =
            'group block py-5 sm:px-4 lg:px-6 lg:first:pl-0 lg:last:pr-0'

          if (entry.to) {
            return (
              <Link key={entry.key} to={entry.to} className={itemClass}>
                {content}
              </Link>
            )
          }

          return (
            <a
              key={entry.key}
              href={entry.href}
              target={entry.external ? '_blank' : undefined}
              rel={entry.external ? 'noopener noreferrer' : undefined}
              className={itemClass}
            >
              {content}
            </a>
          )
        })}
      </div>
    </section>
  )
}

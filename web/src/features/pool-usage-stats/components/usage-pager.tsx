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

import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn, getPageNumbers } from '@/lib/utils'

/**
 * Pager of the stats table: a fixed page size (DataTablePagination needs a
 * TanStack table and offers a page size choice this list does not have).
 */
export function UsagePager(props: {
  page: number
  pageCount: number
  total: number
  pageSize: number
  onPageChange: (page: number) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const pages = getPageNumbers(props.page, props.pageCount)
  return (
    <nav
      aria-label={t('Page')}
      className='text-muted-foreground flex flex-wrap items-center justify-end gap-1.5 text-xs'
    >
      <span>
        {t('{{n}} rows in total', { n: formatNumber(props.total, locale) })}
      </span>
      <span aria-hidden='true'>·</span>
      <span>{t('{{n}} rows per page', { n: props.pageSize })}</span>
      <Button
        variant='outline'
        size='icon-sm'
        className='rounded-full'
        aria-label={t('Go to previous page')}
        disabled={props.page <= 1}
        onClick={() => props.onPageChange(props.page - 1)}
      >
        ‹
      </Button>
      {pages.map((page, index) =>
        page === '...' ? (
          <span key={`gap-${pages[index - 1]}`} aria-hidden='true'>
            …
          </span>
        ) : (
          <Button
            key={page}
            variant={page === props.page ? 'default' : 'outline'}
            size='icon-sm'
            className={cn(
              'rounded-full',
              page === props.page && 'font-semibold'
            )}
            aria-label={t('Go to page {{page}}', { page })}
            aria-current={page === props.page ? 'page' : undefined}
            onClick={() => props.onPageChange(Number(page))}
          >
            {page}
          </Button>
        )
      )}
      <Button
        variant='outline'
        size='icon-sm'
        className='rounded-full'
        aria-label={t('Go to next page')}
        disabled={props.page >= props.pageCount}
        onClick={() => props.onPageChange(props.page + 1)}
      >
        ›
      </Button>
    </nav>
  )
}

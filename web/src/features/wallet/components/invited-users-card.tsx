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
import { UserMultiple02Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'
import {
  Pagination,
  PaginationContent,
  PaginationItem,
  PaginationNext,
  PaginationPrevious,
} from '@/components/ui/pagination'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatQuota, formatTimestamp } from '@/lib/format'

import { getInvitedUsers } from '../api'

const PAGE_SIZE = 10

export function InvitedUsersCard() {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const query = useQuery({
    queryKey: ['invited-users', page],
    queryFn: () => getInvitedUsers(page, PAGE_SIZE),
    placeholderData: (previous) => previous,
    staleTime: 30_000,
  })
  const data = query.data?.data
  const records = data?.items ?? []
  const total = data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <Card data-card-hover='false' className='py-0'>
      <CardHeader className='flex-row items-center justify-between gap-4 px-4 py-3 sm:px-5'>
        <CardTitle className='flex items-center gap-2 text-sm'>
          <HugeiconsIcon icon={UserMultiple02Icon} strokeWidth={2} />
          {t('Invited Users')}
        </CardTitle>
        {total > 0 ? (
          <span className='text-muted-foreground text-xs tabular-nums'>
            {total}
          </span>
        ) : null}
      </CardHeader>
      <CardContent className='border-t p-0'>
        {query.isLoading ? (
          <div className='flex flex-col gap-3 p-4 sm:p-5'>
            {Array.from({ length: 4 }).map((_, index) => (
              <Skeleton key={index} className='h-11 w-full' />
            ))}
          </div>
        ) : query.isError ? (
          <Empty className='min-h-44 rounded-none border-0'>
            <EmptyHeader>
              <EmptyTitle>{t('Failed to load users')}</EmptyTitle>
            </EmptyHeader>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => query.refetch()}
            >
              {t('Retry')}
            </Button>
          </Empty>
        ) : records.length === 0 ? (
          <Empty className='min-h-44 rounded-none border-0'>
            <EmptyHeader>
              <EmptyMedia variant='icon'>
                <HugeiconsIcon icon={UserMultiple02Icon} strokeWidth={2} />
              </EmptyMedia>
              <EmptyTitle>{t('No invited users yet')}</EmptyTitle>
              <EmptyDescription>
                {t('Your invited users will appear here.')}
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <>
            <Table className='min-w-[640px]'>
              <TableHeader>
                <TableRow className='bg-muted/30 hover:bg-muted/30'>
                  <TableHead className='h-10 px-4 text-xs sm:px-5'>
                    {t('Email')}
                  </TableHead>
                  <TableHead className='h-10 text-xs'>
                    {t('Username')}
                  </TableHead>
                  <TableHead className='h-10 text-right text-xs'>
                    {t('Referral Rebate')}
                  </TableHead>
                  <TableHead className='h-10 px-4 text-xs sm:px-5'>
                    {t('Registration Time')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {records.map((record) => (
                  <TableRow key={record.id}>
                    <TableCell className='px-4 font-mono text-xs sm:px-5'>
                      {record.email || '-'}
                    </TableCell>
                    <TableCell className='max-w-[220px] truncate'>
                      {record.username || '-'}
                    </TableCell>
                    <TableCell className='text-right font-medium tabular-nums'>
                      {formatQuota(record.reward_quota)}
                    </TableCell>
                    <TableCell className='text-muted-foreground px-4 text-xs whitespace-nowrap sm:px-5'>
                      {formatTimestamp(record.created_at)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            {totalPages > 1 ? (
              <div className='border-t px-4 py-2 sm:px-5'>
                <Pagination>
                  <PaginationContent>
                    <PaginationItem>
                      <PaginationPrevious
                        href='#invited-users'
                        text={t('Previous')}
                        onClick={(event) => {
                          event.preventDefault()
                          setPage((current) => Math.max(1, current - 1))
                        }}
                        aria-disabled={page === 1}
                      />
                    </PaginationItem>
                    <PaginationItem>
                      <span className='text-muted-foreground px-2 text-xs tabular-nums'>
                        {t('Page {{current}} of {{total}}', {
                          current: page,
                          total: totalPages,
                        })}
                      </span>
                    </PaginationItem>
                    <PaginationItem>
                      <PaginationNext
                        href='#invited-users'
                        text={t('Next')}
                        onClick={(event) => {
                          event.preventDefault()
                          setPage((current) =>
                            Math.min(totalPages, current + 1)
                          )
                        }}
                        aria-disabled={page === totalPages}
                      />
                    </PaginationItem>
                  </PaginationContent>
                </Pagination>
              </div>
            ) : null}
          </>
        )}
      </CardContent>
    </Card>
  )
}

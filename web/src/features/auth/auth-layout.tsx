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
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { useSystemConfig } from '@/hooks/use-system-config'

import { AuthBackdrop } from './components/auth-backdrop'

type AuthLayoutProps = {
  children: React.ReactNode
}

export function AuthLayout({ children }: AuthLayoutProps) {
  const { t } = useTranslation()
  const { systemName, logo, loading } = useSystemConfig()

  return (
    <div className='relative isolate grid min-h-svh max-w-none overflow-hidden'>
      <AuthBackdrop />

      <Link
        to='/'
        className='absolute top-4 left-4 z-10 flex items-center gap-2 transition-opacity hover:opacity-80 sm:top-8 sm:left-8'
      >
        <div className='relative h-8 w-8'>
          {loading ? (
            <Skeleton className='absolute inset-0 rounded-lg' />
          ) : (
            <img
              src={logo}
              alt={t('Logo')}
              className='h-8 w-8 rounded-lg object-cover'
            />
          )}
        </div>
        {loading ? (
          <Skeleton className='h-6 w-24' />
        ) : (
          <h1 className='text-lg font-semibold tracking-tight'>{systemName}</h1>
        )}
      </Link>

      <div className='relative flex w-full items-center justify-center px-4 py-20 sm:py-24'>
        <div className='w-full max-w-[440px]'>
          <div className='border-border/70 bg-card/75 rounded-2xl border p-6 shadow-[0_24px_70px_-30px_rgba(2,6,23,0.45)] backdrop-blur-xl sm:p-8 dark:border-white/10 dark:bg-white/[0.045] dark:shadow-[0_30px_80px_-30px_rgba(0,0,0,0.85)]'>
            {children}
          </div>
        </div>
      </div>
    </div>
  )
}

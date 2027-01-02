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
import { BookOpen } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { isExternalDocsUrl, useDocsUrl } from '../hooks/use-docs-url'

interface DocsButtonProps {
  className?: string
}

export function DocsButton(props: DocsButtonProps) {
  const { t } = useTranslation()
  const docsUrl = useDocsUrl()
  const isExternal = isExternalDocsUrl(docsUrl)

  return (
    <Button
      variant='outline'
      className={cn(
        'h-11 rounded-lg px-5 text-sm font-medium',
        props.className
      )}
      render={
        isExternal ? (
          <a href={docsUrl} target='_blank' rel='noopener noreferrer' />
        ) : (
          <Link to={docsUrl} />
        )
      }
    >
      <BookOpen className='size-4' />
      <span>{t('Docs')}</span>
    </Button>
  )
}

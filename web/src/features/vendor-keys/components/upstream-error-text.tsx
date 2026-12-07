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
import { CopyButton } from '@/components/copy-button'
import { cn } from '@/lib/utils'

import { formatUpstreamErrorMessage } from '../lib/upstream-error'

/**
 * An error message exactly as the upstream (or the service layer) wrote it:
 * monospace, wrapped, JSON indented, with a copy button that copies the text
 * as stored.
 */
export function UpstreamErrorText(props: {
  message: string
  className?: string
}) {
  return (
    <div
      className={cn(
        'bg-muted/40 relative min-w-0 rounded-md border p-2 pr-8',
        props.className
      )}
    >
      <CopyButton
        value={props.message}
        className='absolute top-1 right-1 size-6'
        iconClassName='size-3'
      />
      <pre
        className='max-h-64 overflow-auto font-mono text-xs leading-relaxed break-all whitespace-pre-wrap'
        data-testid='upstream-error-text'
      >
        {formatUpstreamErrorMessage(props.message)}
      </pre>
    </div>
  )
}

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
import {
  Activity,
  BookOpen,
  Cloud,
  Database,
  Globe,
  LineChart,
  Link,
  PanelsTopLeft,
  Server,
  ShoppingBag,
  Terminal,
  Users,
  type LucideIcon,
} from 'lucide-react'

import type { CustomPageIcon } from '@/lib/custom-pages'

export const CUSTOM_PAGE_ICON_OPTIONS: ReadonlyArray<{
  value: CustomPageIcon
  label: string
  Icon: LucideIcon
}> = [
  { value: 'pages', label: 'Pages', Icon: PanelsTopLeft },
  { value: 'link', label: 'Link', Icon: Link },
  { value: 'globe', label: 'Globe', Icon: Globe },
  { value: 'book', label: 'Book', Icon: BookOpen },
  { value: 'chart', label: 'Chart', Icon: LineChart },
  { value: 'server', label: 'Server', Icon: Server },
  { value: 'terminal', label: 'Terminal', Icon: Terminal },
  { value: 'cloud', label: 'Cloud', Icon: Cloud },
  { value: 'database', label: 'Database', Icon: Database },
  { value: 'activity', label: 'Activity', Icon: Activity },
  { value: 'users', label: 'Users', Icon: Users },
  { value: 'shopping', label: 'Shopping', Icon: ShoppingBag },
]

export function customPageIcon(value?: string): LucideIcon {
  return (
    CUSTOM_PAGE_ICON_OPTIONS.find((option) => option.value === value)?.Icon ??
    PanelsTopLeft
  )
}

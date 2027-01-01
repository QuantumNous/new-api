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
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'

import { SectionPageLayout } from '../section-page-layout'

afterEach(cleanup)

test.each([
  { wrapActions: false, stackActionsOnMobile: false },
  { wrapActions: true, stackActionsOnMobile: false },
  { wrapActions: false, stackActionsOnMobile: true },
  { wrapActions: true, stackActionsOnMobile: true },
])(
  'the header respects wrapping=$wrapActions and mobile stacking=$stackActionsOnMobile',
  (options) => {
    render(
      <SectionPageLayout {...options}>
        <SectionPageLayout.Title>Channels</SectionPageLayout.Title>
        <SectionPageLayout.Actions>Create channel</SectionPageLayout.Actions>
      </SectionPageLayout>
    )

    const title = screen.getByRole('heading', {
      name: 'Channels',
    }).parentElement
    expect(title).toHaveClass(options.wrapActions ? 'flex-auto' : 'flex-1')
    if (options.stackActionsOnMobile) {
      expect(title).toHaveClass('max-sm:basis-full')
    } else {
      expect(title).not.toHaveClass('max-sm:basis-full')
    }
  }
)

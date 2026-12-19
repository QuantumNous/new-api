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
  getCoreRowModel,
  getFilteredRowModel,
  useReactTable,
  type ColumnDef,
  type ColumnFiltersState,
} from '@tanstack/react-table'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it } from 'vitest'

import { DataTableFacetedFilter } from '../faceted-filter'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})

type Row = { name: string }

const columns: ColumnDef<Row>[] = [
  {
    id: 'name',
    accessorKey: 'name',
    filterFn: (row, id, value: string[]) => value.includes(row.getValue(id)),
  },
]

function FacetedFilterHarness() {
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([
    { id: 'name', value: ['alice'] },
  ])
  const table = useReactTable({
    columns,
    data: [{ name: 'alice' }, { name: 'bob' }],
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    state: { columnFilters },
    onColumnFiltersChange: setColumnFilters,
  })

  return (
    <DataTableFacetedFilter
      column={table.getColumn('name')}
      title='Owner'
      options={[
        { label: 'Alice', value: 'alice' },
        { label: 'Bob', value: 'bob' },
      ]}
      singleSelect
    />
  )
}

describe('DataTableFacetedFilter', () => {
  it('keeps the clear action inside the option list and clears the selection with the keyboard', async () => {
    const user = userEvent.setup()
    render(
      <I18nextProvider i18n={i18n}>
        <FacetedFilterHarness />
      </I18nextProvider>
    )

    await user.click(screen.getByRole('button', { name: /Owner/ }))
    const clearAction = await screen.findByText('Clear filters')
    const optionList = document.querySelector('[data-slot="command-list"]')
    expect(optionList).not.toBeNull()
    expect(optionList?.contains(clearAction)).toBe(true)
    expect(
      clearAction.closest('[data-slot="faceted-filter-clear"]')
    ).toHaveClass('sticky', 'bottom-0')

    await user.click(await screen.findByPlaceholderText('Owner'))
    await user.keyboard('{End}{Enter}')
    await waitFor(() =>
      expect(screen.queryByText('Clear filters')).not.toBeInTheDocument()
    )
  })
})

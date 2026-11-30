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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'

import type { TaskLog } from '../../types'
import { useTaskLogsColumns } from '../columns/task-logs-columns'
import { UsageLogsProvider } from '../usage-logs-provider'

function taskLog(overrides: Partial<TaskLog> = {}): TaskLog {
  return {
    id: 1,
    user_id: 7,
    platform: 'kling',
    task_id: 'task-public',
    action: 'text_to_video',
    channel_id: 3,
    group: 'default',
    quota: 100,
    submit_time: 100,
    start_time: 160,
    finish_time: 200,
    status: 'SUCCESS',
    ...overrides,
  }
}

function ColumnsFixture(props: { isAdmin: boolean; log: TaskLog }) {
  const columns = useTaskLogsColumns(props.isAdmin, false)
  const table = useReactTable({
    data: [props.log],
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <table>
      <thead>
        {table.getHeaderGroups().map((group) => (
          <tr key={group.id}>
            {group.headers.map((header) => (
              <th key={header.id}>
                {flexRender(
                  header.column.columnDef.header,
                  header.getContext()
                )}
              </th>
            ))}
          </tr>
        ))}
      </thead>
      <tbody>
        {table.getRowModel().rows.map((row) => (
          <tr key={row.id}>
            {row.getVisibleCells().map((cell) => (
              <td key={cell.id} data-columnid={cell.column.id}>
                {flexRender(cell.column.columnDef.cell, cell.getContext())}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function renderColumns(isAdmin: boolean, log: TaskLog) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <UsageLogsProvider>
        <ColumnsFixture isAdmin={isAdmin} log={log} />
      </UsageLogsProvider>
    </QueryClientProvider>
  )
}

function headerLabels(): string[] {
  return screen
    .getAllByRole('columnheader')
    .map((header) => header.textContent ?? '')
}

function cellText(columnId: string): string | null {
  const cell = document.querySelector(`td[data-columnid="${columnId}"]`)
  return cell ? cell.textContent?.trim() ?? null : null
}

describe('task log duration columns', () => {
  test('admins see queue and generation durations before the total duration and no artifacts column', () => {
    renderColumns(true, taskLog())

    const headers = headerLabels()
    const queueIndex = headers.indexOf('Queue Duration')
    const generationIndex = headers.indexOf('Generation Duration')
    const durationIndex = headers.indexOf('Duration')

    expect(queueIndex).toBeGreaterThanOrEqual(0)
    expect(generationIndex).toBeGreaterThan(queueIndex)
    expect(durationIndex).toBeGreaterThan(generationIndex)
    expect(headers).not.toContain('Artifacts')
  })

  test('regular users keep the artifacts column and see no duration breakdown', () => {
    renderColumns(false, taskLog({ status: 'IN_PROGRESS' }))

    const headers = headerLabels()
    expect(headers).toContain('Artifacts')
    expect(headers).not.toContain('Queue Duration')
    expect(headers).not.toContain('Generation Duration')
  })

  test('queue duration is start_time minus submit_time and generation duration is finish_time minus start_time', () => {
    renderColumns(true, taskLog())

    expect(cellText('queue_duration')).toBe('60.0s')
    expect(cellText('generation_duration')).toBe('40.0s')
    expect(cellText('duration')).toBe('100.0s')
  })

  test('queue and generation durations fall back to a dash while the task has no start or finish time', () => {
    renderColumns(true, taskLog({ start_time: undefined, finish_time: undefined }))

    expect(cellText('queue_duration')).toBe('-')
    expect(cellText('generation_duration')).toBe('-')
  })
})

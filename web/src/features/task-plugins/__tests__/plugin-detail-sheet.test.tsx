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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { Toaster } from 'sonner'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { PluginDetailSheet } from '../components/plugin-detail-sheet'
import type {
  TaskPluginDetail,
  TaskPluginListItem,
  TaskPluginMeta,
  TaskPluginParts,
  TaskPluginRecord,
} from '../types'

const queryClients: QueryClient[] = []

function makeItem(): TaskPluginListItem {
  return {
    meta: {
      apiVersion: 1,
      key: 'kling',
      name: 'Kling',
      version: '1.2.3',
      author: { name: 'acme' },
      models: ['kling-v1'],
      fetchMode: 'per_task',
    },
    source: 'factory',
    enabled: true,
    active: true,
    source_hash: '',
    remark: '',
    runtime_status: 'registered',
    channel_count: 0,
    in_flight_count: 0,
  }
}

function renderSheet(
  metaOverrides: Partial<TaskPluginMeta>,
  skippedRoutes?: string[],
  parts?: TaskPluginParts & Pick<TaskPluginDetail, 'transform_hooks'>
) {
  const item = makeItem()
  const detail: TaskPluginDetail = {
    ...parts,
    meta: { ...item.meta, ...metaOverrides },
    source: '',
    layer: 'factory',
    skipped_routes: skippedRoutes,
  }
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
    },
  })
  queryClient.setQueryData(['task-plugin', item.meta.key], detail)
  queryClient.setQueryData(['task-plugin-versions', item.meta.key], [])
  queryClients.push(queryClient)
  const view = render(
    <QueryClientProvider client={queryClient}>
      <PluginDetailSheet plugin={item} onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
  return { ...view, queryClient, item, detail }
}

/**
 * The endpoint row that renders `path`, i.e. the list item holding both the
 * method badge and the path. Annotations such as the supported request forms
 * belong to a specific endpoint, so ownership is asserted through this row
 * rather than through document-wide presence.
 */
function endpointRow(path: string): HTMLElement {
  const row = screen.getByText(path).closest('li')
  if (!row) throw new Error(`no endpoint row for ${path}`)
  return row
}

afterEach(() => {
  for (const queryClient of queryClients) queryClient.clear()
  queryClients.length = 0
})

describe('PluginDetailSheet metadata fields', () => {
  test('given a plugin whose manifest cannot declare actions, no actions row is rendered in the metadata card', async () => {
    renderSheet({ protocols: ['openai_video'] })

    // 'Actions' remains a column header in the version-history table, so the
    // removed metadata row is asserted through the metadata card's own list.
    const region = await screen.findByRole('region', {
      name: 'Plugin metadata',
    })
    const metadataList = region.querySelector('dl')
    expect(metadataList).not.toBeNull()
    expect(metadataList?.textContent).not.toContain('Actions')
  })

  test('given a plugin with several models, the models value renders as one wrapping list', async () => {
    renderSheet({ models: ['kling-v1', 'kling-v1-6', 'kling-v2-master'] })

    const models = await screen.findByRole('region', { name: 'Models' })
    for (const name of ['kling-v1', 'kling-v1-6', 'kling-v2-master']) {
      expect(within(models).getByText(name)).toBeVisible()
    }
  })
})

describe('PluginDetailSheet host protocol endpoints', () => {
  test('given an openai_responses claim, both the create and the retrieve endpoint are listed', async () => {
    renderSheet({
      protocols: [{ name: 'openai_responses', supports: ['stream'] }],
    })

    expect(await screen.findByText('/v1/responses')).toBeInTheDocument()
    expect(screen.getByText('/v1/responses/{response_id}')).toBeInTheDocument()
    expect(endpointRow('/v1/responses').textContent).toContain('POST')
    expect(endpointRow('/v1/responses/{response_id}').textContent).toContain(
      'GET'
    )
  })

  test('given an object claim with all supports, the three mode chips sit on the create row', async () => {
    renderSheet({
      protocols: [
        {
          name: 'openai_responses',
          supports: ['stream', 'sync', 'background'],
        },
      ],
    })

    await screen.findByText('/v1/responses')

    const createRow = endpointRow('/v1/responses')
    expect(createRow).toContainElement(screen.getByText('stream'))
    expect(createRow).toContainElement(screen.getByText('sync'))
    expect(createRow).toContainElement(screen.getByText('background'))
  })

  test('given an object claim with all supports, the retrieve row carries no mode chips', async () => {
    renderSheet({
      protocols: [
        {
          name: 'openai_responses',
          supports: ['stream', 'sync', 'background'],
        },
      ],
    })

    await screen.findByText('/v1/responses/{response_id}')

    const retrieveRow = endpointRow('/v1/responses/{response_id}')
    expect(retrieveRow.textContent).not.toContain('stream')
    expect(retrieveRow.textContent).not.toContain('sync')
    expect(retrieveRow.textContent).not.toContain('background')
  })

  test('given an object claim supporting only stream, the other mode chips are absent', async () => {
    renderSheet({
      protocols: [{ name: 'openai_responses', supports: ['stream'] }],
    })

    expect(await screen.findByText('stream')).toBeInTheDocument()
    expect(screen.queryByText('sync')).toBeNull()
    expect(screen.queryByText('background')).toBeNull()
  })

  test('given a string claim, its three endpoints render without any mode chip', async () => {
    renderSheet({ protocols: ['openai_video'] })

    expect(await screen.findByText('/v1/videos')).toBeInTheDocument()
    expect(screen.getByText('/v1/videos/{task_id}')).toBeInTheDocument()
    expect(screen.getByText('/v1/videos/{task_id}/content')).toBeInTheDocument()
    expect(screen.queryByText('stream')).toBeNull()
    expect(screen.queryByText('sync')).toBeNull()
    expect(screen.queryByText('background')).toBeNull()
  })

  test('given an openai_image string claim, both synchronous image endpoints render as submit rows without mode chips', async () => {
    renderSheet({ protocols: ['openai_image'] })

    expect(
      await screen.findByText('/v1/images/generations')
    ).toBeInTheDocument()
    expect(screen.getByText('/v1/images/edits')).toBeInTheDocument()
    expect(endpointRow('/v1/images/generations').textContent).toContain('POST')
    expect(endpointRow('/v1/images/edits').textContent).toContain('POST')
    expect(screen.queryByText('Retrieve result')).toBeNull()
    expect(screen.queryByText('stream')).toBeNull()
    expect(screen.queryByText('sync')).toBeNull()
    expect(screen.queryByText('background')).toBeNull()
  })

  test('given a claim narrowing the protocol to a model subset, the subset is marked without printing the model list', async () => {
    renderSheet({
      models: ['kling-v1', 'kling-v2-master'],
      protocols: [{ name: 'openai_video', models: ['kling-v1'] }],
    })

    const user = userEvent.setup()
    const hint = await screen.findByRole('button', { name: 'Model scope' })
    hint.focus()
    await user.keyboard('{Enter}')
    const scope = screen.getByRole('dialog', { name: 'Model scope' })
    expect(within(scope).getByText('kling-v1')).toBeVisible()
    expect(within(scope).queryByText('kling-v2-master')).toBeNull()
  })

  test('given a claim binding every model, no model scope marker is rendered', async () => {
    renderSheet({ protocols: ['openai_video'] })

    await screen.findByText('/v1/videos')
    expect(screen.queryByText('Model scope')).toBeNull()
  })
})

describe('PluginDetailSheet native routes', () => {
  const vendorAndLegacyRoutes: TaskPluginMeta['routes'] = [
    {
      method: 'POST',
      path: '/v1/videos/text2video',
      type: 'submit',
      models: ['kling-v1'],
    },
    { method: 'GET', path: '/v1/videos/text2video/:task_id', type: 'query' },
    { method: 'POST', path: '/kling/v1/jobs', type: 'submit' },
    { method: 'GET', path: '/kl/v1/jobs/:task_id', type: 'query' },
  ]

  test('given routes only under the plugin key, each renders its method, path and type without an address toggle', async () => {
    renderSheet({
      routes: [
        {
          method: 'POST',
          path: '/kling/v1/videos/text2video',
          type: 'submit',
        },
        {
          method: 'GET',
          path: '/kling/v1/videos/text2video/:task_id',
          type: 'query',
        },
      ],
    })

    expect(
      await screen.findByText('Plugin-defined interfaces')
    ).toBeInTheDocument()
    const submitRow = endpointRow('/kling/v1/videos/text2video')
    expect(submitRow.textContent).toContain('POST')
    expect(submitRow).toHaveTextContent('Submit request')
    const queryRow = endpointRow('/kling/v1/videos/text2video/:task_id')
    expect(queryRow.textContent).toContain('GET')
    expect(queryRow).toHaveTextContent('Retrieve result')
    expect(screen.queryByRole('group', { name: 'Address format' })).toBeNull()
    expect(
      screen.queryByRole('button', { name: /Legacy addresses/ })
    ).toBeNull()
  })

  test('given vendor paths, each is listed once and the routes under the plugin key fold into collapsed legacy addresses', async () => {
    const user = userEvent.setup()
    renderSheet({ routes: vendorAndLegacyRoutes })

    expect(await screen.findByText('/v1/videos/text2video')).toBeVisible()
    expect(endpointRow('/v1/videos/text2video')).toHaveTextContent(
      'Submit request'
    )
    expect(
      within(endpointRow('/v1/videos/text2video')).getByRole('button', {
        name: 'Model scope',
      })
    ).toBeVisible()
    expect(endpointRow('/v1/videos/text2video/:task_id')).toHaveTextContent(
      'Retrieve result'
    )
    expect(screen.queryByText('/kling/v1/videos/text2video')).toBeNull()
    const legacy = screen.getByRole('button', {
      name: 'Legacy addresses (2)',
    })
    expect(legacy).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('/kling/v1/jobs')).toBeNull()

    legacy.focus()
    await user.keyboard('{Enter}')

    expect(legacy).toHaveAttribute('aria-expanded', 'true')
    expect(endpointRow('/kling/v1/jobs')).toHaveTextContent('Submit request')
    expect(endpointRow('/kl/v1/jobs/:task_id')).toHaveTextContent(
      'Retrieve result'
    )
  })

  test('given the /{key} form is chosen, every listed path and its copy value switch to the /{key} address while legacy addresses stay as declared', async () => {
    const user = userEvent.setup()
    const clipboard = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockResolvedValue()
    renderSheet({ routes: vendorAndLegacyRoutes })

    const forms = await screen.findByRole('group', { name: 'Address format' })
    const vendorForm = within(forms).getByRole('button', {
      name: 'Vendor path',
    })
    expect(vendorForm).toHaveAttribute('aria-pressed', 'true')
    await user.click(
      within(endpointRow('/v1/videos/text2video')).getByRole('button', {
        name: 'Copy endpoint path',
      })
    )
    expect(clipboard).toHaveBeenLastCalledWith('/v1/videos/text2video')

    const keyForm = within(forms).getByRole('button', { name: '/kling' })
    keyForm.focus()
    await user.keyboard('{Enter}')

    expect(keyForm).toHaveAttribute('aria-pressed', 'true')
    expect(vendorForm).toHaveAttribute('aria-pressed', 'false')
    expect(screen.queryByText('/v1/videos/text2video')).toBeNull()
    expect(
      endpointRow('/kling/v1/videos/text2video/:task_id')
    ).toHaveTextContent('Retrieve result')
    await user.click(
      within(endpointRow('/kling/v1/videos/text2video')).getByRole('button', {
        name: 'Copy endpoint path',
      })
    )
    expect(clipboard).toHaveBeenLastCalledWith('/kling/v1/videos/text2video')
    await user.click(
      screen.getByRole('button', { name: 'Legacy addresses (2)' })
    )
    expect(screen.getByText('/kling/v1/jobs')).toBeVisible()
    expect(screen.queryByText('/kling/kling/v1/jobs')).toBeNull()
    expect(screen.queryByText('/kling/kl/v1/jobs/:task_id')).toBeNull()
  })

  test('given a route served only at /{key}, its vendor path is greyed out with a note and its /{key} address is shown normally', async () => {
    const user = userEvent.setup()
    renderSheet({ routes: vendorAndLegacyRoutes }, [
      'POST /v1/videos/text2video',
    ])

    expect(await screen.findByText('/v1/videos/text2video')).toHaveClass(
      'text-muted-foreground'
    )
    expect(endpointRow('/v1/videos/text2video')).toHaveTextContent(
      'Only served at the /kling address'
    )
    expect(screen.getByText('/v1/videos/text2video/:task_id')).not.toHaveClass(
      'text-muted-foreground'
    )
    expect(endpointRow('/v1/videos/text2video/:task_id')).not.toHaveTextContent(
      'Only served'
    )

    await user.click(screen.getByRole('button', { name: '/kling' }))

    expect(screen.getByText('/kling/v1/videos/text2video')).not.toHaveClass(
      'text-muted-foreground'
    )
    expect(endpointRow('/kling/v1/videos/text2video')).not.toHaveTextContent(
      'Only served'
    )
  })

  test('given no protocols and no routes, the endpoint section falls back to a single placeholder', async () => {
    renderSheet({ protocols: [], routes: [] })

    expect(await screen.findByText('Endpoints')).toBeInTheDocument()
    expect(screen.queryByText('Plugin-defined interfaces')).toBeNull()
    expect(
      within(screen.getByRole('region', { name: 'Endpoints' })).getByText(
        'Not declared'
      )
    ).toBeVisible()
  })
})

test('shows the plugin sort priority and HTTPS website in details', async () => {
  renderSheet({ sortPriority: 42, website: 'https://example.com/plugin' })
  expect(await screen.findByText('Sort priority')).toBeInTheDocument()
  expect(screen.getByText('42')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Plugin website' })).toHaveAttribute(
    'href',
    'https://example.com/plugin'
  )
})

test('defaults to overview and switches tabs with the keyboard', async () => {
  const user = userEvent.setup()
  renderSheet({})
  const overview = screen.getByRole('tab', { name: 'Overview' })
  expect(overview).toHaveAttribute('aria-selected', 'true')
  await user.click(overview)
  await user.keyboard('{ArrowRight}')
  await waitFor(() =>
    expect(
      screen.getByRole('tab', { name: 'Billing parameters' })
    ).toHaveFocus()
  )
  await user.keyboard('{Enter}')
  expect(
    screen.getByRole('tab', { name: 'Billing parameters' })
  ).toHaveAttribute('aria-selected', 'true')
  await waitFor(() =>
    expect(screen.getByText('No billing parameters declared')).toBeVisible()
  )
  expect(screen.queryByRole('region', { name: 'Models' })).toBeNull()
  await user.click(screen.getByRole('tab', { name: 'Plugin source' }))
  await waitFor(() =>
    expect(screen.getByText('No source available')).toBeVisible()
  )
  await user.click(screen.getByRole('tab', { name: 'Version history' }))
  await waitFor(() =>
    expect(screen.getByText('No version history')).toBeVisible()
  )
})

test('copies model names with newlines and copies original URL, key and endpoint path', async () => {
  const user = userEvent.setup()
  const clipboard = vi
    .spyOn(navigator.clipboard, 'writeText')
    .mockResolvedValue()
  renderSheet({
    models: ['a', 'b'],
    baseUrl: 'http://localhost:3000',
    protocols: ['openai_video'],
  })
  await user.click(screen.getByRole('button', { name: 'Copy all models' }))
  expect(clipboard).toHaveBeenLastCalledWith('a\nb')
  await user.click(screen.getByRole('button', { name: 'Copy base URL' }))
  expect(clipboard).toHaveBeenLastCalledWith('http://localhost:3000')
  await user.click(screen.getByRole('button', { name: 'Copy plugin key' }))
  expect(clipboard).toHaveBeenLastCalledWith('kling')
  await user.click(
    within(endpointRow('/v1/videos/{task_id}')).getByRole('button', {
      name: 'Copy endpoint path',
    })
  )
  expect(clipboard).toHaveBeenLastCalledWith('/v1/videos/{task_id}')
})

test('mounts sandbox on first visit and preserves input when switching tabs', async () => {
  const createRange = document.createRange.bind(document)
  vi.spyOn(document, 'createRange').mockImplementation(() => {
    const range = createRange()
    Object.defineProperties(range, {
      getBoundingClientRect: { value: () => new DOMRect() },
      getClientRects: { value: () => Object.assign([], { item: () => null }) },
    })
    return range
  })
  const user = userEvent.setup()
  renderSheet({})
  expect(
    screen.queryByRole('textbox', { name: 'Arguments JSON', hidden: true })
  ).toBeNull()
  await user.click(screen.getByRole('tab', { name: 'Plugin sandbox' }))
  const editor = screen.getByRole('textbox', { name: 'Arguments JSON' })
  const editable = editor.querySelector<HTMLElement>('[contenteditable=true]')
  if (!editable) throw new Error('Missing editable sandbox input')
  act(() => editable.focus())
  await user.paste('42')
  expect(editor).toHaveTextContent('42')
  await user.click(screen.getByRole('tab', { name: 'Overview' }))
  expect(editor).not.toBeVisible()
  await user.click(screen.getByRole('tab', { name: 'Plugin sandbox' }))
  expect(
    screen.getByRole('textbox', { name: 'Arguments JSON' })
  ).toHaveTextContent('42')
})

test('closing and reopening resets navigation and restores focus to the opener', async () => {
  const user = userEvent.setup()
  const fixture = renderSheet({})
  fixture.unmount()
  function Harness() {
    const [open, setOpen] = useState(false)
    return (
      <>
        <button type='button' onClick={() => setOpen(true)}>
          Open plugin
        </button>
        <PluginDetailSheet
          plugin={open ? fixture.item : null}
          onOpenChange={setOpen}
        />
      </>
    )
  }
  render(
    <QueryClientProvider client={fixture.queryClient}>
      <Harness />
    </QueryClientProvider>
  )
  const opener = screen.getByRole('button', { name: 'Open plugin' })
  await user.click(opener)
  await user.click(screen.getByRole('tab', { name: 'Plugin source' }))
  await user.keyboard('{Escape}')
  expect(opener).toHaveFocus()
  await user.click(opener)
  expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
})

test('detail loading and failure show feedback and retry recovers the overview', async () => {
  const fixture = renderSheet({})
  fixture.unmount()
  fixture.queryClient.removeQueries({ queryKey: ['task-plugin', 'kling'] })
  let rejectRequest!: (reason: Error) => void
  const request = vi.spyOn(api, 'get').mockImplementationOnce(
    () =>
      new Promise((_resolve, reject) => {
        rejectRequest = reject
      })
  )
  render(
    <QueryClientProvider client={fixture.queryClient}>
      <PluginDetailSheet plugin={fixture.item} onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
  expect(screen.getByText('Loading...')).toBeVisible()
  await act(async () => rejectRequest(new Error('Detail unavailable')))
  await waitFor(() =>
    expect(screen.getByText('Detail unavailable')).toBeVisible()
  )
  request.mockResolvedValueOnce({
    data: { success: true, data: fixture.detail },
  })
  await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByRole('region', { name: 'Models' })).toBeVisible()
})

test('keeps header and navigation outside the scrolling content with long metadata', async () => {
  renderSheet({
    models: ['very-long-model-name-'.repeat(20)],
    routes: [
      { method: 'GET', path: '/very-long-path/'.repeat(20), type: 'query' },
    ],
  })
  const panel = screen.getByRole('tabpanel', { name: 'Overview' })
  expect(panel).toHaveClass('min-h-0', 'overflow-y-auto')
  expect(panel).not.toContainElement(screen.getByRole('tablist'))
  expect(panel).not.toContainElement(screen.getByRole('heading', { level: 2 }))
  expect(screen.getByText('very-long-model-name-'.repeat(20))).toHaveClass(
    'break-all',
    'h-auto'
  )
  expect(screen.getByText('/very-long-path/'.repeat(20))).toHaveClass(
    'break-all'
  )
})

test('activating a version lists the models it cannot charge', async () => {
  const user = userEvent.setup()
  const fixture = renderSheet({})
  const version = (number: string, active: boolean): TaskPluginRecord => ({
    id: active ? 2 : 1,
    key: 'kling',
    api_version: 1,
    version: number,
    source: '',
    source_hash: number,
    enabled: true,
    active,
    created_at: active ? 2 : 1,
    remark: '',
  })
  const versions = [version('1.2.3', true), version('1.0.0', false)]
  fixture.queryClient.setQueryData(['task-plugin-versions', 'kling'], versions)
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/versions') ? versions : fixture.detail,
    },
  }))
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        pricing_issues: [
          {
            model_name: 'kling-v1',
            plugin_key: 'kling',
            plugin_name: 'Kling',
            reason: 'unconfigured',
          },
        ],
      },
    },
  })
  render(<Toaster />)

  await user.click(screen.getByRole('tab', { name: 'Version history' }))
  const row = screen.getByRole('row', { name: /1\.0\.0/ })
  await user.click(
    within(row).getByRole('button', { name: 'Activate / Roll back' })
  )

  expect(post).toHaveBeenCalledWith(
    '/api/plugin/task/kling/activate',
    { version: '1.0.0' },
    expect.any(Object)
  )
  expect(await screen.findByText('Plugin version activated')).toBeVisible()
  expect(screen.getByText('kling-v1: No price set')).toBeVisible()
})

test('version loading and failure allow retry without hiding the overview', async () => {
  const user = userEvent.setup()
  const fixture = renderSheet({})
  fixture.unmount()
  fixture.queryClient.removeQueries({ queryKey: ['task-plugin-versions'] })
  let rejectRequest!: (reason: Error) => void
  const request = vi.spyOn(api, 'get').mockImplementationOnce(
    () =>
      new Promise((_resolve, reject) => {
        rejectRequest = reject
      })
  )
  render(
    <QueryClientProvider client={fixture.queryClient}>
      <PluginDetailSheet plugin={fixture.item} onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
  expect(screen.getByRole('region', { name: 'Models' })).toBeVisible()
  await user.click(screen.getByRole('tab', { name: 'Version history' }))
  expect(screen.getByText('Loading...')).toBeVisible()
  await act(async () => rejectRequest(new Error('Versions unavailable')))
  await waitFor(() =>
    expect(screen.getByText('Versions unavailable')).toBeVisible()
  )
  request.mockResolvedValueOnce({ data: { success: true, data: [] } })
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() =>
    expect(screen.getByText('No version history')).toBeVisible()
  )
})

test('switching plugins returns to overview and never carries the previous comparison', async () => {
  const user = userEvent.setup()
  const fixture = renderSheet({})
  const nextItem = {
    ...fixture.item,
    meta: { ...fixture.item.meta, key: 'next', name: 'Next plugin' },
  }
  fixture.queryClient.setQueryData(['task-plugin', 'next'], {
    ...fixture.detail,
    meta: nextItem.meta,
  })
  fixture.queryClient.setQueryData(['task-plugin-versions', 'next'], [])
  await user.click(screen.getByRole('tab', { name: 'Source diff' }))
  fixture.rerender(
    <QueryClientProvider client={fixture.queryClient}>
      <PluginDetailSheet plugin={nextItem} onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
  expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent(
    'Next plugin'
  )
})

test('comparison selection shows loading, retries failure, and resets after reopening', async () => {
  const user = userEvent.setup()
  const fixture = renderSheet({})
  await act(async () => {
    fixture.queryClient.setQueryData(
      ['task-plugin-versions', 'kling'],
      [
        { id: 1, version: '1.2.3', active: true },
        { id: 2, version: '1.0.0', active: false },
      ]
    )
  })
  let rejectRequest!: (reason: Error) => void
  const request = vi.spyOn(api, 'get').mockImplementationOnce(
    () =>
      new Promise((_resolve, reject) => {
        rejectRequest = reject
      })
  )
  await user.click(screen.getByRole('tab', { name: 'Source diff' }))
  const selector = screen.getByRole('combobox', {
    name: 'Select a version to compare',
  })
  expect(selector).toHaveValue('')
  await user.click(selector)
  await user.click(await screen.findByRole('option', { name: '1.0.0' }))
  expect(screen.getByText('Loading...')).toBeVisible()
  await act(async () => rejectRequest(new Error('Comparison unavailable')))
  await waitFor(() =>
    expect(screen.getByText('Comparison unavailable')).toBeVisible()
  )
  request.mockResolvedValueOnce({
    data: {
      success: true,
      data: { ...fixture.detail, source: 'previous source' },
    },
  })
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText(/previous source/)).toBeVisible()
  fixture.rerender(
    <QueryClientProvider client={fixture.queryClient}>
      <PluginDetailSheet plugin={null} onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
  fixture.rerender(
    <QueryClientProvider client={fixture.queryClient}>
      <PluginDetailSheet plugin={fixture.item} onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
  expect(screen.getByRole('tab', { name: 'Overview' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  await user.click(screen.getByRole('tab', { name: 'Source diff' }))
  expect(
    screen.getByRole('combobox', { name: 'Select a version to compare' })
  ).toHaveValue('')
  expect(screen.queryByText(/previous source/)).toBeNull()
})

test.each([true, false])(
  'shows model usage profiles and only displays defaults for ungrouped models (%s)',
  async (hasDefaultModel) => {
    const user = userEvent.setup()
    renderSheet({
      models: hasDefaultModel
        ? ['image', 'video', 'legacy']
        : ['image', 'video'],
      usageSchema: {
        fallback_units: { type: 'number', unit: 'count' },
      },
      usageProfiles: [
        {
          models: ['image'],
          schema: { image_count: { type: 'number', unit: 'count' } },
        },
        {
          models: ['video'],
          schema: {
            seconds: { type: 'number', unit: 'second' },
            resolution: { enum: ['720P', '1080P'] },
          },
        },
      ],
    })
    await user.click(screen.getByRole('tab', { name: 'Billing parameters' }))
    const image = within(screen.getByRole('region', { name: 'image' }))
    expect(image.getByText('image_count')).toBeVisible()
    expect(image.queryByText('seconds')).not.toBeInTheDocument()
    expect(image.queryByText('resolution')).not.toBeInTheDocument()
    const video = within(screen.getByRole('region', { name: 'video' }))
    expect(video.getByText('seconds')).toBeVisible()
    expect(video.getByText('resolution')).toBeVisible()
    expect(video.queryByText('image_count')).not.toBeInTheDocument()
    if (hasDefaultModel) {
      const defaults = within(screen.getByRole('region', { name: 'Default' }))
      expect(defaults.getByText('legacy')).toBeVisible()
      expect(defaults.getByText('fallback_units')).toBeVisible()
      expect(defaults.queryByText('image')).not.toBeInTheDocument()
    } else {
      expect(
        screen.queryByRole('region', { name: 'Default' })
      ).not.toBeInTheDocument()
      expect(screen.queryByText('fallback_units')).not.toBeInTheDocument()
    }
  }
)

test('keeps the billing parameter table for plugins without usage profiles', async () => {
  const user = userEvent.setup()
  renderSheet({
    usageSchema: { seconds: { type: 'number', unit: 'second' } },
  })
  await user.click(screen.getByRole('tab', { name: 'Billing parameters' }))
  expect(within(screen.getByRole('table')).getByText('seconds')).toBeVisible()
  expect(
    screen.queryByText('No billing parameters declared')
  ).not.toBeInTheDocument()
})

describe('PluginDetailSheet provider plugins', () => {
  const relay = [
    { incoming_path: '/v1/responses', upstream_path: '/backend-api/responses' },
    {
      incoming_path: '/v1/messages',
      upstream_path: '/v1/generate',
      converter: 'plugin',
      models: ['model-a'],
    },
    {
      incoming_path: '/v1/chat/completions',
      upstream_path: '/v1/responses',
      converter: 'openai_chat_completions_to_openai_responses',
    },
  ]
  const providerOnly: TaskPluginParts = {
    task: false,
    provider: true,
    login: true,
    refresh: true,
  }

  test('given a provider-only plugin, the billing and sandbox tabs are not offered', async () => {
    renderSheet({ relay }, undefined, providerOnly)

    expect(
      await screen.findByRole('region', { name: 'Forwarded routes' })
    ).toBeVisible()
    expect(screen.queryByRole('tab', { name: 'Billing parameters' })).toBeNull()
    expect(screen.queryByRole('tab', { name: 'Plugin sandbox' })).toBeNull()
    expect(screen.getByRole('tab', { name: 'Plugin source' })).toBeVisible()
  })

  test('given a provider-only plugin, the overview omits the fetch mode and the task endpoints', async () => {
    renderSheet({ relay }, undefined, providerOnly)

    const metadata = await screen.findByRole('region', {
      name: 'Plugin metadata',
    })
    expect(metadata.textContent).not.toContain('Fetch mode')
    expect(metadata.textContent).toContain('Plugin')
    expect(screen.queryByRole('region', { name: 'Endpoints' })).toBeNull()
  })

  test('a provider with native reads shows both sources without task controls', async () => {
    renderSheet(
      {
        relay,
        routes: [
          {
            method: 'GET',
            path: '/deployments',
            type: 'read',
            source: 'models',
          },
          { method: 'GET', path: '/voices', type: 'read', source: 'upstream' },
        ],
      },
      undefined,
      providerOnly
    )

    expect(await screen.findByText('/deployments')).toBeVisible()
    expect(endpointRow('/deployments')).toHaveTextContent(
      'List available models'
    )
    expect(endpointRow('/voices')).toHaveTextContent('Read upstream resource')
    expect(screen.queryByRole('tab', { name: 'Billing parameters' })).toBeNull()
  })

  test('given a provider plugin with login, the header carries the Channel and Account login tags', async () => {
    renderSheet({ relay }, undefined, providerOnly)

    expect(await screen.findByText('Channel')).toBeVisible()
    expect(screen.getByText('Account login')).toBeVisible()
  })

  test('given relay routes, each lists its client path, upstream path and conversion', async () => {
    renderSheet({ relay }, undefined, providerOnly)

    const routes = await screen.findByRole('region', {
      name: 'Forwarded routes',
    })
    const rows = within(routes).getAllByRole('listitem')
    expect(rows).toHaveLength(3)
    expect(rows[0]).toHaveTextContent('/v1/responses')
    expect(rows[0]).toHaveTextContent('/backend-api/responses')
    expect(rows[0]).toHaveTextContent('Native forwarding')
    expect(rows[1]).toHaveTextContent('Converted by the plugin')
    expect(rows[2]).toHaveTextContent('OpenAI Chat to OpenAI Responses')
  })

  test('given a plugin with both parts, the task tabs, endpoints and forwarded routes all render', async () => {
    renderSheet({ relay, protocols: ['openai_video'] }, undefined, {
      ...providerOnly,
      task: true,
    })

    expect(
      await screen.findByRole('region', { name: 'Forwarded routes' })
    ).toBeVisible()
    expect(screen.getByRole('region', { name: 'Endpoints' })).toBeVisible()
    expect(
      screen.getByRole('tab', { name: 'Billing parameters' })
    ).toBeVisible()
    expect(screen.getByRole('tab', { name: 'Plugin sandbox' })).toBeVisible()
  })

  test('given an older server without part flags, a task plugin keeps its tabs and has no part tags', async () => {
    renderSheet({})

    expect(
      await screen.findByRole('tab', { name: 'Billing parameters' })
    ).toBeVisible()
    expect(screen.getByRole('tab', { name: 'Plugin sandbox' })).toBeVisible()
    expect(screen.queryByText('Channel')).toBeNull()
    expect(screen.queryByText('Account login')).toBeNull()
    expect(
      screen.queryByRole('region', { name: 'Forwarded routes' })
    ).toBeNull()
  })
})

describe('PluginDetailSheet request processing part', () => {
  const transformOnly = {
    task: false,
    provider: false,
    transform: true,
    transform_hooks: ['ingress', 'egress'],
  }
  const configSchema = {
    type: 'object' as const,
    properties: {
      message: {
        type: 'string' as const,
        title: { en: 'Refusal message', zh: '拒绝提示' },
        description: { en: 'Shown to the client' },
        default: 'Blocked',
      },
      rules: { type: 'array' as const, title: 'Rules' },
    },
  }

  test('given a request processing only plugin, the overview lists its stages in plain words and its settings read-only', async () => {
    renderSheet({ models: null, configSchema }, undefined, transformOnly)

    const section = await screen.findByRole('region', {
      name: 'Request processing',
    })
    const stages = within(section).getAllByRole('listitem')
    expect(stages.map((stage) => stage.textContent)).toEqual([
      'Before the request is read',
      'Final check',
    ])
    const settings = within(section).getByRole('table', { name: 'Settings' })
    expect(settings).toHaveTextContent('Refusal message')
    expect(settings).toHaveTextContent('Shown to the client')
    expect(settings).toHaveTextContent('"Blocked"')
    expect(within(settings).queryByRole('textbox')).toBeNull()
  })

  test('given a request processing only plugin, the header tag shows and the task and channel details are hidden', async () => {
    renderSheet({ models: null, configSchema }, undefined, transformOnly)

    const metadata = await screen.findByRole('region', {
      name: 'Plugin metadata',
    })
    const tag = screen
      .getAllByText('Request processing')
      .find((element) => element.dataset.slot === 'badge')
    expect(tag).toBeVisible()
    expect(metadata.textContent).not.toContain('Channel types')
    expect(metadata.textContent).not.toContain('Default base URL')
    expect(screen.queryByRole('region', { name: 'Models' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Endpoints' })).toBeNull()
    expect(screen.queryByRole('tab', { name: 'Billing parameters' })).toBeNull()
    expect(screen.queryByRole('tab', { name: 'Plugin sandbox' })).toBeNull()
  })
})

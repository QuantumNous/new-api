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
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useForm } from 'react-hook-form'
import { I18nextProvider } from 'react-i18next'
import { Toaster } from 'sonner'
import { afterEach, expect, it, vi } from 'vitest'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
} from '@/components/ui/form'
import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'

import { ApiKeys } from '..'
import { ApiKeyShareUserCombobox } from '../components/api-key-share-user-combobox'
import { ApiKeysMutateDrawer } from '../components/api-keys-mutate-drawer'
import { ApiKeysProvider } from '../components/api-keys-provider'
import {
  getApiKeyFormDefaultValues,
  transformFormDataToPayload,
} from '../lib/api-key-form'
import { apiKeySchema, type SharedUser } from '../types'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
const clients: QueryClient[] = []
const consumer = { id: 3, username: 'consumer1', display_name: 'Consumer One' }
const sharedKey = {
  id: 7,
  name: 'team key',
  key: 'demo********1234',
  status: 1,
  remain_quota: 1000,
  used_quota: 0,
  unlimited_quota: false,
  expired_time: -1,
  created_time: 0,
  accessed_time: 0,
  group: 'default',
  model_limits_enabled: true,
  model_limits: 'gpt-4o',
  allow_ips: '10.0.0.1',
  shared: true,
  owner_username: 'owner1',
}

function newClient() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  return client
}

function PickerForm(props: { onChange: (value: SharedUser | null) => void }) {
  const form = useForm<{ shared_user: SharedUser | null }>({
    defaultValues: { shared_user: null },
  })
  return (
    <Form {...form}>
      <FormField
        control={form.control}
        name='shared_user'
        render={({ field }) => (
          <FormItem>
            <FormLabel>Shared user</FormLabel>
            <FormControl>
              <ApiKeyShareUserCombobox
                value={field.value}
                onValueChange={(value) => {
                  field.onChange(value)
                  props.onChange(value)
                }}
              />
            </FormControl>
            <FormDescription>Read-only access</FormDescription>
          </FormItem>
        )}
      />
    </Form>
  )
}

function renderPicker(client = newClient()) {
  const onChange = vi.fn()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <PickerForm onChange={onChange} />
        <Toaster />
      </QueryClientProvider>
    </I18nextProvider>
  )
  return onChange
}

async function renderKeysPage() {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const items = url.startsWith('/api/token/shared') ? [sharedKey] : []
    return { data: { success: true, data: { items, total: items.length } } }
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const keysRoute = createRoute({
    getParentRoute: () => auth,
    path: 'keys/',
    component: () => (
      <>
        <ApiKeys />
        <Toaster />
      </>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([keysRoute])]),
    history: createMemoryHistory({ initialEntries: ['/keys/'] }),
  })
  await router.load()
  const client = newClient()
  client.setQueryData(['status'], {})
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
}

afterEach(() => {
  cleanup()
  for (const client of clients.splice(0)) client.clear()
  localStorage.clear()
})

it('names and describes the shared-user picker from its form field', () => {
  renderPicker()
  const trigger = screen.getByRole('combobox', { name: 'Shared user' })
  expect(trigger).toHaveAccessibleDescription('Read-only access')
})

it('selects a searched user with the keyboard and clears the selection', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [consumer] },
  })
  const user = userEvent.setup()
  const onChange = renderPicker()

  await user.click(screen.getByRole('combobox'))
  await user.type(
    screen.getByPlaceholderText('Search by username or display name'),
    'cons'
  )
  await screen.findByRole('option', { name: /consumer1/ })
  await user.keyboard('{Enter}')
  expect(onChange).toHaveBeenLastCalledWith(consumer)

  await user.click(screen.getByRole('button', { name: 'Remove shared user' }))
  expect(onChange).toHaveBeenLastCalledWith(null)
})

it('reports a failed user search', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: false, message: 'search exploded' },
  })
  const user = userEvent.setup()
  const client = createAppQueryClient()
  clients.push(client)
  renderPicker(client)

  await user.click(screen.getByRole('combobox'))
  await user.type(
    screen.getByPlaceholderText('Search by username or display name'),
    'cons'
  )
  expect(await screen.findByText('search exploded')).toBeInTheDocument()
})

it('keeps the current consumer in the payload and sends 0 after removal', () => {
  const values = getApiKeyFormDefaultValues(false)
  expect(
    transformFormDataToPayload({ ...values, shared_user: consumer })
      .shared_user_id
  ).toBe(3)
  expect(
    transformFormDataToPayload({ ...values, shared_user: null }).shared_user_id
  ).toBe(0)
})

it('keeps both key lists inside the fixed-height page', async () => {
  await renderKeysPage()
  const panel = await screen.findByRole('tabpanel')
  expect(panel).toHaveClass('min-h-0', 'flex-1')
  expect(panel.parentElement).toHaveClass('flex', 'h-full', 'min-h-0')
})

it('shows a shared key with its restrictions and reveals it without management actions', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { key: 'full-key-for-test' } },
  })
  const user = userEvent.setup()
  await renderKeysPage()

  await user.click(await screen.findByRole('tab', { name: 'Shared with me' }))
  expect(await screen.findByText('team key')).toBeInTheDocument()
  expect(screen.getByText('owner1')).toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Models: 1 models' })
  ).toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'IP Restriction: 1 IP(s)' })
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /Edit|Delete|Disable/ })
  ).not.toBeInTheDocument()

  // The key must be able to shrink, or narrow cards clip the copy button.
  const keyText = screen.getByText('sk-demo********1234')
  expect(keyText.closest('button')?.parentElement?.parentElement).toHaveClass(
    '[&_button:first-child]:shrink'
  )
  await user.click(keyText)
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/token/shared/7/key')
  )
})

it('shows restrictions, expiry and copy on a narrow screen', async () => {
  const original = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...original(query),
    matches: query === '(max-width: 640px)',
  }))
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { key: 'full-key-for-test' } },
  })
  const user = userEvent.setup()
  await renderKeysPage()

  await user.click(await screen.findByRole('tab', { name: 'Shared with me' }))
  expect(await screen.findByText('team key')).toBeInTheDocument()
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  expect(screen.getByText('Expires')).toBeInTheDocument()
  expect(screen.getByText('Never')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Models: 1 models' }))
  expect(await screen.findByText('gpt-4o')).toBeInTheDocument()
  await user.keyboard('{Escape}')
  await user.click(
    screen.getByRole('button', { name: 'IP Restriction: 1 IP(s)' })
  )
  expect(await screen.findByText('10.0.0.1')).toBeInTheDocument()
  await user.keyboard('{Escape}')

  const copy = screen
    .getByText('sk-demo********1234')
    .closest('button')?.nextElementSibling
  await user.click(copy as HTMLElement)
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/token/shared/7/key')
  )
})

it('keeps the shared user when an unrelated field is edited', async () => {
  const stored = { ...sharedKey, shared: false, shared_user: consumer }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const responses: Record<string, unknown> = {
      '/api/token/7': stored,
      '/api/token/auto-groups': { groups: ['default'], max_count: 3 },
      '/api/user/self/groups': { default: { desc: 'Standard', ratio: 1 } },
    }
    return { data: { success: true, data: responses[url] ?? [] } }
  })
  const put = vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: true, data: stored },
  })
  const user = userEvent.setup()
  const client = newClient()
  client.setQueryData(['status'], {})
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <ApiKeysProvider>
          <ApiKeysMutateDrawer
            open
            onOpenChange={() => undefined}
            currentRow={apiKeySchema.parse(stored)}
          />
        </ApiKeysProvider>
      </QueryClientProvider>
    </I18nextProvider>
  )
  const name = await screen.findByDisplayValue('team key')

  await user.clear(name)
  await user.type(name, 'renamed key')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))

  await waitFor(() => expect(put).toHaveBeenCalled())
  expect(put.mock.calls[0]?.[1]).toMatchObject({
    name: 'renamed key',
    shared_user_id: 3,
  })
})

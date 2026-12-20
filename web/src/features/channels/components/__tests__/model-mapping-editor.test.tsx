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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'

import { ModelMappingEditor } from '../model-mapping-editor'

test('external mapping changes update the editor without emitting an edit', () => {
  const onChange = vi.fn()
  const view = render(
    <ModelMappingEditor value='{"client-a":"upstream-a"}' onChange={onChange} />
  )
  expect(screen.getByDisplayValue('client-a')).toBeVisible()
  expect(screen.getByDisplayValue('upstream-a')).toBeVisible()

  view.rerender(
    <ModelMappingEditor value='{"client-b":"upstream-b"}' onChange={onChange} />
  )
  expect(screen.getByDisplayValue('client-b')).toBeVisible()
  expect(screen.getByDisplayValue('upstream-b')).toBeVisible()
  expect(screen.queryByDisplayValue('client-a')).not.toBeInTheDocument()
  expect(onChange).not.toHaveBeenCalled()
})

test('language changes preserve draft mappings and explain the same direction in JSON mode', async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    fallbackLng: 'en',
    resources: { en, zh },
    keySeparator: false,
    interpolation: { escapeValue: false },
  })
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(
    <I18nextProvider i18n={i18n}>
      <ModelMappingEditor value='' onChange={onChange} />
    </I18nextProvider>
  )
  await user.click(screen.getByRole('button', { name: 'Add Mapping' }))
  await user.type(screen.getByPlaceholderText('gpt-3.5-turbo'), 'client-alias')
  await user.type(
    screen.getByPlaceholderText('gpt-3.5-turbo-0125'),
    'provider-model'
  )

  await act(() => i18n.changeLanguage('zh'))
  expect(screen.getByText('请求模型名称')).toBeVisible()
  expect(screen.getByText('上游模型名称')).toBeVisible()
  expect(screen.getByDisplayValue('client-alias')).toBeVisible()
  expect(screen.getByDisplayValue('provider-model')).toBeVisible()

  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  expect(
    screen.getByText(
      'JSON 的键是请求模型名称，值是上游模型名称或候选模型名称数组。'
    )
  ).toBeVisible()
  expect(screen.getByRole('textbox', { name: '模型映射' })).toHaveValue(
    '{\n  "client-alias": "provider-model"\n}'
  )
  expect(onChange).toHaveBeenLastCalledWith(
    '{\n  "client-alias": "provider-model"\n}'
  )
})

test('a new row focuses its request field and both fields offer searchable model options', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(
    <ModelMappingEditor
      value=''
      onChange={onChange}
      sourceModelOptions={['alpha-model', 'beta-model']}
      targetModelOptions={['upstream-a']}
    />
  )
  await user.click(screen.getByRole('button', { name: 'Add Mapping' }))
  const source = screen.getByRole('combobox', { name: 'Request Model Name' })
  expect(source).toHaveFocus()
  expect(source).toHaveAttribute('aria-expanded', 'true')
  await user.click(screen.getByRole('option', { name: 'alpha-model' }))
  expect(source).toHaveValue('alpha-model')
  expect(onChange).toHaveBeenLastCalledWith('{\n  "alpha-model": ""\n}')

  await user.click(
    screen.getByRole('combobox', { name: 'Upstream Model Name' })
  )
  await user.click(screen.getByRole('option', { name: 'upstream-a' }))
  expect(onChange).toHaveBeenLastCalledWith(
    '{\n  "alpha-model": "upstream-a"\n}'
  )
})

test('the row filter appears from six mappings and narrows the visible rows by either name', async () => {
  const user = userEvent.setup()
  const five = JSON.stringify(
    Object.fromEntries([1, 2, 3, 4, 5].map((n) => [`alpha-${n}`, `up-${n}`]))
  )
  const view = render(<ModelMappingEditor value={five} onChange={vi.fn()} />)
  expect(
    screen.queryByRole('textbox', { name: 'Filter mappings' })
  ).not.toBeInTheDocument()

  const six = JSON.stringify({ ...JSON.parse(five), 'beta-6': 'up-6' })
  view.rerender(<ModelMappingEditor value={six} onChange={vi.fn()} />)
  await user.type(
    screen.getByRole('textbox', { name: 'Filter mappings' }),
    'beta'
  )
  expect(
    screen.getAllByRole('combobox', { name: 'Request Model Name' })
  ).toHaveLength(1)
  expect(screen.getByDisplayValue('beta-6')).toBeVisible()
  expect(screen.getByText('Showing 1 of 6 mappings')).toBeVisible()

  await user.clear(screen.getByRole('textbox', { name: 'Filter mappings' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Filter mappings' }),
    'up-2'
  )
  expect(screen.getByDisplayValue('alpha-2')).toBeVisible()
  expect(screen.getByText('Showing 1 of 6 mappings')).toBeVisible()
})

test('the batch button is only offered when the caller handles it', async () => {
  const user = userEvent.setup()
  const onBatchAdd = vi.fn()
  const view = render(<ModelMappingEditor value='' onChange={vi.fn()} />)
  expect(
    screen.queryByRole('button', { name: 'Batch Add' })
  ).not.toBeInTheDocument()

  view.rerender(
    <ModelMappingEditor value='' onChange={vi.fn()} onBatchAdd={onBatchAdd} />
  )
  await user.click(screen.getByRole('button', { name: 'Batch Add' }))
  expect(onBatchAdd).toHaveBeenCalledTimes(1)
})

test('a draft request with a known request name appends a row, focuses the upstream field, and stays unsaved until completed', async () => {
  const onChange = vi.fn()
  const handled = vi.fn()
  render(
    <ModelMappingEditor
      value=''
      onChange={onChange}
      draftRequest={{ from: 'alias', to: '', token: 1 }}
      onDraftRequestHandled={handled}
    />
  )
  await waitFor(() =>
    expect(
      screen.getByRole('combobox', { name: 'Upstream Model Name' })
    ).toHaveFocus()
  )
  expect(
    screen.getByRole('combobox', { name: 'Request Model Name' })
  ).toHaveValue('alias')
  expect(handled).toHaveBeenCalledTimes(1)
  expect(onChange).not.toHaveBeenCalled()
})

test('a draft request with only the upstream name focuses the request field, and a known request name reuses its existing row', async () => {
  const view = render(
    <ModelMappingEditor
      value='{"alias":"old"}'
      onChange={vi.fn()}
      draftRequest={{ from: '', to: 'up-1', token: 1 }}
    />
  )
  // The row is committed before its passive effect moves focus.
  await waitFor(() => {
    const requestFields = screen.getAllByRole('combobox', {
      name: 'Request Model Name',
    })
    expect(requestFields).toHaveLength(2)
    expect(requestFields[1]).toHaveFocus()
  })
  expect(screen.getByDisplayValue('up-1')).toBeVisible()

  view.rerender(
    <ModelMappingEditor
      value='{"alias":"old"}'
      onChange={vi.fn()}
      draftRequest={{ from: 'alias', to: '', token: 2 }}
    />
  )
  await waitFor(() =>
    expect(
      screen.getAllByRole('combobox', { name: 'Upstream Model Name' })[0]
    ).toHaveFocus()
  )
  expect(
    screen.getAllByRole('combobox', { name: 'Request Model Name' })
  ).toHaveLength(2)
})

test('a draft request can ask for the request field of an existing row', async () => {
  render(
    <ModelMappingEditor
      value='{"alias":"old"}'
      onChange={vi.fn()}
      draftRequest={{ from: 'alias', to: 'old', focus: 'from', token: 1 }}
    />
  )
  await waitFor(() =>
    expect(
      screen.getByRole('combobox', { name: 'Request Model Name' })
    ).toHaveFocus()
  )
  expect(
    screen.getAllByRole('combobox', { name: 'Request Model Name' })
  ).toHaveLength(1)
})

test('candidate arrays render as read-only rows and round-trip to JSON without data loss', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  const value = JSON.stringify(
    {
      'client-alias': ['up-2', 'up-1', 'up-2', ''],
      'string-alias': 'up-3',
    },
    null,
    2
  )
  render(<ModelMappingEditor value={value} onChange={onChange} />)

  expect(screen.getByText('client-alias')).toBeVisible()
  expect(screen.getByText('up-2 +2')).toBeVisible()
  expect(
    screen.getByText(
      'Candidate arrays are read-only here; edit them in JSON mode.'
    )
  ).toBeVisible()
  expect(
    screen.getAllByRole('combobox', { name: 'Request Model Name' })
  ).toHaveLength(1)
  expect(
    screen.getByRole('combobox', { name: 'Request Model Name' })
  ).toHaveValue('string-alias')
  expect(
    screen.getByRole('combobox', { name: 'Upstream Model Name' })
  ).toHaveValue('up-3')

  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  expect(screen.getByRole('textbox', { name: 'Model Mapping' })).toHaveValue(
    value
  )
})

test('editing a string row keeps a candidate array intact and an array row can be deleted', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(
    <ModelMappingEditor
      value={JSON.stringify({ arr: ['a', 'b'], single: 'old' }, null, 2)}
      onChange={onChange}
    />
  )

  const target = screen.getByRole('combobox', { name: 'Upstream Model Name' })
  await user.clear(target)
  await user.type(target, 'new')
  expect(JSON.parse(onChange.mock.calls.at(-1)?.[0] as string)).toEqual({
    arr: ['a', 'b'],
    single: 'new',
  })

  await user.click(screen.getAllByRole('button', { name: 'Delete mapping' })[0])
  expect(JSON.parse(onChange.mock.calls.at(-1)?.[0] as string)).toEqual({
    single: 'new',
  })
})

test('the row filter searches every candidate in a mapping array', async () => {
  const user = userEvent.setup()
  const rows: Record<string, string | string[]> = Object.fromEntries(
    [1, 2, 3, 4, 5].map((n) => [`alpha-${n}`, `up-${n}`])
  )
  rows['array-key'] = ['first-candidate', 'hidden-candidate']
  render(<ModelMappingEditor value={JSON.stringify(rows)} onChange={vi.fn()} />)

  await user.type(
    screen.getByRole('textbox', { name: 'Filter mappings' }),
    'hidden-candidate'
  )
  expect(screen.getByText('Showing 1 of 6 mappings')).toBeVisible()
  expect(screen.getByText('array-key')).toBeVisible()
  expect(screen.getByText('first-candidate +1')).toBeVisible()
})

test('a draft request for an array-mapped source switches to JSON mode without duplicating it', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  const handled = vi.fn()
  const value = JSON.stringify({ alias: ['a', 'b'] }, null, 2)
  render(
    <ModelMappingEditor
      value={value}
      onChange={onChange}
      draftRequest={{ from: 'alias', to: '', token: 1 }}
      onDraftRequestHandled={handled}
    />
  )

  await waitFor(() => expect(handled).toHaveBeenCalledTimes(1))
  expect(screen.getByRole('tab', { name: 'JSON' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(screen.getByRole('textbox', { name: 'Model Mapping' })).toHaveValue(
    value
  )

  await user.click(screen.getByRole('tab', { name: 'Visual' }))
  expect(screen.getAllByText('alias')).toHaveLength(1)
})

test('candidate arrays keyed by __proto__ survive row edits and JSON mode', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(
    <ModelMappingEditor
      value='{"__proto__":["up-a","up-b"],"plain":"old"}'
      onChange={onChange}
    />
  )

  expect(screen.getByText('__proto__')).toBeVisible()
  expect(screen.getByText('up-a +1')).toBeVisible()
  const target = screen.getByRole('combobox', { name: 'Upstream Model Name' })
  await user.clear(target)
  await user.type(target, 'new')
  const emitted = onChange.mock.calls.at(-1)?.[0] as string
  const parsed = JSON.parse(emitted) as Record<string, unknown>
  expect(Object.keys(parsed)).toEqual(['__proto__', 'plain'])
  expect(parsed['__proto__']).toEqual(['up-a', 'up-b'])
  expect(parsed.plain).toBe('new')

  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  expect(screen.getByRole('textbox', { name: 'Model Mapping' })).toHaveValue(
    emitted
  )
})

test('array rows keep their exact source names when switching to JSON mode', async () => {
  const user = userEvent.setup()
  const input = JSON.stringify({ alias: [' mid '], ' mid ': ['up'] })
  render(<ModelMappingEditor value={input} onChange={vi.fn()} />)

  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  const textarea = screen.getByRole('textbox', {
    name: 'Model Mapping',
  }) as HTMLTextAreaElement
  expect(JSON.parse(textarea.value)).toEqual({
    alias: [' mid '],
    ' mid ': ['up'],
  })
})

test('scalar links chained to array keys survive Visual-to-JSON round trips', async () => {
  const user = userEvent.setup()
  const input = JSON.stringify({ alias: ' mid ', ' mid ': ['up'] })
  const view = render(<ModelMappingEditor value={input} onChange={vi.fn()} />)
  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  const textarea = screen.getByRole('textbox', {
    name: 'Model Mapping',
  }) as HTMLTextAreaElement
  expect(JSON.parse(textarea.value)).toEqual({
    alias: ' mid ',
    ' mid ': ['up'],
  })

  const sibling = JSON.stringify({ alias: [' mid '], ' mid ': 'up' })
  view.rerender(<ModelMappingEditor value={sibling} onChange={vi.fn()} />)
  await user.click(screen.getByRole('tab', { name: 'Visual' }))
  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  expect(
    JSON.parse(
      (
        screen.getByRole('textbox', {
          name: 'Model Mapping',
        }) as HTMLTextAreaElement
      ).value
    )
  ).toEqual({
    alias: [' mid '],
    ' mid ': 'up',
  })
})

test('deleted whitespace-keyed array entries are not restored as drafts', async () => {
  const user = userEvent.setup()
  const view = render(
    <ModelMappingEditor
      value={JSON.stringify({ alias: [' '], ' ': ['up'] })}
      onChange={vi.fn()}
    />
  )

  view.rerender(
    <ModelMappingEditor
      value={JSON.stringify({ alias: [' '] })}
      onChange={vi.fn()}
    />
  )
  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  const textarea = screen.getByRole('textbox', {
    name: 'Model Mapping',
  }) as HTMLTextAreaElement
  expect(JSON.parse(textarea.value)).toEqual({ alias: [' '] })
})

test('duplicate source checks follow the serialized source identity', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  const input = JSON.stringify({ a: ['x'], ' a ': ['y'], other: 'z' })
  render(<ModelMappingEditor value={input} onChange={onChange} />)

  expect(screen.queryByText(/Duplicate source model/)).not.toBeInTheDocument()
  const target = screen.getByRole('combobox', {
    name: 'Upstream Model Name',
  })
  await user.clear(target)
  await user.type(target, 'new')
  const emitted = onChange.mock.calls.at(-1)?.[0] as string
  expect(JSON.parse(emitted)).toEqual({
    a: ['x'],
    ' a ': ['y'],
    other: 'new',
  })
})

test('an invalid JSON draft is kept when a draft request opens an array mapping', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  const handled = vi.fn()
  const value = JSON.stringify({ alias: ['a', 'b'] }, null, 2)
  const view = render(<ModelMappingEditor value={value} onChange={onChange} />)

  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  const editor = screen.getByRole('textbox', { name: 'Model Mapping' })
  await user.click(editor)
  await user.keyboard('{End}')
  await user.type(editor, 'x')
  expect(editor).toHaveValue(`${value}x`)
  const callsBefore = onChange.mock.calls.length

  view.rerender(
    <ModelMappingEditor
      value={value}
      onChange={onChange}
      draftRequest={{ from: 'alias', to: '', token: 1 }}
      onDraftRequestHandled={handled}
    />
  )
  await waitFor(() => expect(handled).toHaveBeenCalledTimes(1))
  expect(onChange.mock.calls).toHaveLength(callsBefore)
  expect(screen.getByRole('tab', { name: 'JSON' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  expect(screen.getByRole('textbox', { name: 'Model Mapping' })).toHaveValue(
    `${value}x`
  )
})

test('empty candidate arrays are kept in JSON and flagged in Visual mode', async () => {
  const user = userEvent.setup()
  render(<ModelMappingEditor value='{"alias":[]}' onChange={vi.fn()} />)

  expect(
    screen.getByText('No valid candidates; this mapping has no effect')
  ).toBeVisible()
  await user.click(screen.getByRole('tab', { name: 'JSON' }))
  expect(screen.getByRole('textbox', { name: 'Model Mapping' })).toHaveValue(
    '{\n  "alias": []\n}'
  )
})

test('candidate arrays with non-string items show the validation error', async () => {
  render(<ModelMappingEditor value='{"alias":["a",null]}' onChange={vi.fn()} />)
  expect(
    await screen.findByText(
      'Model mapping values must be strings or arrays of strings'
    )
  ).toBeVisible()
})

test('commit fires once an edit settles on Enter or when focus leaves, not per keystroke', async () => {
  const user = userEvent.setup()
  const onCommit = vi.fn()
  render(
    <>
      <ModelMappingEditor
        value='{"alias":""}'
        onChange={vi.fn()}
        onCommit={onCommit}
      />
      <button type='button'>outside</button>
    </>
  )
  const upstream = screen.getByRole('combobox', { name: 'Upstream Model Name' })
  await user.type(upstream, 'up-1')
  expect(onCommit).not.toHaveBeenCalled()
  await user.keyboard('{Enter}')
  expect(onCommit).toHaveBeenCalledTimes(1)
  expect(onCommit).toHaveBeenLastCalledWith('{\n  "alias": "up-1"\n}')

  await user.click(screen.getByRole('combobox', { name: 'Request Model Name' }))
  expect(onCommit).toHaveBeenCalledTimes(1)
  await user.click(screen.getByRole('button', { name: 'outside' }))
  expect(onCommit).toHaveBeenCalledTimes(2)
})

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
import { expect, test } from 'vitest'

import { channelSchema } from '../../types'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
} from '../channel-form'

function azureForm(overrides: Record<string, unknown>) {
  return channelFormSchema.parse({
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'Azure',
    type: 3,
    key: 'azure-key',
    base_url: 'https://example.openai.azure.com',
    other: '2025-04-01-preview',
    models: 'gpt-4o,gpt-5',
    settings: '{"custom_option":true}',
    ...overrides,
  })
}

function settingsOf(form: ReturnType<typeof azureForm>) {
  return JSON.parse(
    transformFormDataToCreatePayload(form).channel.settings ?? '{}'
  ) as Record<string, unknown>
}

test('Azure Model Router round-trips enabled state and trimmed deployment name', () => {
  const payload = transformFormDataToCreatePayload(
    azureForm({
      azure_model_router_enabled: true,
      azure_model_router_deployment: '  my-router  ',
    })
  ).channel
  expect(JSON.parse(payload.settings ?? '{}')).toMatchObject({
    azure_model_router_enabled: true,
    azure_model_router_deployment: 'my-router',
    custom_option: true,
  })
  const channel = channelSchema.parse({
    ...payload,
    remark: '',
    id: 9,
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
  })
  const defaults = transformChannelToFormDefaults(channel)
  expect(defaults.azure_model_router_enabled).toBe(true)
  expect(defaults.azure_model_router_deployment).toBe('my-router')
})

test('Azure Model Router with an empty deployment stores only the switch', () => {
  const settings = settingsOf(
    azureForm({
      azure_model_router_enabled: true,
      azure_model_router_deployment: '   ',
    })
  )
  expect(settings.azure_model_router_enabled).toBe(true)
  expect(settings).not.toHaveProperty('azure_model_router_deployment')
})

test('turning Azure Model Router off removes both settings', () => {
  const settings = settingsOf(
    azureForm({
      settings:
        '{"azure_model_router_enabled":true,"azure_model_router_deployment":"my-router"}',
      azure_model_router_enabled: false,
      azure_model_router_deployment: 'my-router',
    })
  )
  expect(settings).not.toHaveProperty('azure_model_router_enabled')
  expect(settings).not.toHaveProperty('azure_model_router_deployment')
})

test('Model Router settings are dropped for non-Azure channels', () => {
  const settings = settingsOf(
    azureForm({
      type: 1,
      azure_model_router_enabled: true,
      azure_model_router_deployment: 'my-router',
    })
  )
  expect(settings).not.toHaveProperty('azure_model_router_enabled')
  expect(settings).not.toHaveProperty('azure_model_router_deployment')
})

test('Azure Model Router round-trips selected models, trimmed and deduplicated', () => {
  const payload = transformFormDataToCreatePayload(
    azureForm({
      azure_model_router_enabled: true,
      azure_model_router_models: [' gpt-4o ', 'gpt-5', 'gpt-4o', ''],
    })
  ).channel
  expect(
    JSON.parse(payload.settings ?? '{}').azure_model_router_models
  ).toEqual(['gpt-4o', 'gpt-5'])
  const channel = channelSchema.parse({
    ...payload,
    remark: '',
    id: 10,
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
  })
  expect(
    transformChannelToFormDefaults(channel).azure_model_router_models
  ).toEqual(['gpt-4o', 'gpt-5'])
})

test('an empty Model Router selection stores no model list', () => {
  const settings = settingsOf(
    azureForm({
      settings: '{"azure_model_router_models":["gpt-4o"]}',
      azure_model_router_enabled: true,
      azure_model_router_models: [],
    })
  )
  expect(settings.azure_model_router_enabled).toBe(true)
  expect(settings).not.toHaveProperty('azure_model_router_models')
})

test('turning Azure Model Router off also removes the model list', () => {
  const settings = settingsOf(
    azureForm({
      settings:
        '{"azure_model_router_enabled":true,"azure_model_router_models":["gpt-4o"]}',
      azure_model_router_enabled: false,
      azure_model_router_models: ['gpt-4o'],
    })
  )
  expect(settings).not.toHaveProperty('azure_model_router_models')
})

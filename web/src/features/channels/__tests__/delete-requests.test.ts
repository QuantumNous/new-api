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
import { afterEach, expect, it } from 'vitest'

import { api } from '@/lib/api'

import {
  deleteChannel,
  deleteDisabledChannels,
  deleteOllamaModel,
} from '../api'

const originalAdapter = api.defaults.adapter

afterEach(() => {
  api.defaults.adapter = originalAdapter
})

it('uses distinct POST actions and sends only the Ollama parameters as JSON', async () => {
  const requests: unknown[] = []
  api.defaults.adapter = async (config) => {
    requests.push([config.method, config.url, config.data])
    return {
      config,
      data: { success: true },
      headers: {},
      status: 200,
      statusText: 'OK',
    }
  }

  const params = { channel_id: 42, model_name: 'example' }
  await deleteChannel(42)
  await deleteDisabledChannels()
  await deleteOllamaModel(params)

  expect(requests).toEqual([
    ['post', '/api/channel/42/actions/delete', undefined],
    ['post', '/api/channel/disabled/clear', undefined],
    ['post', '/api/channel/ollama/delete', JSON.stringify(params)],
  ])
})

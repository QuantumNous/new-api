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

import { getChannelRequestIndicators } from '../channel-utils'

test('channel warnings remain visible when the override value is redacted', () => {
  const setting = JSON.stringify({
    pass_through_body_enabled: true,
    has_param_override: true,
  })
  expect(
    getChannelRequestIndicators({ setting, param_override: null })
  ).toEqual({
    isPassThrough: true,
    hasParamOverride: true,
  })
})

test('channel warnings still reflect visible and absent overrides', () => {
  expect(getChannelRequestIndicators({ param_override: '{"mode":1}' })).toEqual(
    {
      isPassThrough: false,
      hasParamOverride: true,
    }
  )
  expect(getChannelRequestIndicators({ param_override: ' ' })).toEqual({
    isPassThrough: false,
    hasParamOverride: false,
  })
})

test('a stored JSON null has no request indicators', () => {
  expect(getChannelRequestIndicators({ setting: 'null' })).toEqual({
    isPassThrough: false,
    hasParamOverride: false,
  })
})

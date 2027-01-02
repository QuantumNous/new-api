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
import { useQuery } from '@tanstack/react-query'

import {
  getPlaygroundModelCapabilities,
  type PlaygroundModelCapabilities,
} from '../api'

const MODEL_CAPABILITIES_STALE_TIME_MS = 5 * 60 * 1000

/**
 * Model capability feed shared by model filtering and the image size picker.
 * Failures degrade to `undefined`, so both callers fall back to their
 * built-in defaults.
 */
export function useModelCapabilities():
  | PlaygroundModelCapabilities
  | undefined {
  const { data } = useQuery({
    queryKey: ['playground-model-capabilities'],
    queryFn: async () => {
      try {
        return await getPlaygroundModelCapabilities()
      } catch {
        return undefined
      }
    },
    staleTime: MODEL_CAPABILITIES_STALE_TIME_MS,
  })

  return data
}

/**
 * Image sizes configured for one model. Undefined when the model has none,
 * which tells callers to keep the built-in presets.
 */
export function useModelImageSizes(
  model: string
): readonly string[] | undefined {
  const capabilities = useModelCapabilities()
  if (!model) return undefined
  const sizes = capabilities?.imageSizes[model]
  return sizes && sizes.length > 0 ? sizes : undefined
}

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

import { useAuthStore } from '@/stores/auth-store'

import {
  getPlaygroundModelCapabilities,
  type PlaygroundModelCapabilities,
} from '../api'

const MODEL_CAPABILITIES_STALE_TIME_MS = 5 * 60 * 1000

/**
 * Degraded capabilities: the feed failed, so callers must not filter by
 * endpoint type and must keep their built-in image size presets.
 */
function createUnavailableCapabilities(): PlaygroundModelCapabilities {
  return {
    available: false,
    endpointTypes: {},
    imageSizes: {},
  }
}

/**
 * Model capability feed shared by model filtering and the image size picker.
 * `undefined` only while the first request is pending; failures resolve to
 * `available: false` instead of `undefined`, because a resolved `undefined`
 * makes TanStack Query v5 reject the query with its own English toast and
 * retries on every mount.
 */
export function useModelCapabilities():
  | PlaygroundModelCapabilities
  | undefined {
  const userId = useAuthStore((state) => state.auth.user?.id ?? null)
  const { data } = useQuery({
    queryKey: ['playground-model-capabilities', userId],
    queryFn: async () => {
      try {
        return await getPlaygroundModelCapabilities()
      } catch {
        return createUnavailableCapabilities()
      }
    },
    staleTime: MODEL_CAPABILITIES_STALE_TIME_MS,
    retry: false,
    meta: { errorToast: false },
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

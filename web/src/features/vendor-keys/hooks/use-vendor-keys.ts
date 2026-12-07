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
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import {
  getVendorSummary,
  listAdminPoolModels,
  listVendorKeys,
  listVendorPoolModels,
  listVendorQuotaGroups,
  setVendorKeyStatus,
  setVendorKeysStatus,
} from '../api'
import {
  ERROR_MESSAGES,
  SUCCESS_MESSAGES,
  VENDOR_KEYS_QUERY_KEY,
  VENDOR_POOL_MODELS_QUERY_KEY,
  VENDOR_QUOTA_GROUPS_QUERY_KEY,
  VENDOR_SUMMARY_QUERY_KEY,
} from '../constants'
import { splitModels, unavailableModels } from '../lib/models'
import type { VendorKeysFilters } from '../types'

/** The backend caps page_size at 100. */
export const VENDOR_KEYS_PAGE_SIZE = 100

export function useVendorKeysQuery(
  page: number,
  filters: VendorKeysFilters = {}
) {
  return useQuery({
    queryKey: [...VENDOR_KEYS_QUERY_KEY, page, filters],
    queryFn: () => listVendorKeys(page, VENDOR_KEYS_PAGE_SIZE, filters),
    placeholderData: keepPreviousData,
  })
}

export function useVendorSummaryQuery() {
  return useQuery({
    queryKey: VENDOR_SUMMARY_QUERY_KEY,
    queryFn: getVendorSummary,
  })
}

export function useVendorQuotaGroupsQuery(enabled = true) {
  return useQuery({
    queryKey: VENDOR_QUOTA_GROUPS_QUERY_KEY,
    queryFn: listVendorQuotaGroups,
    enabled,
  })
}

/**
 * The models a key may declare, by cloud type. An admin has no supplier and
 * reads the model map instead. Read again whenever a dialog opens: the forms
 * refuse a model that is not in it, so a stale list must not hold a vendor up.
 */
export function usePoolModelsQuery(admin: boolean, enabled = true) {
  return useQuery({
    queryKey: [...VENDOR_POOL_MODELS_QUERY_KEY, admin ? 'admin' : 'vendor'],
    queryFn: admin ? listAdminPoolModels : listVendorPoolModels,
    enabled,
  })
}

/**
 * The models offered for a cloud type, and those among the chosen ones
 * (comma separated) the backend would refuse. Nothing is refused while the
 * list is not loaded, or for an admin: an admin upload is not checked
 * against the model map.
 */
export function usePoolModelChoice(
  models: string,
  cloudType: string,
  admin: boolean
): { available: string[]; selected: string[]; unavailable: string[] } {
  const query = usePoolModelsQuery(admin)
  const loaded = query.data !== undefined && !query.isError
  const available = useMemo(
    () => query.data?.[cloudType] ?? [],
    [query.data, cloudType]
  )
  const selected = useMemo(() => splitModels(models), [models])
  const unavailable = useMemo(
    () => (loaded && !admin ? unavailableModels(selected, available) : []),
    [loaded, admin, selected, available]
  )
  return { available, selected, unavailable }
}

/** Every key of the vendor, page after page; for picking group members. */
export function useAllVendorKeysQuery(enabled: boolean) {
  return useQuery({
    queryKey: [...VENDOR_KEYS_QUERY_KEY, 'all'],
    queryFn: async () => {
      const first = await listVendorKeys(1, VENDOR_KEYS_PAGE_SIZE)
      const items = [...first.items]
      const pages = Math.ceil(first.total / VENDOR_KEYS_PAGE_SIZE)
      for (let page = 2; page <= pages; page++) {
        const next = await listVendorKeys(page, VENDOR_KEYS_PAGE_SIZE)
        if (next.items.length === 0) break
        items.push(...next.items)
      }
      return items
    },
    enabled,
  })
}

/** Refreshes the groups, the key list and the summary after a group change. */
export function useInvalidateVendorQuotaGroups() {
  const queryClient = useQueryClient()
  return () =>
    Promise.all([
      queryClient.invalidateQueries({
        queryKey: VENDOR_QUOTA_GROUPS_QUERY_KEY,
      }),
      queryClient.invalidateQueries({ queryKey: VENDOR_KEYS_QUERY_KEY }),
      queryClient.invalidateQueries({ queryKey: VENDOR_SUMMARY_QUERY_KEY }),
    ])
}

/** Refreshes the key list and the summary after any change. */
export function useInvalidateVendorKeys() {
  const queryClient = useQueryClient()
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: VENDOR_KEYS_QUERY_KEY }),
      queryClient.invalidateQueries({ queryKey: VENDOR_SUMMARY_QUERY_KEY }),
    ])
}

export function useSetVendorKeysStatus() {
  const { t } = useTranslation()
  const invalidate = useInvalidateVendorKeys()
  return useMutation({
    mutationFn: (args: { ids: number[]; status: number }) =>
      args.ids.length === 1
        ? setVendorKeyStatus(args.ids[0], args.status)
        : setVendorKeysStatus(args.ids, args.status),
    onSuccess: () => {
      toast.success(t(SUCCESS_MESSAGES.STATUS_UPDATED))
      return invalidate()
    },
    onError: (error) =>
      handleServerError(error, t(ERROR_MESSAGES.UPDATE_STATUS)),
  })
}

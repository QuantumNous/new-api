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
  buildKeyUpdate,
  type EditKeyFormValues,
  editFormValuesOf,
  invalidLimitFields,
} from '@/features/vendor-keys/lib/edit-key'

import { ANY_REGION } from '../constants'
import type { QuotaGroup, SupplierKey, SupplierKeyLimitsUpdate } from '../types'

export type KeyLimitField =
  | 'tpmLimit'
  | 'tpmStart'
  | 'rpmLimit'
  | 'dailyUsdLimit'

/** The limit fields of the vendor edit form; the rest is never sent. */
export type KeyLimitsFormValues = Pick<
  EditKeyFormValues,
  KeyLimitField | 'quotaGroupId'
>

export function keyLimitsFormValuesOf(key: SupplierKey): KeyLimitsFormValues {
  const values = editFormValuesOf(key)
  return {
    tpmLimit: values.tpmLimit,
    tpmStart: values.tpmStart,
    rpmLimit: values.rpmLimit,
    dailyUsdLimit: values.dailyUsdLimit,
    quotaGroupId: values.quotaGroupId,
  }
}

function asEditValues(values: KeyLimitsFormValues): EditKeyFormValues {
  return { name: '', remark: '', models: '', tag: '', baseUrl: '', ...values }
}

/** The limit fields whose text the backend would refuse. */
export function invalidKeyLimitFields(
  values: KeyLimitsFormValues
): KeyLimitField[] {
  return invalidLimitFields(asEditValues(values)) as KeyLimitField[]
}

/** The PUT /api/channel/ body: the id, the four limits and the group. */
export function buildKeyLimitsUpdate(
  id: number,
  values: KeyLimitsFormValues
): SupplierKeyLimitsUpdate {
  const update = buildKeyUpdate(id, asEditValues(values))
  return {
    id,
    tpm_limit: update.tpm_limit,
    tpm_start: update.tpm_start,
    rpm_limit: update.rpm_limit,
    daily_usd_limit: update.daily_usd_limit,
    quota_group_id: update.quota_group_id,
  }
}

/** How the gateway calls an AWS key when its settings name no API type. */
const DEFAULT_AWS_API_TYPE = 'invoke_model'

/**
 * Whether the key may join the group, the rule of quotaGroupKeyMismatch:
 * the same supplier and cloud type, the same AWS API type, and the group's
 * region ("*" admits any region, a key of unknown region fits "*" only).
 */
export function keyFitsGroup(key: SupplierKey, group: QuotaGroup): boolean {
  if (group.supplier_id !== key.supplier_id) return false
  if (group.cloud_type !== key.cloud_type) return false
  if (
    group.cloud_type === 'aws' &&
    (key.aws_api_type || DEFAULT_AWS_API_TYPE) !==
      (group.aws_api_type || DEFAULT_AWS_API_TYPE)
  ) {
    return false
  }
  return group.region === ANY_REGION || group.region === key.pool_region
}

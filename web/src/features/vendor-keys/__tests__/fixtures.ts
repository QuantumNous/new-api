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
import type { VendorKey } from '../types'

/** A listed key with every counter at zero; override what the test needs. */
export function vendorKey(overrides: Partial<VendorKey> = {}): VendorKey {
  return {
    id: 1,
    name: 'key-1',
    remark: '',
    cloud_type: 'aws',
    type: 33,
    status: 1,
    models: 'claude-opus-5',
    tag: null,
    settings: '',
    pool_status: 'active',
    pool_reason: '',
    cooling_until: null,
    created_at: 1_700_000_000,
    activated_at: null,
    tpm_limit: 0,
    tpm_start: 0,
    rpm_limit: 0,
    daily_usd_limit: 0,
    effective_tpm: 0,
    tpm_used_last_minute: 0,
    rpm_used_last_minute: 0,
    requests_total: 0,
    rate_limited_total: 0,
    errors_total: 0,
    input_tokens_total: 0,
    output_tokens_total: 0,
    cache_read_tokens_total: 0,
    cache_write_tokens_total: 0,
    usd_total: 0,
    last_used_at: null,
    quota_group_id: 0,
    quota_group_name: '',
    pool_region: 'us-east-1',
    ...overrides,
  }
}

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export type PolicyConfig = {
  options: Record<string, string>
}
export type PolicyDecision = { action: string; reason: string; source: string }
export type PolicyEvent = {
  attempt: number
  channel_id?: number
  group?: string
  rule?: string
  status?: number
  error_code?: string
  error_source?: string
  elapsed_ms: number
  decision: PolicyDecision
  health?: string
}
type Response<T> = { success: boolean; message?: string; data: T }
export async function getPolicyConfig() {
  const response = await api.get<Response<PolicyConfig>>(
    '/api/option/request_policy'
  )
  return requireServerSuccess(response.data).data
}
export async function savePolicyConfig(options: Record<string, string>) {
  const response = await api.patch<Response<PolicyConfig>>(
    '/api/option/request_policy',
    { options }
  )
  return requireServerSuccess(response.data).data
}

export type SmartRouteHealthState = 'closed' | 'open' | 'half_open'

export type SmartRouteHealthItem = {
  channel_id: number
  channel_name?: string
  model: string
  state: SmartRouteHealthState | string
  ewma_ttft_ms: number
  ewma_tps: number
  ewma_success_rate: number
  sample_count: number
  consecutive_failures: number
  open_until: number | string
  last_updated: number | string
}

export type ResetSmartRoutingHealthRequest = {
  channel_id?: number
  model?: string
}

export type ResetSmartRoutingHealthResponse = {
  cleared: number
}

export async function getSmartRoutingHealth() {
  const response = await api.get<Response<SmartRouteHealthItem[]>>(
    '/api/channel/smart-routing/health'
  )
  return requireServerSuccess(response.data).data ?? []
}

export async function resetSmartRoutingHealth(
  payload?: ResetSmartRoutingHealthRequest
) {
  const response = await api.post<Response<ResetSmartRoutingHealthResponse>>(
    '/api/channel/smart-routing/reset',
    payload ?? {}
  )
  return requireServerSuccess(response.data).data
}

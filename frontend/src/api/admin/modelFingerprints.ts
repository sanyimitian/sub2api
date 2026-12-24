import { apiClient } from '../client'

export type FingerprintPlatform = 'openai' | 'anthropic'

export interface FingerprintTarget {
  id: number
  name: string
  platform: FingerprintPlatform
  models: string[]
}

export interface FingerprintRun {
  id: string
  plan_id?: number
  scheduled?: boolean
  remaining?: number
  account_id: number
  account_name: string
  platform?: FingerprintPlatform
  model: string
  upstream_model: string
  expected: string
  started_at: string
  duration_ms: number
  status: 'normal' | 'suspected' | 'review' | 'failed' | 'running' | 'cancelled'
  reason?: string
  http_status?: number
  completed: number
  bank?: string
  expected_rank: number
  candidates?: { model: string; probability: number | null }[]
}

export interface FingerprintModel {
  model: string
  expected: string
}

export interface FingerprintPlanInput extends FingerprintModel {
  account_id: number
  cron_expression: string
  enabled: boolean
}

export interface FingerprintPlan extends FingerprintPlanInput {
  id: number
  account_name: string
  platform: FingerprintPlatform
  next_run_at: string | null
  last_run_at: string | null
  last_status: FingerprintRun['status'] | ''
  running: boolean
}

export interface FingerprintState {
  plans: FingerprintPlan[]
  timezone: string
  current: FingerprintRun | null
  history: FingerprintRun[]
  unsaved: boolean
}

const base = '/admin/model-fingerprints'

export const fingerprints = {
  targets: async () => (await apiClient.get<FingerprintTarget[]>(base + '/targets')).data,
  state: async () => (await apiClient.get<FingerprintState>(base + '/runs')).data,
  createPlans: (account_id: number, models: FingerprintModel[], cron_expression: string, enabled: boolean) =>
    apiClient.post(base + '/plans', { account_id, models, cron_expression, enabled }),
  updatePlan: async (id: number, plan: FingerprintPlanInput) =>
    (await apiClient.put<FingerprintPlan>(base + '/plans/' + id, plan)).data,
  deletePlan: (id: number) => apiClient.delete(base + '/plans/' + id),
  deleteModel: (account_id: number, model: string) => apiClient.delete(base + '/models', { params: { account_id, model } }),
  runPlan: async (id: number) => (await apiClient.post<FingerprintRun>(base + '/plans/' + id + '/run')).data,
  start: async (account_id: number, models: FingerprintModel[]) =>
    (await apiClient.post<FingerprintRun>(base + '/runs', { account_id, models })).data,
  cancel: (id: string) => apiClient.post(base + '/runs/' + id + '/cancel')
}

import type { FingerprintModel, FingerprintPlan, FingerprintPlatform, FingerprintRun, FingerprintState, FingerprintTarget } from '@/api/admin/modelFingerprints'

export const platformNames = { openai: 'OpenAI', anthropic: 'Anthropic' } as const
export const statuses = ['suspected', 'review', 'failed', 'running', 'normal', 'cancelled', 'pending'] as const
export type FingerprintStatus = typeof statuses[number]

export interface FingerprintRow extends FingerprintModel {
  accountId: number
  plan?: FingerprintPlan
  runs: FingerprintRun[]
  previousExpectation: boolean
  status: FingerprintStatus
}

export interface FingerprintGroup {
  id: number
  name: string
  platform: FingerprintPlatform
  available: boolean
  rows: FingerprintRow[]
  counts: Partial<Record<FingerprintStatus, number>>
}

export function groupFingerprints(state: FingerprintState, targets: FingerprintTarget[]) {
  const byId = new Map(targets.map(target => [target.id, target]))
  const accounts = new Map<number, FingerprintGroup>()
  const models = new Map<number, Map<string, FingerprintRow>>()
  function rowFor(item: FingerprintPlan | FingerprintRun) {
    const { account_id: id, model, expected } = item
    if (!accounts.has(id)) {
      const target = byId.get(id)
      accounts.set(id, {
        id, name: target?.name ?? item.account_name, platform: target?.platform ?? item.platform ?? 'openai',
        available: !!target, rows: [], counts: {}
      })
      models.set(id, new Map())
    }
    const index = models.get(id)!
    let row = index.get(model)
    if (!row) {
      row = { accountId: id, model, expected, runs: [], status: 'pending', previousExpectation: false }
      accounts.get(id)!.rows.push(row)
      index.set(model, row)
    }
    return row
  }
  for (const plan of state.plans) rowFor(plan).plan = plan
  if (state.current) rowFor(state.current)
  for (const run of state.history) rowFor(run).runs.push(run)
  const priority = (row: FingerprintRow) => statuses.indexOf(row.status)
  for (const group of accounts.values()) {
    for (const row of group.rows) {
      const current = state.current
      const running = row.plan?.running || (current?.account_id === group.id && current.model === row.model)
      const latest = row.runs[0]
      row.previousExpectation = !!latest && latest.expected.toLowerCase() !== row.expected.toLowerCase()
      row.status = running ? 'running' : row.previousExpectation ? 'pending' : latest?.status || row.plan?.last_status || 'pending'
      group.counts[row.status] = (group.counts[row.status] ?? 0) + 1
    }
    group.rows.sort((left, right) => priority(left) - priority(right) || left.model.localeCompare(right.model))
  }
  return [...accounts.values()].sort((left, right) => priority(left.rows[0]) - priority(right.rows[0]) || left.id - right.id)
}

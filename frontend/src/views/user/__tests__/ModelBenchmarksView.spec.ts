import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import ModelBenchmarksView from '../ModelBenchmarksView.vue'
import { userBenchmarks } from '@/api/model-benchmarks'
import { benchmarks, type BenchmarkRun, type BenchmarkState } from '@/api/admin/model-benchmarks'

const app = vi.hoisted(() => ({ showError: vi.fn(), showSuccess: vi.fn(), apiBaseUrl: 'https://gateway.example.com' }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/model-benchmarks', () => ({ userBenchmarks: { state: vi.fn(), showcase: vi.fn(), results: vi.fn(), list: vi.fn(), create: vi.fn(), detail: vi.fn(), rerun: vi.fn(), cancel: vi.fn() } }))
vi.mock('@/api/admin/model-benchmarks', () => ({ benchmarks: { state: vi.fn(), list: vi.fn(), schedules: vi.fn(), configure: vi.fn(), createSchedule: vi.fn() } }))
const initial: BenchmarkState = {
  execution: { user_testing_enabled: true, max_concurrency: 5, running: 0, queued: 0 },
  ready: true, message: '', timezone: 'Asia/Shanghai', counts: { coding: 20, math: 5, reasoning: 5 }, capacities: { coding: 132, math: 29, reasoning: 100 },
  suite: { id: 'today', day: '2026-11-11', revision: 1, fingerprint: 'a'.repeat(64), bank_version: 'v1', total: 30, counts: { coding: 20, math: 5, reasoning: 5 }, questions: [] },
  quota: { limit: 3, used: 0, remaining: 3, next_available_at: null }
}
const run: BenchmarkRun = {
  id: 'own-run', suite_id: 'today', suite_day: '2026-11-11', suite_revision: 1, suite_fingerprint: 'a'.repeat(64), rerun_of: null,
  base_url: 'https://own.example.com/v1', model: 'test-model', effort: 'medium', status: 'completed', created_at: '2026-11-11T01:00:00Z',
  total: 30, completed: 30, passed: 27, pass_rate: 90, elapsed_seconds: 60, error: '', api_errors: 0, grading_errors: 0,
  categories: { coding: { total: 20, completed: 20, passed: 18 }, math: { total: 5, completed: 5, passed: 5 }, reasoning: { total: 5, completed: 5, passed: 4 } },
  usage: { input_tokens: 1, output_tokens: 2, total_tokens: 3 }, results: []
}
function render() { return mount(ModelBenchmarksView, { global: { stubs: { AppLayout: { template: '<main><slot /></main>' }, IdentificationTabs: true, BenchmarkKeyPicker: true, BaseDialog: true, ConfirmDialog: true } } }) }
enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(userBenchmarks.results).mockResolvedValue({ items: [], next_cursor: null })
  vi.mocked(userBenchmarks.state).mockResolvedValue(structuredClone(initial))
  vi.mocked(userBenchmarks.list).mockResolvedValue({ items: [structuredClone(run)], total: 1, page_size: 20 })
  vi.mocked(userBenchmarks.showcase).mockResolvedValue({ items: [{ id: 'display', name: 'Configured source', source_type: 'local', last_success_at: null, stale: false, pending: false, items: [{ id: 'public-plan', name: 'Shared plan', model: 'test-model', effort: 'medium', results: [{ ...run, id: 'shared-new' }, { ...run, id: 'shared-old' }] }] }] })
  vi.mocked(userBenchmarks.detail).mockResolvedValue(structuredClone(run))
})

describe('user model benchmarks', () => {
  it('旧版来源首屏只有失败记录时仍可加载下一页', async () => {
    vi.mocked(userBenchmarks.showcase).mockImplementation(async (_signal, cursor) => ({
      items: [{ id: 'local', name: 'Local', source_type: 'local', last_success_at: null, stale: false, pending: false,
        items: [{ id: 'plan', name: 'Daily', model: run.model, effort: run.effort,
          results: [cursor ? run : { ...run, id: 'failed', status: 'failed', pass_rate: null }] }] }],
      next_cursor: cursor ? null : 'older'
    }))
    const wrapper = render()
    await flushPromises()
    expect(wrapper.find('[data-shared-result="failed"]').exists()).toBe(false)
    await wrapper.get('[data-testid="site-load-more"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-shared-result="own-run"]').exists()).toBe(true)
  })

  it('只隐藏本站异常和重试提示，保留零分、外站和用户自己的错误记录', async () => {
    const failed = { ...run, id: 'local-error', status: 'failed' as const, pass_rate: null, request_error_count: 4 }
    const recovered = { ...run, id: 'recovered', passed: 0, pass_rate: 0, request_error_count: 2 }
    const plan = { id: 'plan', name: 'Plan', model: run.model, effort: run.effort }
    const source = { name: 'Display', last_success_at: null, stale: false, pending: false }
    vi.mocked(userBenchmarks.showcase).mockResolvedValue({ items: [
      { ...source, source_type: 'local', id: 'here', items: [{ ...plan, results: [failed, recovered,
        { ...failed, id: 'stopped', status: 'interrupted' }] }] },
      { ...source, source_type: 'remote', id: 'away', items: [{ ...plan, results: [{ ...failed, id: 'remote-error' }] }] }
    ] })
    vi.mocked(userBenchmarks.results).mockResolvedValue({ items: [{ ...plan, results: [
      { ...failed, id: 'group-retest', test_source: 'admin', group_id: 1 },
      { ...failed, id: 'user-error', test_source: 'user' }
    ] }] })
    vi.mocked(userBenchmarks.list).mockResolvedValue({ items: [{ ...failed, id: 'personal-error' }], total: 1, page_size: 20 })
    const wrapper = render()
    await flushPromises()
    for (const id of ['local-error', 'stopped', 'group-retest']) {
      expect(wrapper.find(`[data-shared-result="${id}"]`).exists()).toBe(false)
    }
    const card = wrapper.get('[data-shared-result="recovered"]')
    expect(card.get('[data-testid="shared-pass-rate"]').text()).toContain('0%')
    expect(card.find('[data-testid="benchmark-request-errors"]').exists()).toBe(false)
    for (const id of ['remote-error', 'user-error']) {
      expect(wrapper.get(`[data-shared-result="${id}"]`).find('[data-testid="benchmark-request-errors"]').exists()).toBe(true)
    }
    expect(wrapper.find('[data-run-id="personal-error"]').exists()).toBe(true)
  })

  it.each(['create', 'rerun'] as const)('显示%s被充值资格校验拒绝时的原始提示', async action => {
    const message = '当前帐号权重太低,无法进行掺水测试,请联系管理员'
    vi.mocked(userBenchmarks[action]).mockRejectedValueOnce({ response: { status: 403, data: { message } } })
    const wrapper = render()
    await flushPromises()
    if (action === 'create') {
      await wrapper.get('[name="base_url"]').setValue('https://own.example.com/v1')
      await wrapper.get('[name="api_key"]').setValue('user-secret')
      await wrapper.get('[name="model"]').setValue('test-model')
      await wrapper.get('form').trigger('submit')
    } else {
      await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.rerun')!.trigger('click')
    }
    await flushPromises()
    expect(userBenchmarks[action]).toHaveBeenCalledOnce()
    expect(app.showError).toHaveBeenCalledWith(message)
    expect(app.showSuccess).not.toHaveBeenCalled()
    expect(wrapper.find('[data-run-id="own-run"]').exists()).toBe(true)
  })

  it('removes revoked sources even when refreshing a later history page fails', async () => {
    const source = (id: string) => ({ id, name: id, source_type: 'local' as const, last_success_at: null, stale: false, pending: false, items: [{ id: `plan-${id}`, name: id, model: run.model, effort: run.effort, results: [{ ...run, id }] }] })
    vi.mocked(userBenchmarks.showcase).mockImplementation(async (_signal, cursor) => ({ items: [source(cursor ? 'revoked' : 'kept')], next_cursor: cursor ? null : 'page-two' }))
    const wrapper = render(); await flushPromises()
    await wrapper.get('[data-testid="site-load-more"]').trigger('click'); await flushPromises()
    expect(wrapper.find('[data-shared-result="revoked"]').exists()).toBe(true)
    vi.mocked(userBenchmarks.showcase).mockImplementation(async (_signal, cursor) => {
      if (cursor) throw new Error('later page failed')
      return { items: [source('kept')], next_cursor: 'page-two' }
    })
    await wrapper.findAll('button').find(button => button.text() === 'modelBenchmark.refreshResults')!.trigger('click'); await flushPromises()
    expect(wrapper.find('[data-shared-result="revoked"]').exists()).toBe(false)
    expect(wrapper.find('[data-shared-result="kept"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="site-result-row"] [role="alert"]').exists()).toBe(true)
  })
  it('loads another 24 user results, retries failures and retains expanded pages on refresh', async () => {
    const items = (start: number) => Array.from({ length: 24 }, (_, index) => ({ id: `user-${start + index}`, name: '', model: run.model, effort: run.effort, results: [{ ...run, id: `user-${start + index}`, base_url: 'https://***t.one', url_masked: true }] }))
    vi.mocked(userBenchmarks.results).mockImplementation(async (_signal, cursor) => ({ items: items(cursor ? 24 : 0), next_cursor: cursor ? null : 'second-page' }))
    const wrapper = render(); await flushPromises()
    expect(wrapper.get('[data-testid="site-result-row"]').findAll('[data-shared-result]')).toHaveLength(2)
    const row = wrapper.get('[data-testid="users-result-row"]')
    expect(row.findAll('[data-shared-result]')).toHaveLength(24)
    expect(row.text()).toContain('https://***t.one')
    expect(row.get('[data-testid="test-source"]').text()).toBe('modelBenchmark.userTest')
    expect(wrapper.get('[data-testid="site-result-row"] [data-testid="test-source"]').text()).toBe('modelBenchmark.adminTest')
    vi.mocked(userBenchmarks.results).mockRejectedValueOnce(new Error('offline'))
    await row.get('[data-testid="users-load-more"]').trigger('click'); await flushPromises()
    expect(row.findAll('[data-shared-result]')).toHaveLength(24)
    expect(row.find('[role="alert"]').exists()).toBe(true)
    await row.get('[role="alert"] button').trigger('click'); await flushPromises()
    expect(userBenchmarks.results).toHaveBeenLastCalledWith(expect.any(AbortSignal), 'second-page')
    expect(row.findAll('[data-shared-result]')).toHaveLength(48)
    expect(row.find('[data-testid="users-load-more"]').exists()).toBe(false)
    await wrapper.findAll('button').find(button => button.text() === 'modelBenchmark.refreshResults')!.trigger('click'); await flushPromises()
    expect(row.findAll('[data-shared-result]')).toHaveLength(48)
    expect(row.find('[role="alert"]').exists()).toBe(false)
  })

  it('keeps the public user row visible when personal testing is disabled', async () => {
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, execution: { ...initial.execution!, user_testing_enabled: false } })
    vi.mocked(userBenchmarks.results).mockResolvedValue({ items: [{ id: 'other', name: '', model: run.model, effort: run.effort, results: [{ ...run, id: 'other', base_url: 'https://***t.one' }] }], next_cursor: null })
    const wrapper = render(); await flushPromises()
    expect(wrapper.get('[data-testid="users-result-row"]').text()).toContain('https://***t.one')
    expect(wrapper.find('[data-testid="my-tests-section"]').exists()).toBe(false)
  })
  it.each([[59.9, 'text-red-600'], [60, 'text-yellow-600'], [70, 'text-emerald-600']] as const)('colors personal history at %s and never shows administrator tabs', async (score, color) => {
    vi.mocked(userBenchmarks.list).mockResolvedValue({ items: [{ ...run, pass_rate: score }], total: 1, page_size: 20 })
    const wrapper = render(); await flushPromises()
    expect(wrapper.get('[data-testid="pass-rate"]').classes()).toContain(color)
    expect(wrapper.find('[role="tablist"]').exists()).toBe(false)
  })
  it('shows resource protection while preserving results and blocking create and retest', async () => {
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, resources: { blocked: true, status: 'blocked', message: 'Waiting for resources' } })
    const wrapper = render(); await flushPromises()
    expect(wrapper.get('[data-testid="resource-status"]').text()).toContain('Waiting for resources')
    expect(wrapper.find('[data-testid="environment-status"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-shared-result]')).toHaveLength(2)
    await wrapper.get('[name="base_url"]').setValue('https://example.com/v1')
    await wrapper.get('[name="api_key"]').setValue('test-key')
    await wrapper.get('[name="model"]').setValue('fixture')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    expect(wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.rerun')!.attributes('disabled')).toBeDefined()
    expect(userBenchmarks.create).not.toHaveBeenCalled()
    expect(userBenchmarks.rerun).not.toHaveBeenCalled()
  })
  it.each([false, undefined])('hides My tests unless the administrator explicitly enables it (%s)', async enabled => {
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, execution: { ...initial.execution!, user_testing_enabled: enabled } })
    const wrapper = render()
    expect(wrapper.find('[data-testid="my-tests-section"]').exists()).toBe(false)
    await flushPromises()
    expect(wrapper.find('[data-testid="my-tests-section"]').exists()).toBe(false)
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.findAll('[data-shared-result]')).toHaveLength(2)
    expect(userBenchmarks.list).not.toHaveBeenCalled()
    expect(userBenchmarks.detail).not.toHaveBeenCalled()
  })

  it('hides the form and detail when disabled, then restores history when reenabled', async () => {
    const wrapper = render(); await flushPromises()
    await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.details')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('section[aria-label="modelBenchmark.questionResults"]').exists()).toBe(true)
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, execution: { ...initial.execution!, user_testing_enabled: false } })
    await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.refreshResults')!.trigger('click'); await flushPromises()
    expect(wrapper.find('[data-testid="my-tests-section"]').exists()).toBe(false)
    expect(wrapper.find('section[aria-label="modelBenchmark.questionResults"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-shared-result]')).toHaveLength(2)
    vi.mocked(userBenchmarks.state).mockResolvedValue(initial)
    await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.refreshResults')!.trigger('click'); await flushPromises()
    expect(wrapper.find('[data-testid="my-tests-section"]').exists()).toBe(true)
    expect(wrapper.find('[data-run-id="own-run"]').exists()).toBe(true)
  })
  it('loads selected history pages and accepts the server page after retention cleanup', async () => {
    vi.mocked(userBenchmarks.list).mockResolvedValue({ items: [run], total: 41, page: 1, page_size: 20 })
    const wrapper = render(); await flushPromises()
    const pagination = wrapper.findComponent({ name: 'Pagination' })
    expect(pagination.props('pageSize')).toBe(20)
    expect(pagination.props('total')).toBe(41)
    vi.mocked(userBenchmarks.list).mockResolvedValue({ items: [{ ...run, id: 'page-two' }], total: 41, page: 2, page_size: 20 })
    pagination.vm.$emit('update:page', 2); await flushPromises()
    expect(userBenchmarks.list).toHaveBeenLastCalledWith(2, expect.any(AbortSignal))
    expect(wrapper.find('[data-run-id="page-two"]').exists()).toBe(true)
    vi.mocked(userBenchmarks.list).mockResolvedValue({ items: [run], total: 1, page: 1, page_size: 20 })
    await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.refreshResults')!.trigger('click'); await flushPromises()
    expect(pagination.props('page')).toBe(1)
  })
  it('shows setup progress without giving users installation controls', async () => {
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, ready: false, suite: null, message: 'Preparing sandbox', environment: { status: 'failed', stage: 'image', progress: 70, attempt: 1, message: 'Preparing sandbox', next_retry_at: null } })
    const wrapper = render(); await flushPromises()
    expect(wrapper.get('[data-testid="environment-status"]').text()).toContain('Preparing sandbox')
    expect(wrapper.find('[data-testid="environment-retry"]').exists()).toBe(false)
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  })
  it.each(['queued', 'running', 'cancelling'] as const)('blocks create and rerun for an existing %s test outside the current history page', async status => {
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, active_run: { id: 'active-on-other-page', status } })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[name="base_url"]').setValue('https://own.example.com/v1')
    await wrapper.get('[name="api_key"]').setValue('user-secret')
    await wrapper.get('[name="model"]').setValue('test-model')
    expect(wrapper.get('[data-testid="active-test-notice"]').text()).toContain('modelBenchmark.activeTestHint')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    expect(wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.rerun')!.attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit')
    expect(userBenchmarks.create).not.toHaveBeenCalled()
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, active_run: null })
    await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.refreshResults')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  })
  it('shows configured external sources with a stale marker and last update time', async () => {
    vi.mocked(userBenchmarks.showcase).mockResolvedValue({ items: [{ id: 'external', name: 'External scores', source_type: 'remote', last_success_at: '2026-11-11T00:00:00Z', stale: true, pending: false, items: [] }] })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[data-display-id="external"]').text()).toContain('modelBenchmark.sourceStale')
    expect(wrapper.text()).toContain('modelBenchmark.lastFetch')
    expect(wrapper.find('[name="max_concurrency"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('modelBenchmark.displaySettings')
  })
  it('shows two shared results above the manual form and never calls administrator APIs', async () => {
    const wrapper = render()
    await flushPromises()
    expect(wrapper.findAll('[data-shared-result]')).toHaveLength(2)
    expect(wrapper.get('[data-testid="benchmark-reference-notice"]').text()).toBe('modelBenchmark.referenceTitle')
    expect(wrapper.html().indexOf('data-shared-schedule')).toBeLessThan(wrapper.html().indexOf('<form'))
    expect(wrapper.find('[name="scheduled_mode"]').exists()).toBe(false)
    expect(wrapper.find('[name="coding"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="bank-update"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="my-tests-section"]').find('form').exists()).toBe(true)
    expect(wrapper.get('[data-testid="site-results-section"]').find('form').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('modelBenchmark.refreshSuite')
    for (const call of Object.values(benchmarks)) expect(call).not.toHaveBeenCalled()
  })

  it.each(['auto', 'stream', 'non_stream'])('submits a manual test in %s mode and clears its key', async requestMode => {
    vi.mocked(userBenchmarks.create).mockResolvedValue({ ...run, status: 'queued', pass_rate: null, queue_position: 1 })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[name="base_url"]').setValue('https://own.example.com/v1')
    await wrapper.get('[name="api_key"]').setValue('user-secret')
    await wrapper.get('[name="model"]').setValue('test-model')
    expect((wrapper.get('[name="request_mode"]').element as HTMLSelectElement).value).toBe('auto')
    await wrapper.get('[name="request_mode"]').setValue(requestMode)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(userBenchmarks.create).toHaveBeenCalledWith({ base_url: 'https://own.example.com/v1', api_key: 'user-secret', model: 'test-model', effort: 'medium', evaluation_mode: 'responses', request_mode: requestMode, suite_id: 'today' }, expect.any(AbortSignal))
    expect((wrapper.get('[name="api_key"]').element as HTMLInputElement).value).toBe('')
  })

  it('blocks submissions and reruns when quota is exhausted and shows recovery time', async () => {
    vi.mocked(userBenchmarks.state).mockResolvedValue({ ...initial, quota: { limit: 3, used: 3, remaining: 0, next_available_at: '2026-11-11T02:00:00Z' } })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[name="base_url"]').setValue('https://own.example.com/v1')
    await wrapper.get('[name="api_key"]').setValue('user-secret')
    await wrapper.get('[name="model"]').setValue('test-model')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    const rerun = wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.rerun')!
    expect(rerun.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('modelBenchmark.quotaReset')
    await wrapper.get('form').trigger('submit')
    expect(userBenchmarks.create).not.toHaveBeenCalled()
  })

  it('uses the user rerun endpoint and displays queued positions', async () => {
    vi.mocked(userBenchmarks.rerun).mockResolvedValue({ ...run, id: 'new-run', status: 'queued', queue_position: 2, pass_rate: null })
    const wrapper = render()
    await flushPromises()
    vi.mocked(userBenchmarks.list).mockResolvedValue({ items: [{ ...run, id: 'new-run', status: 'queued', queue_position: 2, pass_rate: null }], total: 1, page_size: 20 })
    await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.rerun')!.trigger('click')
    await flushPromises()
    expect(userBenchmarks.rerun).toHaveBeenCalledWith('own-run', expect.any(AbortSignal))
    expect(wrapper.get('[data-run-id="new-run"]').text()).toContain('modelBenchmark.queuePosition')
  })

  it('removes a previously shared schedule when visibility is revoked', async () => {
    const wrapper = render()
    await flushPromises()
    vi.mocked(userBenchmarks.showcase).mockResolvedValue({ items: [] })
    await wrapper.findAll('button').find(b => b.text() === 'modelBenchmark.refreshResults')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-shared-schedule]').exists()).toBe(false)
    expect(wrapper.text()).toContain('modelBenchmark.noSharedResults')
  })
})

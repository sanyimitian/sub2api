import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import BenchmarkResultGallery from '../BenchmarkResultGallery.vue'
import type { SharedResult, SharedSchedule } from '@/api/model-benchmarks'
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => values ? `${key} ${JSON.stringify(values)}` : key }) }))
const result: SharedResult = { id: 'old', model: 'example-model', effort: 'high', status: 'completed', created_at: '2026-11-12T01:00:00Z', finished_at: '2026-11-12T01:05:00Z', total: 30, completed: 30, passed: 27, pass_rate: 90, elapsed_seconds: 300, categories: { coding: { total: 20, completed: 20, passed: 18 }, math: { total: 5, completed: 5, passed: 5 }, reasoning: { total: 5, completed: 5, passed: 4 } }, suite_day: '2026-11-12', suite_revision: 2, suite_fingerprint: 'a'.repeat(64), usage: { input_tokens: 100, output_tokens: 200, total_tokens: 300 }, api_errors: 0, grading_errors: 0 }
function groups(): SharedSchedule[] { return [{ id: 'first', name: 'First task', model: 'example-model', effort: 'medium', results: [result] }, { id: 'second', name: 'Second task', model: 'example-model', effort: 'medium', results: [{ ...result, id: 'new', finished_at: '2026-11-12T02:00:00Z' }] }] }
function render(items = groups()) { return mount(BenchmarkResultGallery, { props: { items, displayName: 'Selected source', testSource: 'admin' }, global: { stubs: { BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' } } } }) }
enableAutoUnmount(afterEach)
describe('benchmark result gallery', () => {
  it('labels administrator one-off tests separately within the user results row', async () => {
    const items = groups()
    items[0].results = [{ ...result, test_source: 'admin' }]
    const wrapper = render(items)
    await wrapper.setProps({ testSource: 'user' })
    expect(wrapper.get('[data-shared-result="old"] [data-testid="test-source"]').text()).toBe('modelBenchmark.adminTest')
    expect(wrapper.get('[data-shared-result="new"] [data-testid="test-source"]').text()).toBe('modelBenchmark.userTest')
    await wrapper.get('[data-shared-result="old"]').trigger('click')
    expect(wrapper.get('[data-testid="detail-test-source"]').text()).toBe('modelBenchmark.adminTest')
  })
  it('shows group and model on scheduled cards and details without a URL', async () => {
    const items = groups().slice(0, 1)
    items[0].results = [{ ...result, group_id: 4, group_name: 'Premium', base_url: 'https://hidden.example/v1' }]
    const wrapper = render(items)
    expect(wrapper.get('[data-testid="result-group"]').text()).toBe('Premium')
    expect(wrapper.text()).toContain('example-model')
    expect(wrapper.find('[data-testid="result-url"]').exists()).toBe(false)
    await wrapper.get('[data-shared-result="old"]').trigger('click')
    expect(wrapper.get('[data-testid="detail-group"]').text()).toBe('Premium')
    expect(wrapper.find('[data-testid="detail-url"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('hidden.example')
  })
  it.each(['https://test.one/private/v1', 'https://***t.one'])('shows the supplied URL in both card and detail: %s', async url => {
    const items = groups()
    items[0].results = [{ ...result, base_url: url, url_masked: url.includes('*') }]
    const wrapper = render(items)
    expect(wrapper.get('[data-shared-result="old"] [data-testid="result-url"]').text()).toBe(url)
    await wrapper.get('[data-shared-result="old"]').trigger('click')
    expect(wrapper.get('[data-testid="detail-url"]').text()).toBe(url)
    expect(wrapper.find('a[href]').exists()).toBe(false)
  })
  it.each([[59.9, 'text-red-600'], [60, 'text-yellow-600'], [69.9, 'text-yellow-600'], [70, 'text-emerald-600']] as const)('colors cards and details consistently at %s', async (score, color) => {
    const items = groups(); items[0].results = [{ ...result, pass_rate: score }]
    const wrapper = render(items)
    expect(wrapper.get('[data-shared-result="old"] [data-testid="shared-pass-rate"]').classes()).toContain(color)
    await wrapper.get('[data-shared-result="old"]').trigger('click')
    expect(wrapper.get('[data-testid="shared-detail-pass-rate"]').classes()).toContain(color)
  })
  it('renders external HTML and script payloads as text', async () => {
    const items = groups()
    const payload = '<img src=x onerror="alert(1)"><script>alert(2)</script>'
    items[0].name = payload
    items[0].results[0] = { ...result, model: payload, suite_fingerprint: payload }
    const wrapper = render(items)
    expect(wrapper.text()).toContain(payload)
    expect(wrapper.find('img,script,iframe').exists()).toBe(false)
    await wrapper.get('[data-shared-result="old"]').trigger('click')
    expect(wrapper.get('[data-testid="shared-result-detail"]').text()).toContain(payload)
    expect(wrapper.find('img,script,iframe').exists()).toBe(false)
  })
  it('sorts across all tasks, shows rich cards and opens a result summary', async () => {
    const wrapper = render()
    expect(wrapper.findAll('[data-shared-result]').map(card => card.attributes('data-shared-result'))).toEqual(['new', 'old'])
    expect(wrapper.text()).toContain('90.0%')
    expect(wrapper.text()).toContain('18/20')
    expect(wrapper.text()).toContain('modelBenchmark.efforts.high')
    expect(wrapper.find('input[type="range"]').exists()).toBe(true)
    await wrapper.get('[data-shared-result="new"]').trigger('click')
    expect(wrapper.get('[data-testid="shared-result-detail"]').text()).toContain('100 / 200 / 300')
    expect(wrapper.get('[data-testid="shared-result-detail"]').text()).toContain(result.suite_fingerprint)
    await wrapper.setProps({ items: [] })
    await flushPromises()
    expect(wrapper.find('[data-testid="shared-result-detail"]').exists()).toBe(false)
  })
  it('keeps failure and absent usage separate from a zero score', () => {
    const items = groups()
    items[0].results = [{ ...result, status: 'failed', pass_rate: null, usage: undefined, api_errors: 2 }]
    items.splice(1)
    const wrapper = render(items)
    expect(wrapper.text()).toContain('—')
    expect(wrapper.text()).not.toContain('0.0%')
    expect(wrapper.text()).toContain('modelBenchmark.statuses.failed')
    expect(wrapper.text()).toContain('modelBenchmark.apiErrorUnknown {"count":2}')
  })
  it('shows recovered request errors alongside the final score on cards and in details', async () => {
    const items = groups().slice(0, 1)
    items[0].results = [{ ...result, request_error_count: 2, request_error_details: [{ code: 'http_error', http_status: 503, count: 2 }] }]
    const wrapper = render(items)
    const card = wrapper.get('[data-shared-result="old"]')
    expect(card.text()).toContain('modelBenchmark.requestErrorCount {"count":2}')
    expect(card.text()).toContain('HTTP 503 ×2')
    await card.trigger('click')
    expect(wrapper.get('[data-testid="shared-result-detail"]').text()).toContain('HTTP 503 ×2')
    expect(wrapper.get('[data-testid="shared-detail-pass-rate"]').text()).toContain('90')
  })
  it('shows incomplete responses separately in both the card and summary', async () => {
    const items = groups()
    items[0].results = [{ ...result, status: 'failed', pass_rate: null, incomplete_responses: 6 }]
    items.splice(1)
    const wrapper = render(items)
    const counts = 'modelBenchmark.incompleteErrorSummary {"count":6}'
    expect(wrapper.get('[data-shared-result="old"]').text()).toContain(counts)
    expect(wrapper.get('[data-testid="shared-pass-rate"]').text()).toBe('—')
    await wrapper.get('[data-shared-result="old"]').trigger('click')
    expect(wrapper.get('[data-testid="shared-result-detail"]').text()).toContain(counts)
  })
  it('shows the tested API HTTP failure on both the card and its detail', async () => {
    const items = groups().slice(0, 1)
    items[0].results = [{ ...result, status: 'failed', pass_rate: null, api_errors: 2,
      api_error_details: [{ code: 'http_error', http_status: 524, count: 2 }] }]
    const wrapper = render(items)
    const reason = 'modelBenchmark.apiErrorTimeout {"count":2,"status":524}'
    expect(wrapper.get('[data-shared-result="old"]').text()).toContain(reason)
    await wrapper.get('[data-shared-result="old"]').trigger('click')
    expect(wrapper.get('[data-testid="shared-result-detail"]').text()).toContain(reason)
    expect(wrapper.get('[data-testid="shared-detail-pass-rate"]').text()).toBe('—')
  })
})

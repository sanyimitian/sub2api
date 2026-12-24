import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import ModelFingerprintsView from '../ModelFingerprintsView.vue'
import { fingerprints, type FingerprintPlan, type FingerprintRun, type FingerprintState } from '@/api/admin/modelFingerprints'

vi.mock('@/api/admin/modelFingerprints', () => ({
  fingerprints: {
    targets: vi.fn(), start: vi.fn(), state: vi.fn(), cancel: vi.fn(),
    createPlans: vi.fn(), updatePlan: vi.fn(), deletePlan: vi.fn(), runPlan: vi.fn()
  }
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } }) }))
vi.mock('@/utils/format', () => ({ formatRelativeTime: () => 'now' }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/common/BaseDialog.vue', () => ({
  default: { template: '<div role="dialog"><slot /><slot name="footer" /></div>' }
}))

enableAutoUnmount(afterEach)

const plan: FingerprintPlan = {
  id: 3, account_id: 12, account_name: 'Source A', model: 'alias', expected: 'gpt-a', enabled: true,
  cron_expression: '0 9 * * 1', next_run_at: '2026-12-28T09:00:00Z', last_run_at: null, last_status: '', running: false
}
const run: FingerprintRun = {
  id: 'check', account_id: 12, account_name: 'Source A', model: 'alias', expected: 'gpt-a',
  upstream_model: 'gpt-a', started_at: '2026-12-22T00:10:00Z', completed: 3, duration_ms: 100,
  expected_rank: 1, status: 'normal', candidates: [{ model: 'gpt-a', probability: 0.977 }]
}
const empty: FingerprintState = { current: null, history: [], unsaved: false, plans: [], timezone: 'UTC' }

async function setup(state: Partial<FingerprintState> = {}) {
  vi.mocked(fingerprints.state).mockResolvedValue({ ...empty, ...state })
  const wrapper = mount(ModelFingerprintsView)
  await flushPromises()
  const click = async (label: string) => {
    await wrapper.findAll('button').find(button => button.text().endsWith(label))!.trigger('click')
    await flushPromises()
  }
  return { wrapper, click }
}

describe('admin fingerprints', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    vi.mocked(fingerprints.targets).mockResolvedValue([
      { id: 12, name: 'Source A', models: ['alias', 'second', 'third'] },
      { id: 19, name: 'Source A', models: [] }
    ])
  })

  it('creates multiple schedules atomically and excludes already scheduled models', async () => {
    const { wrapper } = await setup({ plans: [plan] })
    await wrapper.get('[data-testid="add-plan"]').trigger('click')
    const form = wrapper.get('form')
    await form.get('select').setValue('12')
    const models = form.findAll('input[type="checkbox"]')
    expect(models.map(input => input.attributes('value'))).toEqual(['second', 'third'])
    await models[0].setValue(true)
    await form.get('[data-testid="expected"]').setValue('gpt-a')
    await models[1].setValue(true)
    await form.get('select[aria-label]').setValue('d')
    await form.get('#fp-plan-interval').setValue(31)
    await form.trigger('submit')
    expect(fingerprints.createPlans).not.toHaveBeenCalled()
    await form.get('#fp-plan-interval').setValue(2)
    await form.trigger('submit')
    await flushPromises()
    expect(fingerprints.createPlans).toHaveBeenCalledWith(12, [
      { model: 'second', expected: 'gpt-a' }, { model: 'third', expected: '' }
    ], '@every 48h', true)
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(fingerprints.start).not.toHaveBeenCalled()
    expect(fingerprints.runPlan).not.toHaveBeenCalled()
  })

  it('groups by account id and requested model, shows the newest 12 and separates same-name accounts', async () => {
    const history = Array.from({ length: 14 }, (_, index) => ({ ...run, id: String(index), plan_id: index % 2 ? 3 : undefined }))
    const { wrapper } = await setup({ plans: [plan], history: [
      ...history, { ...run, id: 'otherModel', model: 'second', status: 'suspected' },
      { ...run, id: 'other', account_id: 19, status: 'failed' }
    ] })
    expect(wrapper.findAll('section')).toHaveLength(2)
    const first = wrapper.get('[data-account="12"]')
    expect(first.findAll('article')).toHaveLength(2)
    expect(first.get('article').attributes('data-model')).toBe('second')
    const alias = first.get('[data-model="alias"]')
    expect(alias.text()).toContain('97.7%')
    const blocks = alias.findAll('button[title]')
    expect(blocks).toHaveLength(12)
    await blocks[0].trigger('click')
    expect(alias.get<HTMLSelectElement>('select').element.value).toBe('11')
    expect(alias.findAll('option')).toHaveLength(14)
    const second = wrapper.get('[data-account="19"]')
    expect(second.findAll('article')).toHaveLength(0)
    await second.get('header button').trigger('click')
    expect(second.findAll('article')).toHaveLength(1)
    expect(second.text()).toContain('fingerprint.failed')
  })

  it('keeps prior results in history without attributing them to a changed expectation', async () => {
    const { wrapper, click } = await setup({ plans: [{ ...plan, expected: 'other' }], history: [run] })
    expect(wrapper.get('article').text()).toContain('fingerprint.pending')
    expect(wrapper.get('article').text()).not.toContain('97.7%')
    await click('fingerprint.details')
    expect(wrapper.get('article').text()).toContain('97.7%')
  })

  it('edits cron, pauses, retests and confirms before deleting a plan', async () => {
    const { wrapper, click } = await setup({ history: [run], plans: [plan] })
    await click('fingerprint.details')
    await click('common.edit')
    expect(wrapper.get<HTMLInputElement>('#fp-plan-cron').element.value).toBe('0 9 * * 1')
    await wrapper.get('#fp-plan-cron').setValue('0 11 * * *')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(fingerprints.updatePlan).toHaveBeenCalledWith(3, expect.objectContaining({ cron_expression: '0 11 * * *' }))
    await wrapper.get('[role="switch"]').trigger('click')
    await flushPromises()
    expect(fingerprints.updatePlan).toHaveBeenLastCalledWith(3, expect.objectContaining({ enabled: false }))
    await click('fingerprint.retry')
    expect(fingerprints.runPlan).toHaveBeenCalledWith(3)
    expect(fingerprints.start).not.toHaveBeenCalled()
    await click('common.delete')
    expect(fingerprints.deletePlan).not.toHaveBeenCalled()
    await click('common.confirm')
    expect(fingerprints.deletePlan).toHaveBeenCalledWith(3)
  })

  it('confirms one batch for one account and cancels its active run', async () => {
    const { wrapper, click } = await setup({ plans: [plan], history: [
      run, { ...run, model: 'second', id: 'b' }, { ...run, account_id: 19, id: 'c' }
    ] })
    await click('fingerprint.runAll')
    expect(fingerprints.start).not.toHaveBeenCalled()
    vi.mocked(fingerprints.state).mockResolvedValue({ ...empty, current: { ...run, status: 'running', remaining: 1 } })
    await click('common.confirm')
    expect(fingerprints.start).toHaveBeenCalledWith(12, [{ model: 'alias', expected: 'gpt-a' }, { model: 'second', expected: 'gpt-a' }])
    await wrapper.get('[role="status"] button').trigger('click')
    expect(fingerprints.cancel).toHaveBeenCalledWith('check')
  })

  it('resets model selection on account change and allows explicit models without a mapping', async () => {
    const { wrapper } = await setup()
    await wrapper.get('[data-testid="manual"]').trigger('click')
    const form = wrapper.get('form')
    await form.get('select').setValue('12')
    await form.get('input[type="checkbox"]').setValue(true)
    await form.get('select').setValue('19')
    expect(form.find('input[type="checkbox"]').exists()).toBe(false)
    await form.get('input').setValue('custom')
    await form.trigger('submit')
    await flushPromises()
    expect(fingerprints.start).toHaveBeenCalledWith(19, [{ model: 'custom', expected: '' }])
    expect(fingerprints.createPlans).not.toHaveBeenCalled()
  })
})

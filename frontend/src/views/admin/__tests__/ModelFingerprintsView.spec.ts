import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import ModelFingerprintsView from '../ModelFingerprintsView.vue'
import { fingerprints, type FingerprintPlan, type FingerprintRun, type FingerprintState } from '@/api/admin/modelFingerprints'

vi.mock('@/api/admin/modelFingerprints', () => ({
  fingerprints: {
    targets: vi.fn(), start: vi.fn(), state: vi.fn(), cancel: vi.fn(),
    createPlans: vi.fn(), updatePlan: vi.fn(), deletePlan: vi.fn(), deleteModel: vi.fn(), runPlan: vi.fn()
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
  id: 3, account_id: 12, account_name: 'Source A', platform: 'openai', model: 'alias', expected: 'gpt-a', enabled: true,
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
      { id: 12, name: 'Source A', platform: 'openai', models: ['alias', 'second', 'third'] },
      { id: 19, name: 'Source A', platform: 'anthropic', models: [] }
    ])
  })

  it('filters account groups and schedule choices by platform, including legacy history', async () => {
    const models = ['claude-sonnet-4-6', 'claude-opus-4-6']
    vi.mocked(fingerprints.targets).mockResolvedValue([
      { id: 12, name: 'Source A', platform: 'openai', models: ['alias'] },
      { id: 19, name: 'Source A', platform: 'anthropic', models }
    ])
    const { wrapper } = await setup({ history: [
      run, { ...run, id: 'claude', account_id: 19, platform: 'anthropic', model: models[0] },
      { ...run, id: 'removed', account_id: 21 }, { ...run, id: 'removed-claude', account_id: 22, platform: 'anthropic' }
    ] })
    await wrapper.get('[data-testid="platform-openai"]').trigger('click')
    expect(wrapper.findAll('section').map(group => group.attributes('data-account'))).toEqual(['12', '21'])
    await wrapper.get('[data-testid="platform-anthropic"]').trigger('click')
    expect(wrapper.findAll('section').map(group => group.attributes('data-account'))).toEqual(['19', '22'])
    expect(wrapper.get('article').text()).toContain(models[0])
    await wrapper.get('[data-testid="add-plan"]').trigger('click')
    const form = wrapper.get('form')
    expect(form.get('select').findAll('option').map(option => option.attributes('value'))).toEqual(['0', '19'])
    await form.get('select').setValue('19')
    expect(form.text()).toContain('fingerprint.claudeVersion')
    for (const input of form.findAll('input[type="checkbox"]')) await input.setValue(true)
    await form.trigger('submit')
    await flushPromises()
    expect(fingerprints.createPlans).toHaveBeenCalledWith(19, models.map(model => ({ model, expected: '' })), '@every 1h', true)
    await wrapper.get('[data-testid="platform-all"]').trigger('click')
    expect(wrapper.findAll('section')).toHaveLength(4)
  })

  it('disables scheduling and manual checks when no target matches the platform', async () => {
    vi.mocked(fingerprints.targets).mockResolvedValue([{ id: 12, name: 'GPT', platform: 'openai', models: [] }])
    const { wrapper } = await setup({ history: [run] })
    await wrapper.get('[data-testid="platform-anthropic"]').trigger('click')
    expect(wrapper.text()).toContain('fingerprint.noAccounts')
    expect(wrapper.get<HTMLButtonElement>('[data-testid="manual"]').element.disabled).toBe(true)
    expect(wrapper.get<HTMLButtonElement>('[data-testid="add-plan"]').element.disabled).toBe(true)
  })

  it('keeps legacy skipped runs without showing the old scheduling warning', async () => {
    const { wrapper, click } = await setup({ history: [
      { ...run, status: 'failed', scheduled: true, reason: 'unschedulable', completed: 0, candidates: undefined }
    ] })
    expect(wrapper.get('.fp-match').text()).toBe('—')
    await click('fingerprint.details')
    expect(wrapper.get('article select').text()).toContain('fingerprint.scheduled')
    expect(wrapper.get('article').text()).not.toContain('fingerprint.reason.unschedulable')
  })

  it('shows upstream HTTP errors before expanding, and keeps scoring failures distinct', async () => {
    const failed: FingerprintRun = { ...run, status: 'failed', candidates: undefined, completed: 0, reason: 'upstream', http_status: 502 }
    const { wrapper, click } = await setup({ history: [
      failed, { ...failed, id: 'scoring', completed: 3, reason: 'samples', http_status: undefined }
    ] })
    expect(wrapper.get('.fp-match').text()).toContain('fingerprint.reason.upstreamUnavailable · HTTP 502')
    expect(wrapper.get('.fp-match').text()).toContain('fingerprint.current')
    await click('fingerprint.details')
    await wrapper.get('article select').setValue('scoring')
    expect(wrapper.get('article').text()).toContain('fingerprint.reason.samples')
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
    await click('fingerprint.deletePlan')
    expect(fingerprints.deletePlan).not.toHaveBeenCalled()
    await click('common.confirm')
    expect(fingerprints.deletePlan).toHaveBeenCalledWith(3)
    expect(fingerprints.deleteModel).not.toHaveBeenCalled()
  })

  it('confirms row deletion with the account and requested model, and preserves other rows', async () => {
    const others = [{ ...run, id: 'other-model', model: 'second' }, { ...run, id: 'other-account', account_id: 19 }]
    const { wrapper, click } = await setup({ plans: [plan], history: [run, ...others] })
    const remove = () => wrapper.get('[data-account="12"] [data-model="alias"]').findAll('button')
      .find(button => button.text() === 'common.delete')!.trigger('click')
    await remove()
    const dialog = wrapper.get('[role="dialog"]')
    expect(dialog.text()).toContain('fingerprint.confirmDeleteModel')
    expect(dialog.text()).toContain('Source A · #12')
    expect(dialog.text()).toContain('alias')
    expect(fingerprints.deleteModel).not.toHaveBeenCalled()
    await click('common.cancel')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(fingerprints.deleteModel).not.toHaveBeenCalled()
    await remove()
    vi.mocked(fingerprints.state).mockResolvedValue({ ...empty, history: others })
    await click('modelIdentification.confirmDelete')
    expect(fingerprints.deleteModel).toHaveBeenCalledTimes(1)
    expect(fingerprints.deleteModel).toHaveBeenCalledWith(12, 'alias')
    expect(fingerprints.deletePlan).not.toHaveBeenCalled()
    expect(wrapper.find('[data-account="12"] [data-model="alias"]').exists()).toBe(false)
    expect(wrapper.get('[data-account="12"] article').attributes('data-model')).toBe('second')
    await wrapper.get('[data-account="19"] header button').trigger('click')
    expect(wrapper.get('[data-account="19"] article').attributes('data-model')).toBe('alias')
  })

  it('deletes a failed check without a schedule and removes the empty group only on success', async () => {
    const { wrapper, click } = await setup({ history: [{ ...run, status: 'failed', http_status: 502 }] })
    vi.mocked(fingerprints.deleteModel).mockRejectedValueOnce(new Error('busy'))
    await click('common.delete')
    await click('modelIdentification.confirmDelete')
    expect(wrapper.get('[role="alert"]').text()).toContain('fingerprint.deleteFailed')
    expect(wrapper.get('article').attributes('data-model')).toBe('alias')
    await click('common.delete')
    vi.mocked(fingerprints.state).mockResolvedValue(empty)
    await click('modelIdentification.confirmDelete')
    expect(fingerprints.deleteModel).toHaveBeenLastCalledWith(12, 'alias')
    expect(wrapper.find('section').exists()).toBe(false)
    expect(wrapper.text()).toContain('fingerprint.empty')
  })

  it('blocks deletion of the current check but allows deletion of other models', async () => {
    const { wrapper } = await setup({ current: { ...run, status: 'running' }, history: [{ ...run, model: 'second' }] })
    const button = (model: string) => wrapper.get(`[data-model="${model}"]`).findAll('button')
      .find(item => item.text() === 'common.delete')!
    expect(button('alias').attributes('disabled')).toBeDefined()
    expect(button('second').attributes('disabled')).toBeUndefined()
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

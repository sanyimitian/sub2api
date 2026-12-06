import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UpstreamErrorMessageAllowlist from '../UpstreamErrorMessageAllowlist.vue'

const mocks = vi.hoisted(() => ({ getMessageAllowlist: vi.fn(), saveMessageAllowlist: vi.fn(), showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { errorPassthrough: mocks } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
beforeEach(() => vi.resetAllMocks())
const message = '当前请求因上游 CYB 被拒绝'

async function loadedForm() {
  mocks.getMessageAllowlist.mockResolvedValue({ messages: [message] })
  const wrapper = mount(UpstreamErrorMessageAllowlist)
  await flushPromises()
  return wrapper
}

describe('upstream error message allowlist', () => {
  it('loads current values and saves complete messages without splitting commas', async () => {
    const wrapper = await loadedForm()
    expect(wrapper.get('textarea').element.value).toBe(message)
    const bilingual = '该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked, please start a new session'
    mocks.saveMessageAllowlist.mockResolvedValue({ messages: [message, bilingual] })
    await wrapper.get('textarea').setValue(` ${message} \n\n${bilingual}\n${message}`)
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(mocks.saveMessageAllowlist).toHaveBeenCalledWith([message, bilingual])
    expect(wrapper.get('textarea').element.value).toBe(`${message}\n${bilingual}`)
    expect(mocks.showSuccess).toHaveBeenCalledWith('admin.errorPassthrough.allowlist.saved')
  })

  it('explicitly saves an empty array to clear the allowlist', async () => {
    const wrapper = await loadedForm()
    mocks.saveMessageAllowlist.mockResolvedValue({ messages: [] })
    await wrapper.get('textarea').setValue(' \n ')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(mocks.saveMessageAllowlist).toHaveBeenCalledWith([])
  })

  it('prevents accidental clearing after a failed load and supports retry', async () => {
    mocks.getMessageAllowlist.mockRejectedValueOnce(new Error('offline'))
    const wrapper = mount(UpstreamErrorMessageAllowlist)
    await flushPromises()
    expect(wrapper.get('textarea').attributes('disabled')).toBeDefined()
    const save = wrapper.get('button.btn-primary')
    expect(save.attributes('disabled')).toBeDefined()
    await save.trigger('click')
    expect(mocks.saveMessageAllowlist).not.toHaveBeenCalled()
    mocks.getMessageAllowlist.mockResolvedValue({ messages: [message] })
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.get('textarea').element.value).toBe(message)
    expect(save.attributes('disabled')).toBeUndefined()
  })

  it('retains edited text on save failure and prevents duplicate pending saves', async () => {
    const wrapper = await loadedForm()
    let rejectSave!: (reason: Error) => void
    mocks.saveMessageAllowlist.mockImplementation(() => new Promise((_resolve, reject) => { rejectSave = reject }))
    await wrapper.get('textarea').setValue('新的错误')
    await wrapper.get('button').trigger('click')
    await wrapper.get('button').trigger('click')
    expect(mocks.saveMessageAllowlist).toHaveBeenCalledTimes(1)
    expect(wrapper.get('textarea').attributes('disabled')).toBeDefined()
    rejectSave(new Error('offline'))
    await flushPromises()
    expect(wrapper.get('textarea').element.value).toBe('新的错误')
    expect(mocks.showError).toHaveBeenCalledWith('admin.errorPassthrough.allowlist.saveFailed')
    expect(mocks.showSuccess).not.toHaveBeenCalled()
  })

  it('rejects oversized entries before saving', async () => {
    const wrapper = await loadedForm()
    await wrapper.get('textarea').setValue('中'.repeat(2001))
    await wrapper.get('button').trigger('click')
    expect(mocks.saveMessageAllowlist).not.toHaveBeenCalled()
    expect(mocks.showError).toHaveBeenCalledWith('admin.errorPassthrough.allowlist.invalid')
  })
})

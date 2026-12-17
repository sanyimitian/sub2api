import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { afterEach, describe, expect, it, vi } from 'vitest'
import common from '@/i18n/locales/zh/common'
import RegistrationLimitDialog from '../RegistrationLimitDialog.vue'
import { apiClient } from '@/api/client'

vi.mock('@/i18n', () => ({ getLocale: () => 'zh' }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ contactInfo: '客服一 QQ 123456\n客服二 QQ 789123\n客服三qq：3652794549' })
}))

function mountDialog() {
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: common } })
  return mount(RegistrationLimitDialog, { global: { plugins: [i18n], stubs: { teleport: true } } })
}

describe('RegistrationLimitDialog', () => {
  afterEach(() => {
    window.history.replaceState({}, '', '/')
  })

  it('only opens for the daily limit and shows configured contacts', async () => {
    const wrapper = mountDialog()
    for (const reason of ['RATE_LIMITED', 'REGISTRATION_IP_LIMIT']) {
      const adapter = vi.fn().mockRejectedValue({
        config: { url: '/auth/register' },
        response: { status: 429, data: { reason }, headers: {} }
      })
      await expect(apiClient.post('/auth/register', {}, { adapter })).rejects.toMatchObject({ reason })
      await flushPromises()
      expect(wrapper.find('[role="dialog"]').exists()).toBe(reason === 'REGISTRATION_IP_LIMIT')
    }
    expect(wrapper.text()).toContain('当前 IP 地址已超过今日注册数量限制')
    expect(wrapper.text()).toContain('联系管理员代为注册')
    expect(wrapper.text()).toContain('客服一 QQ 123456')
    expect(wrapper.text()).toContain('客服二 QQ 789123')
    expect(wrapper.text()).toContain('客服三qq：3652794549')
    await wrapper.get('button.btn-primary').trigger('click')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it.each(['error', 'error_message'])('handles OAuth redirect %s', (key) => {
    window.history.replaceState({}, '', '/auth/callback#' + key + '=REGISTRATION_IP_LIMIT')
    const wrapper = mountDialog()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
    wrapper.unmount()
  })
})

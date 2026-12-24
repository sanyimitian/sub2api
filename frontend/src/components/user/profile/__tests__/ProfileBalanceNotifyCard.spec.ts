import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import ProfileBalanceNotifyCard from '../ProfileBalanceNotifyCard.vue'

const { sendNotifyEmailCode, verifyNotifyEmail, removeNotifyEmail, getProfile, toggleNotifyEmail, showError, authStore } = vi.hoisted(() => ({
  authStore: { user: { id: 17, balance_notify_extra_emails: [] } },
  sendNotifyEmailCode: vi.fn(),
  verifyNotifyEmail: vi.fn(),
  removeNotifyEmail: vi.fn(),
  getProfile: vi.fn(),
  toggleNotifyEmail: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api', () => ({
  userAPI: { sendNotifyEmailCode, verifyNotifyEmail, removeNotifyEmail, getProfile, toggleNotifyEmail }
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => authStore }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError })
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)

const deferred = () => {
  let resolve!: () => void
  const promise = new Promise<void>((done) => { resolve = done })
  return { promise, resolve }
}

const pendingRows = (wrapper: VueWrapper) => wrapper.findAll('.bg-yellow-50')
const pendingEmails = (wrapper: VueWrapper) => pendingRows(wrapper).map(row => row.get('span').text())

const button = (wrapper: VueWrapper, text: string) =>
  wrapper.findAll('button').find(item => item.text() === text)!

describe('ProfileBalanceNotifyCard', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetAllMocks()
    authStore.user = { id: 17, balance_notify_extra_emails: [] }
    sendNotifyEmailCode.mockResolvedValue({})
    getProfile.mockResolvedValue({ balance_notify_extra_emails: [] })
  })

  afterEach(() => {
    vi.clearAllTimers()
    vi.useRealTimers()
  })

  it('shows the account email as the default recipient without additional verification', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 300, userEmail: ' customer@example.com ' }
    })
    await flushPromises()
    expect((wrapper.get('input[type="email"]').element as HTMLInputElement).value).toBe('')
    expect(wrapper.text()).toContain('profile.balanceNotify.primaryEmail: customer@example.com')
    expect(wrapper.text()).toContain('profile.balanceNotify.extraEmailsHint')
    expect(wrapper.text()).not.toContain('profile.balanceNotify.noPrimaryEmailHint')
    expect(sendNotifyEmailCode).not.toHaveBeenCalled()
    expect(verifyNotifyEmail).not.toHaveBeenCalled()
  })

  it.each(['', '  ', 'user@linuxdo-connect.invalid', 'user@oidc-connect.invalid', 'user@wechat-connect.invalid', ' user@DINGTALK-connect.invalid '])('requires a real notification address for %s', async (userEmail) => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 300, userEmail }
    })
    await flushPromises()
    expect((wrapper.get('input[type="email"]').element as HTMLInputElement).value).toBe('')
    expect(wrapper.text()).toContain('profile.balanceNotify.noPrimaryEmailHint')
    expect(wrapper.text()).not.toContain('profile.balanceNotify.primaryEmail:')
    expect(wrapper.text()).not.toContain('-connect.invalid')
  })

  it('rejects adding the default recipient as an additional email', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 300, userEmail: ' Customer@example.com ' }
    })
    await wrapper.get('input[type="email"]').setValue(' CUSTOMER@EXAMPLE.COM ')
    await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    expect(pendingRows(wrapper)).toHaveLength(0)
    expect(showError).toHaveBeenCalledWith('profile.balanceNotify.emailDuplicate')
    expect(sendNotifyEmailCode).not.toHaveBeenCalled()
  })

  it('keeps an incomplete email editable without occupying a pending slot', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 5, userEmail: '' }
    })
    const input = wrapper.get<HTMLInputElement>('input[type="email"]')
    await input.setValue('new@example')
    await input.trigger('keydown.enter')
    expect(sendNotifyEmailCode).not.toHaveBeenCalled()
    expect(input.element.value).toBe('new@example')
    expect(pendingRows(wrapper)).toHaveLength(0)
    expect(showError).toHaveBeenCalledWith('common.invalidEmail')
  })

  it('shows the disabled account email and updates after reenabling it', async () => {
    const disabled = { email: ' CUSTOMER@EXAMPLE.COM ', disabled: true, verified: true }
    toggleNotifyEmail.mockResolvedValue({ id: 17, balance_notify_extra_emails: [{ ...disabled, disabled: false }] })
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [disabled], systemDefaultThreshold: 300, userEmail: 'customer@example.com' }
    })
    expect(wrapper.text()).toContain('profile.balanceNotify.primaryEmailDisabled')
    expect(wrapper.text()).toContain('profile.balanceNotify.primaryEmailDisabledHint')
    expect(wrapper.text()).not.toContain('profile.balanceNotify.extraEmailsHint')
    await wrapper.findAll('input[type="checkbox"]')[1]!.setValue(true)
    await flushPromises()
    expect(toggleNotifyEmail).toHaveBeenCalledWith(disabled.email, false)
    expect(wrapper.text()).not.toContain('profile.balanceNotify.primaryEmailDisabled')
    expect(wrapper.text()).toContain('profile.balanceNotify.extraEmailsHint')
  })

  it('sends in one step and verifies a six-digit code including leading zeros', async () => {
    const email = 'new@example.com'
    verifyNotifyEmail.mockResolvedValue({ id: 17, balance_notify_extra_emails: [{ email, verified: true, disabled: false }] })
    getProfile.mockRejectedValue(new Error('Refresh failed'))
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 5, userEmail: '' }
    })
    await wrapper.get('input[type="email"]').setValue(email)
    await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    await flushPromises()
    expect(sendNotifyEmailCode.mock.calls).toEqual([[email]])
    const code = wrapper.get('input[autocomplete="one-time-code"]')
    await code.setValue('12abcd')
    await code.trigger('keydown.enter')
    expect(verifyNotifyEmail).not.toHaveBeenCalled()
    await code.setValue('012345')
    await code.trigger('keydown.enter')
    await flushPromises()
    expect(verifyNotifyEmail.mock.calls).toEqual([[email, '012345']])
    expect(getProfile).not.toHaveBeenCalled()
    expect(showError).not.toHaveBeenCalled()
    expect(pendingRows(wrapper)).toHaveLength(0)
    expect(wrapper.text()).toContain('profile.balanceNotify.verified')
    expect(authStore.user.balance_notify_extra_emails).toEqual([{ email, verified: true, disabled: false }])
    expect(vi.getTimerCount()).toBe(0)
  })

  it('keeps the code field available when sending fails and clears the resend timer on removal', async () => {
    sendNotifyEmailCode.mockRejectedValueOnce(new Error('Please wait before resending'))
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 5, userEmail: '' }
    })
    const input = wrapper.get('input[type="email"]')
    await input.setValue('new@example.com')
    await input.trigger('keydown.enter')
    await flushPromises()
    expect(showError).toHaveBeenCalled()
    await wrapper.get('input[autocomplete="one-time-code"]').setValue('123456')
    expect(button(wrapper, 'profile.balanceNotify.verify').attributes('disabled')).toBeUndefined()
    await button(wrapper, 'profile.balanceNotify.resend').trigger('click')
    await flushPromises()
    expect(sendNotifyEmailCode).toHaveBeenCalledTimes(2)
    expect(wrapper.get<HTMLInputElement>('input[autocomplete="one-time-code"]').element.value).toBe('')
    expect(button(wrapper, 'profile.balanceNotify.verify').attributes('disabled')).toBeDefined()
    expect(vi.getTimerCount()).toBe(1)
    await button(wrapper, 'profile.balanceNotify.removeEmail').trigger('click')
    expect(vi.getTimerCount()).toBe(0)
    expect(pendingRows(wrapper)).toHaveLength(0)
  })

  it('preserves the current code if a resend fails and a new code typed while sending', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 5, userEmail: '' }
    })
    await wrapper.get('input[type="email"]').setValue('new@example.com')
    await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    await flushPromises()
    const code = wrapper.get<HTMLInputElement>('input[autocomplete="one-time-code"]')
    await code.setValue('123456')
    await vi.advanceTimersByTimeAsync(60000)
    sendNotifyEmailCode.mockRejectedValueOnce(new Error('Send failed'))
    await button(wrapper, 'profile.balanceNotify.resend').trigger('click')
    await flushPromises()
    expect(code.element.value).toBe('123456')
    const request = deferred()
    sendNotifyEmailCode.mockReturnValueOnce(request.promise)
    await button(wrapper, 'profile.balanceNotify.resend').trigger('click')
    await code.setValue('654321')
    await code.trigger('keydown.enter')
    expect(verifyNotifyEmail).not.toHaveBeenCalled()
    request.resolve()
    await flushPromises()
    expect(code.element.value).toBe('654321')
  })

  it('ignores a send error after the pending email was removed', async () => {
    const request = deferred()
    sendNotifyEmailCode.mockReturnValueOnce(request.promise.then(() => { throw new Error('Send failed') }))
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 5, userEmail: '' }
    })
    await wrapper.get('input[type="email"]').setValue('new@example.com')
    await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    await button(wrapper, 'profile.balanceNotify.removeEmail').trigger('click')
    request.resolve()
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
  })

  it.each(['remove', 'unmount'])('does not start a pending email timer after %s', async (action) => {
    const request = deferred()
    sendNotifyEmailCode.mockReturnValueOnce(request.promise)
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 5, userEmail: '' }
    })
    await wrapper.get('input[type="email"]').setValue('new@example.com')
    await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    expect(wrapper.find('input[autocomplete="one-time-code"]').exists()).toBe(true)
    if (action === 'remove') await button(wrapper, 'profile.balanceNotify.removeEmail').trigger('click')
    else wrapper.unmount()

    request.resolve()
    await flushPromises()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('does not start a saved email timer after unmount', async () => {
    const request = deferred()
    sendNotifyEmailCode.mockReturnValueOnce(request.promise)
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: {
        enabled: true, threshold: null, systemDefaultThreshold: 5, userEmail: '',
        extraEmails: [{ email: 'saved@example.com', disabled: false, verified: false }]
      }
    })
    await button(wrapper, 'profile.balanceNotify.verify').trigger('click')
    wrapper.unmount()
    request.resolve()
    await flushPromises()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('verifies a saved address and handles a null list after removing it', async () => {
    const email = 'saved@example.com'
    verifyNotifyEmail.mockResolvedValue({ id: 17, balance_notify_extra_emails: [{ email, disabled: false, verified: true }] })
    removeNotifyEmail.mockResolvedValue({ id: 17, balance_notify_extra_emails: null })
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: {
        enabled: true, threshold: null, systemDefaultThreshold: 5, userEmail: '',
        extraEmails: [{ email, disabled: false, verified: false }]
      }
    })
    await button(wrapper, 'profile.balanceNotify.verify').trigger('click')
    await flushPromises()
    await wrapper.get('input[maxlength="6"]').setValue('012345')
    await button(wrapper, 'profile.balanceNotify.verify').trigger('click')
    await flushPromises()
    expect(verifyNotifyEmail.mock.calls).toEqual([[email, '012345']])
    expect(wrapper.text()).toContain('profile.balanceNotify.verified')
    await button(wrapper, 'profile.balanceNotify.removeEmail').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain(email)
    expect(showError).not.toHaveBeenCalled()
    expect(getProfile).not.toHaveBeenCalled()
  })

  it.each([true, false])('queues verification without losing entries when first success is %s', async (firstSucceeds) => {
    const emails = ['first@example.com', 'second@example.com', 'third@example.com']
    const requests = [deferred(), deferred()]
    const saved: string[] = []
    verifyNotifyEmail.mockImplementation(async (email: string) => {
      await requests[emails.indexOf(email)]!.promise
      if (email === emails[0] && !firstSucceeds) throw new Error('Invalid code')
      saved.push(email)
      return { id: 17, balance_notify_extra_emails: saved.map(email => ({ email, verified: true, disabled: false })) }
    })
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { enabled: true, threshold: null, extraEmails: [], systemDefaultThreshold: 5, userEmail: '' }
    })

    for (const email of emails) {
      await wrapper.get('input[type="email"]').setValue(email)
      await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    }
    await flushPromises()
    for (const row of pendingRows(wrapper)) {
      await row.get('input').setValue('123456')
    }
    for (const row of pendingRows(wrapper).slice(0, 2)) {
      await row.findAll('button').find(item => item.text() === 'profile.balanceNotify.verify')!.trigger('click')
    }
    await flushPromises()
    expect(verifyNotifyEmail.mock.calls).toEqual([[emails[0], '123456']])

    requests[0]!.resolve()
    await flushPromises()
    expect(verifyNotifyEmail.mock.calls).toEqual(emails.slice(0, 2).map(email => [email, '123456']))
    expect(pendingEmails(wrapper)).toEqual(firstSucceeds ? emails.slice(1) : emails)

    requests[1]!.resolve()
    await flushPromises()
    expect(pendingEmails(wrapper)).toEqual(firstSucceeds ? [emails[2]] : [emails[0], emails[2]])
    expect((pendingRows(wrapper)[0]!.get('input').element as HTMLInputElement).value).toBe('123456')
    expect(getProfile).not.toHaveBeenCalled()
    expect(authStore.user.balance_notify_extra_emails).toHaveLength(firstSucceeds ? 2 : 1)
    expect(wrapper.find('input[type="email"]').exists()).toBe(false)
  })
})

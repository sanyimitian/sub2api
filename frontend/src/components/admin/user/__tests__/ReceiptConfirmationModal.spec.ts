import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import ReceiptConfirmationModal from '../ReceiptConfirmationModal.vue'

const mocks = vi.hoisted(() => ({
  getManualRechargeStats: vi.fn(),
  confirmManualRecharge: vi.fn(),
  updateReceiptBindings: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { users: mocks } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const recipients = ['鹏', '翔', '杰'].map((recipient, i) => ({ recipient, email: `staff${i}@example.org` }))
const record = {
  user_id: 7, user_email: 'user@example.org', amount: 10, platform: 'wechat',
  created_at: '2026-12-01T04:00:00Z', auto_confirm_at: '2026-12-04T04:00:00Z'
}
const stats = {
  recipients, viewer_recipient: '鹏', total: 4, amount: 40,
  items: [
    { ...record, id: 8, recipient: '鹏', receipt_status: 'pending' },
    { ...record, id: 9, recipient: '杰', receipt_status: 'pending' },
    { ...record, id: 10, recipient: '鹏', receipt_status: 'auto' },
    { ...record, id: 11, recipient: '鹏', receipt_status: 'manual' }
  ]
}

async function open() {
  const wrapper = mount(ReceiptConfirmationModal, {
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /></div>' },
        ConfirmDialog: {
          props: ['show'], emits: ['confirm'],
          template: '<button v-if="show" id="confirm" @click="$emit(\'confirm\')">OK</button>'
        },
        Icon: true
      }
    }
  })
  await flushPromises()
  return wrapper
}

enableAutoUnmount(afterEach)
afterEach(() => { vi.useRealTimers() })
beforeEach(() => {
  vi.resetAllMocks()
  mocks.getManualRechargeStats.mockResolvedValue(stats)
})

describe('ReceiptConfirmationModal', () => {
  it('only offers confirmation on the signed-in recipient’s pending records', async () => {
    const wrapper = await open()
    expect(wrapper.text()).toContain('admin.users.receiptStates.auto')
    expect(wrapper.text()).toContain('admin.users.receiptStates.manual')
    const buttons = wrapper.findAll('button').filter(b => b.text() === 'admin.users.confirmReceipt')
    expect(buttons).toHaveLength(1)
    await buttons[0].trigger('click')
    expect(mocks.confirmManualRecharge).not.toHaveBeenCalled()
    await wrapper.get('#confirm').trigger('click')
    await flushPromises()
    expect(mocks.confirmManualRecharge).toHaveBeenCalledWith(8)
    expect(mocks.getManualRechargeStats).toHaveBeenCalledTimes(2)
  })

  it('lets unbound admins filter receipts and configure the bindings without confirming', async () => {
    mocks.getManualRechargeStats.mockResolvedValue({ ...stats, viewer_recipient: '' })
    const wrapper = await open()
    expect(wrapper.text()).not.toContain('admin.users.confirmReceipt')
    await wrapper.get('select').setValue('翔')
    await flushPromises()
    await wrapper.findAll('button').find(b => b.text() === 'admin.users.receiptStates.pending')!.trigger('click')
    await flushPromises()
    expect(mocks.getManualRechargeStats).toHaveBeenLastCalledWith({
      receipt_status: 'pending', recipient: '翔', page: 1, page_size: 20
    })
    await wrapper.findAll('button').find(b => b.text() === 'admin.users.receiptConfig')!.trigger('click')
    await wrapper.get('input').setValue('new@example.org')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.updateReceiptBindings).toHaveBeenCalledWith(recipients.map((b, i) => ({
      ...b, previous_email: b.email, email: i === 0 ? 'new@example.org' : b.email
    })))
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('refreshes stale records after a concurrent confirmation', async () => {
    const wrapper = await open()
    mocks.confirmManualRecharge.mockRejectedValueOnce(new Error('Already credited'))
    mocks.getManualRechargeStats.mockResolvedValueOnce({ ...stats, items: [], total: 0 })
    await wrapper.findAll('button').find(b => b.text() === 'admin.users.confirmReceipt')!.trigger('click')
    await wrapper.get('#confirm').trigger('click')
    await flushPromises()
    expect(mocks.showError).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain('admin.users.noRecharges')
  })

  it('retries the first page after a failed filter change on page two', async () => {
    mocks.getManualRechargeStats.mockResolvedValue({ ...stats, total: 45 })
    const wrapper = await open()
    await wrapper.get('[aria-label="admin.users.receiptNext"]').trigger('click')
    await flushPromises()
    mocks.getManualRechargeStats.mockRejectedValueOnce(new Error('offline'))
    await wrapper.get('select').setValue('杰')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('offline')
    await wrapper.get('[aria-label="common.refresh"]').trigger('click')
    await flushPromises()
    expect(mocks.getManualRechargeStats).toHaveBeenLastCalledWith(expect.objectContaining({ recipient: '杰', page: 1 }))
  })

  it('refreshes automatic credits without interrupting binding edits', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const wrapper = await open()
    mocks.getManualRechargeStats.mockResolvedValue({ ...stats, items: [{ ...stats.items[0], receipt_status: 'auto' }] })
    await vi.advanceTimersByTimeAsync(60_000)
    await flushPromises()
    expect(wrapper.text()).not.toContain('admin.users.confirmReceipt')
    await wrapper.findAll('button').find(b => b.text() === 'admin.users.receiptConfig')!.trigger('click')
    await wrapper.get('input').setValue('draft@example.org')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(mocks.getManualRechargeStats).toHaveBeenCalledTimes(2)
    expect(wrapper.get('input').element.value).toBe('draft@example.org')
  })
})

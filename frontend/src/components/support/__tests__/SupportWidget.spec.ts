import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import SupportWidget from '../SupportWidget.vue'
import { defineComponent, onBeforeUnmount, ref } from 'vue'
import type { SupportDraft } from '@/api/support'

const { auth, api, showInfo } = vi.hoisted(() => ({
  auth: { isAuthenticated: true, isAdmin: false, user: { id: 7 } },
  api: { unread: vi.fn(), inbox: vi.fn(), presence: vi.fn() }, showInfo: vi.fn(),
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showInfo }) }))
vi.mock('@/api/support', async original => ({ ...await original<typeof import('@/api/support')>(), supportAPI: api }))
vi.mock('vue-i18n', async original => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
let wrapper: VueWrapper | undefined
const ThreadStub = defineComponent({
  props: ['user', 'initialDraft'], emits: ['draft', 'changed'],
  setup(props, { emit }) {
    const draft = ref((props.initialDraft as SupportDraft | undefined)?.text || '')
    onBeforeUnmount(() => emit('draft', props.user, { text: draft.value }))
    return { draft }
  }, template: '<textarea v-model="draft" class="draft" />',
})
function conversation(user: number, unread = 0) { return { user_id: user, email: `user${user}@example.com`, preview: 'help', unread, last_message_id: user, last_message_at: new Date(1700000000000 - user * 1000).toISOString() } }
function deferred<T>() { let resolve!: (value: T) => void; return { promise: new Promise<T>(done => { resolve = done }), resolve: (value: T) => resolve(value) } }
async function open() {
  wrapper = mount(SupportWidget, { global: { stubs: { Teleport: true, SupportThread: ThreadStub, RouterLink: { template: '<a><slot /></a>' } } } })
  await flushPromises(); return wrapper
}
beforeEach(() => {
  vi.useFakeTimers(); vi.clearAllMocks(); localStorage.removeItem('support-button-position')
  auth.isAuthenticated = true; auth.isAdmin = false; api.unread.mockResolvedValue({ count: 0, latest_id: 0 }); api.inbox.mockResolvedValue({ items: [], has_more: false })
  api.presence.mockReset().mockResolvedValue({ online: true })
  HTMLElement.prototype.setPointerCapture = vi.fn(); HTMLElement.prototype.hasPointerCapture = vi.fn(() => false)
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.useRealTimers(); vi.restoreAllMocks() })
describe('floating support widget', () => {
  it('offers sign-in to guests without querying private endpoints', async () => {
    auth.isAuthenticated = false
    const view = await open(); await view.get('.support-fab').trigger('click')
    expect(view.text()).toContain('support.loginHint'); expect(api.unread).not.toHaveBeenCalled()
  })
  it('keeps the conversation mounted when minimized', async () => {
    const view = await open(); await view.get('.support-fab').trigger('click')
    await view.get('.draft').setValue('unsent message')
    await view.get('.support-header button').trigger('click'); await view.get('.support-fab').trigger('click')
    expect((view.get('.draft').element as HTMLTextAreaElement).value).toBe('unsent message')
  })
  it('shows admin unread reminders once per new message and opens the inbox', async () => {
    auth.isAdmin = true; api.unread.mockResolvedValue({ count: 2, latest_id: 12 })
    api.inbox.mockResolvedValue({ items: [{ user_id: 7, email: 'user@example.com', preview: 'help', unread: 2, last_message_at: '2026-12-06T10:00:00Z' }], has_more: false })
    const view = await open(); expect(view.get('.support-badge').text()).toBe('2'); expect(showInfo).toHaveBeenCalledOnce()
    await vi.advanceTimersByTimeAsync(15000); expect(showInfo).toHaveBeenCalledOnce()
    await view.get('.support-fab').trigger('click'); await flushPromises(); expect(view.text()).toContain('user@example.com')
    await view.get('.support-conversation').trigger('click'); expect(view.get('.support-recipient').text()).toContain('user@example.com')
  })
  it('only checks the open admin conversation, on selection and every two minutes', async () => {
    auth.isAdmin = true
    api.inbox.mockResolvedValue({ items: [conversation(7), conversation(8)], has_more: false })
    const view = await open()
    await view.get('.support-fab').trigger('click'); await flushPromises()
    await vi.advanceTimersByTimeAsync(120000)
    expect(api.presence).not.toHaveBeenCalled()
    await view.findAll('.support-conversation')[0].trigger('click'); await flushPromises()
    expect(api.presence).toHaveBeenCalledWith(7, expect.any(AbortSignal))
    expect(view.get('.support-recipient .support-presence').text()).toBe('support.online')
    api.presence.mockResolvedValue({ online: false })
    await vi.advanceTimersByTimeAsync(119999)
    expect(api.presence).toHaveBeenCalledOnce()
    await vi.advanceTimersByTimeAsync(1)
    expect(api.presence).toHaveBeenCalledTimes(2)
    expect(view.get('.support-presence').text()).toBe('support.customerOffline')
    await view.get('.support-header button').trigger('click')
    await vi.advanceTimersByTimeAsync(240000)
    expect(api.presence).toHaveBeenCalledTimes(2)
    await view.get('.support-fab').trigger('click'); await flushPromises()
    expect(api.presence).toHaveBeenCalledTimes(3)
    await view.get('.support-recipient button').trigger('click')
    await vi.advanceTimersByTimeAsync(240000)
    expect(api.presence.mock.calls.map(([id]) => id)).toEqual([7, 7, 7])
    expect(api.unread.mock.calls.some(([, , heartbeat]) => heartbeat)).toBe(false)
  })
  it('cancels the previous customer lookup and treats failed checks as unknown', async () => {
    auth.isAdmin = true
    api.inbox.mockResolvedValue({ items: [conversation(7), conversation(8)], has_more: false })
    const pending = deferred<{ online: boolean }>()
    api.presence.mockReturnValueOnce(pending.promise).mockRejectedValueOnce(new Error('offline'))
    const view = await open(); await view.get('.support-fab').trigger('click'); await flushPromises()
    const rows = view.findAll('.support-conversation')
    await rows[0].trigger('click'); await rows[1].trigger('click'); await flushPromises()
    expect(api.presence.mock.calls[0][1].aborted).toBe(true)
    pending.resolve({ online: false }); await flushPromises()
    expect(view.get('.support-presence').text()).toBe('support.presenceUnknown')
    await vi.advanceTimersByTimeAsync(120000)
    expect(api.presence.mock.calls.map(([id]) => id)).toEqual([7, 8, 8])
    expect(view.get('.support-presence').text()).toBe('support.online')
  })
  it('pauses presence checks in the background and resumes only when due', async () => {
    auth.isAdmin = true
    api.inbox.mockResolvedValue({ items: [conversation(7)], has_more: false })
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    const view = await open(); await view.get('.support-fab').trigger('click'); await flushPromises()
    await view.get('.support-conversation').trigger('click'); await flushPromises()
    visibility.mockReturnValue('hidden'); document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(30000)
    visibility.mockReturnValue('visible'); document.dispatchEvent(new Event('visibilitychange'))
    expect(api.presence).toHaveBeenCalledOnce()
    visibility.mockReturnValue('hidden'); document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(240000)
    expect(api.presence).toHaveBeenCalledOnce()
    visibility.mockReturnValue('visible'); document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(api.presence).toHaveBeenCalledTimes(2)
  })
  it('piggybacks customer heartbeats on foreground polls at most once per two minutes', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    const view = await open()
    const heartbeats = () => api.unread.mock.calls.filter(([, , heartbeat]) => heartbeat)
    expect(heartbeats()).toHaveLength(1)
    await view.get('.support-fab').trigger('click'); await flushPromises()
    await vi.advanceTimersByTimeAsync(119999)
    expect(heartbeats()).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(heartbeats()).toHaveLength(2)
    visibility.mockReturnValue('hidden'); document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(240000)
    expect(heartbeats()).toHaveLength(2)
    expect(api.presence).not.toHaveBeenCalled()
  })
  it('clamps a stored floating position to the current viewport', async () => {
    localStorage.setItem('support-button-position', JSON.stringify({ right: 99999, bottom: -100 }))
    const view = await open(); const style = view.get('.support-fab').attributes('style')
    expect(style).toContain('bottom: 8px'); expect(style).toContain(`right: ${window.innerWidth - 144}px`)
  })
  it('drags without opening the window and persists the new position', async () => {
    const view = await open(); const fab = view.get('.support-fab')
    await fab.trigger('pointerdown', { button: 0, pointerId: 1, clientX: 500, clientY: 500 })
    await fab.trigger('pointermove', { pointerId: 1, clientX: 400, clientY: 400 })
    await fab.trigger('pointerup', { pointerId: 1 })
    fab.element.dispatchEvent(new MouseEvent('click', { detail: 1, bubbles: true })); await flushPromises(); expect(fab.attributes('aria-expanded')).toBe('false')
    expect(JSON.parse(localStorage.getItem('support-button-position') || '{}')).toEqual({ right: 124, bottom: 124 })
    fab.element.dispatchEvent(new MouseEvent('click', { detail: 0, bubbles: true })); await flushPromises(); expect(fab.attributes('aria-expanded')).toBe('true')
  })
  it('keeps separate drafts when switching between customers and back to the list', async () => {
    auth.isAdmin = true; api.inbox.mockResolvedValue({ items: [conversation(7), conversation(8)], has_more: false })
    const view = await open(); await view.get('.support-fab').trigger('click'); await flushPromises()
    const rows = view.findAll('.support-conversation')
    await rows[0].trigger('click'); await view.get('.draft').setValue('customer seven')
    await rows[1].trigger('click'); expect((view.get('.draft').element as HTMLTextAreaElement).value).toBe('')
    await view.get('.draft').setValue('customer eight'); await rows[0].trigger('click')
    expect((view.get('.draft').element as HTMLTextAreaElement).value).toBe('customer seven')
    await view.get('.support-recipient button').trigger('click'); await rows[1].trigger('click')
    expect((view.get('.draft').element as HTMLTextAreaElement).value).toBe('customer eight')
  })
  it('refreshes customer badges when another administrator reads messages', async () => {
    auth.isAdmin = true; api.unread.mockResolvedValue({ count: 2, latest_id: 12 })
    api.inbox.mockResolvedValue({ items: [conversation(7, 2)], has_more: false })
    const view = await open(); await view.get('.support-fab').trigger('click'); await flushPromises()
    expect(view.get('.support-conversation b').text()).toBe('2')
    api.unread.mockResolvedValue({ count: 0, latest_id: 0 }); api.inbox.mockResolvedValue({ items: [conversation(7)], has_more: false })
    await vi.advanceTimersByTimeAsync(15000); await flushPromises()
    expect(view.find('.support-conversation b').exists()).toBe(false); expect(view.find('.support-badge').exists()).toBe(false)
  })
  it('keeps loaded customer pages after unread refreshes', async () => {
    auth.isAdmin = true
    const items = Array.from({ length: 60 }, (_, i) => conversation(i + 1))
    api.inbox.mockImplementation(async (offset: number) => ({ items: items.slice(offset, offset + 50), has_more: offset + 50 < items.length }))
    const view = await open(); await view.get('.support-fab').trigger('click'); await flushPromises()
    await view.get('.support-more').trigger('click'); await flushPromises()
    expect(view.findAll('.support-conversation')).toHaveLength(60)
    await vi.advanceTimersByTimeAsync(15000); await flushPromises()
    expect(view.findAll('.support-conversation')).toHaveLength(60)
    expect(view.find('.support-more').exists()).toBe(false)
  })
  it('rechecks unread counts when a read completes during a pending count request', async () => {
    const view = await open(); await view.get('.support-fab').trigger('click'); await flushPromises()
    const pending = deferred<{ count: number; latest_id: number }>(); api.unread.mockReturnValueOnce(pending.promise)
    await vi.advanceTimersByTimeAsync(15000)
    view.findComponent(ThreadStub).vm.$emit('changed'); await flushPromises()
    pending.resolve({ count: 1, latest_id: 10 }); await flushPromises()
    expect(view.find('.support-badge').exists()).toBe(false)
  })
  it('notifies about late commits in another conversation with an older message ID', async () => {
    auth.isAdmin = true; api.unread.mockResolvedValue({ count: 1, latest_id: 20 })
    await open(); expect(showInfo).toHaveBeenCalledOnce()
    api.unread.mockResolvedValue({ count: 2, latest_id: 20 })
    await vi.advanceTimersByTimeAsync(15000); expect(showInfo).toHaveBeenCalledTimes(2)
  })
  it('does not restart polling after an unmounted widget request settles', async () => {
    const pending = deferred<{ count: number; latest_id: number }>(); api.unread.mockReturnValueOnce(pending.promise)
    const view = await open(); view.unmount(); wrapper = undefined
    pending.resolve({ count: 0, latest_id: 0 }); await flushPromises(); await vi.advanceTimersByTimeAsync(30000)
    expect(api.unread).toHaveBeenCalledOnce(); expect(vi.getTimerCount()).toBe(0)
  })
})

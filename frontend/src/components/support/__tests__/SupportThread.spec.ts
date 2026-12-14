import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import SupportThread from '../SupportThread.vue'
import { type SupportMessage, type SupportPage } from '@/api/support'
import { SupportImageError } from '@/utils/supportImage'

const { api, prepare } = vi.hoisted(() => ({ api: { messages: vi.fn(), read: vi.fn(), send: vi.fn() }, prepare: vi.fn() }))
vi.mock('@/api/support', async original => ({ ...await original<typeof import('@/api/support')>(), supportAPI: api }))
vi.mock('@/utils/supportImage', async original => ({ ...await original<typeof import('@/utils/supportImage')>(), prepareSupportImage: prepare }))
vi.mock('vue-i18n', async original => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => [key, ...Object.values(values || {})].join(' ') }),
}))
let wrapper: VueWrapper | undefined
function message(id: number, extra: Partial<SupportMessage> = {}): SupportMessage { return { id, from_admin: false, text: `message ${id}`, has_image: false, image_id: '', created_at: '2026-12-06T10:00:00Z', ...extra } }
function deferred<T>() { let resolve!: (v: T) => void; return { promise: new Promise<T>(done => { resolve = done }), resolve: (value: T) => resolve(value) } }
async function open(admin = false) { wrapper = mount(SupportThread, { props: { admin, user: 7, active: true }, global: { stubs: { SupportImage: true } } }); await flushPromises(); return wrapper }
beforeEach(() => {
  vi.useFakeTimers(); vi.clearAllMocks()
  api.messages.mockResolvedValue({ items: [], has_more: false }); api.read.mockResolvedValue({}); api.send.mockResolvedValue(message(1))
  prepare.mockReset().mockImplementation(async (file: File) => file)
  Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => 'blob:preview') })
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() })
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.useRealTimers(); vi.restoreAllMocks() })

describe('support conversation', () => {
  it('only labels admin replies and keeps each author with the correct message', async () => {
    api.messages.mockResolvedValueOnce({ items: [
      message(2),
      message(3, { from_admin: true, admin_sender: { id: 8, email: 'alex@example.com' } }),
      message(4, { from_admin: true, text: '', has_image: true, image_id: 'photo', admin_sender: { id: 9, email: 'lin@example.com' } }),
    ], has_more: true })
    const view = await open(true)
    const articles = view.findAll('article')
    expect(articles[0].find('.support-reply-author').exists()).toBe(false)
    expect(articles[1].get('.support-reply-author').text()).toContain('alex@example.com')
    expect(articles[2].get('.support-reply-author').text()).toContain('lin@example.com')
    expect(articles[1].get('.support-bubble').text()).toBe('message 3')

    api.messages.mockResolvedValueOnce({ items: [message(1, { from_admin: true, admin_sender: { id: 6 } })], has_more: false })
    await view.get('.support-older').trigger('click'); await flushPromises()
    expect(view.get('.support-reply-author').text()).toContain('support.adminById 6')
    api.messages.mockResolvedValueOnce({ items: [message(5, { from_admin: true })], has_more: false })
    await vi.advanceTimersByTimeAsync(3000)
    expect(view.findAll('.support-reply-author').at(-1)?.text()).toContain('support.unknownAdmin')
  })
  it('shows the signed-in author immediately after an admin sends a reply', async () => {
    const view = await open(true)
    api.send.mockResolvedValueOnce(message(1, { from_admin: true, admin_sender: { id: 9, email: 'lin@example.com' } }))
    await view.get('textarea').setValue('message 1')
    await view.get('form').trigger('submit'); await flushPromises()
    expect(view.get('.support-reply-author').text()).toContain('lin@example.com')
  })
  it('never renders a reply author on the customer side, even if supplied', async () => {
    api.messages.mockResolvedValueOnce({ items: [
      message(1, { from_admin: true, admin_sender: { id: 99, email: 'internal@example.com' } }),
      message(2, { from_admin: true, has_image: true, admin_sender: { id: 44 } }),
    ], has_more: false })
    const view = await open()
    expect(view.find('.support-reply-author').exists()).toBe(false)
    expect(view.html()).not.toContain('internal@example.com')
    expect(view.get('.support-message-text').text()).toBe('message 1')
    expect(view.findAll('time')).toHaveLength(2)
  })
  it('粘贴不合格图片时保留原附件和文字草稿', async () => {
    const view = await open()
    const original = new File(['original'], '原图.png', { type: 'image/png' })
    await view.get('textarea').setValue('原始说明')
    await view.get('textarea').trigger('paste', { clipboardData: { files: [original] } }); await flushPromises()
    prepare.mockRejectedValueOnce(new SupportImageError('imageTooLarge'))
    await view.get('textarea').trigger('paste', { clipboardData: { files: [new File(['large'], '大图.png', { type: 'image/png' })] } }); await flushPromises()
    expect(view.get('[role="alert"]').text()).toContain('support.imageTooLarge')
    expect(view.get('.support-file').text()).toContain('原图.png')
    expect(URL.revokeObjectURL).not.toHaveBeenCalled()
    await view.get('form').trigger('submit'); await flushPromises()
    expect(api.send).toHaveBeenCalledWith(false, 7, expect.any(String), '原始说明', original, expect.any(AbortSignal))
  })
  it('新图片处理完成后才替换原预览，避免提前丢失附件', async () => {
    const view = await open()
    vi.mocked(URL.createObjectURL).mockReturnValueOnce('blob:original').mockReturnValueOnce('blob:next')
    const original = new File(['original'], '原图.png', { type: 'image/png' })
    const next = new File(['next'], '新图.png', { type: 'image/png' })
    await view.get('textarea').trigger('paste', { clipboardData: { files: [original] } }); await flushPromises()
    const pending = deferred<File>(); prepare.mockReturnValueOnce(pending.promise)
    await view.get('textarea').trigger('paste', { clipboardData: { files: [next] } })
    expect(view.get('.support-file img').attributes('src')).toBe('blob:original')
    expect(view.get('.support-file .image-attachment-remove').attributes('disabled')).toBeDefined()
    expect(URL.revokeObjectURL).not.toHaveBeenCalled()
    pending.resolve(next); await flushPromises()
    expect(view.get('.support-file img').attributes('src')).toBe('blob:next')
    expect(URL.revokeObjectURL).toHaveBeenCalledOnce()
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:original')
  })
  it.each(['files', 'items'])('粘贴图片后预览并发送，同时保留上传按钮（%s）', async source => {
    const view = await open()
    const image = new File(['pixels'], '截图.png', { type: 'image/png' })
    const clipboardData = { files: source === 'files' ? [image] : [], items: [{ kind: 'file', type: image.type, getAsFile: () => image }] }
    await view.get('textarea').setValue('请看截图')
    await view.get('textarea').trigger('paste', { clipboardData }); await flushPromises()
    expect(prepare).toHaveBeenCalledOnce()
    expect(prepare).toHaveBeenCalledWith(image, expect.any(AbortSignal))
    expect(view.get('.support-file img').attributes('src')).toBe('blob:preview')
    const click = vi.spyOn(view.get('input[type="file"]').element as HTMLInputElement, 'click')
    await view.get('.support-attach').trigger('click'); expect(click).toHaveBeenCalledOnce()
    expect(api.send).not.toHaveBeenCalled()
    await view.get('form').trigger('submit'); await flushPromises()
    expect(api.send).toHaveBeenCalledWith(false, 7, expect.any(String), '请看截图', image, expect.any(AbortSignal))
  })
  it('粘贴文字或非图片文件不拦截默认粘贴，也不清除已有图片', async () => {
    const view = await open()
    const image = new File(['pixels'], '截图.png', { type: 'image/png' })
    await view.get('textarea').trigger('paste', { clipboardData: { files: [image] } }); await flushPromises()
    for (const files of [[], [new File(['text'], 'notes.txt', { type: 'text/plain' })]]) {
      const event = new Event('paste', { bubbles: true, cancelable: true })
      Object.defineProperty(event, 'clipboardData', { value: { files, items: [], getData: () => '文字' } })
      view.get('textarea').element.dispatchEvent(event)
      expect(event.defaultPrevented).toBe(false)
    }
    expect(prepare).toHaveBeenCalledOnce()
    expect(view.get('.support-file').text()).toContain('截图.png')
  })
  it('图片处理中不会因再次粘贴而替换附件', async () => {
    const pending = deferred<File>(); prepare.mockReturnValueOnce(pending.promise)
    const view = await open()
    const image = new File(['pixels'], '截图.png', { type: 'image/png' })
    await view.get('textarea').trigger('paste', { clipboardData: { files: [image] } })
    await view.get('textarea').trigger('paste', { clipboardData: { files: [image] } })
    expect(prepare).toHaveBeenCalledOnce()
    pending.resolve(image); await flushPromises()
  })
  it('sends text and preserves message contents as plain text', async () => {
    api.messages.mockResolvedValueOnce({ items: [message(1, { text: '<img src=x onerror=alert(1)>' })], has_more: false })
    const view = await open()
    expect(view.get('.support-message-text').text()).toBe('<img src=x onerror=alert(1)>')
    expect(view.find('.support-message-text img').exists()).toBe(false)
    await view.get('textarea').setValue('Need help')
    api.send.mockResolvedValue(message(2, { text: 'Need help' }))
    await view.get('form').trigger('submit'); await flushPromises()
    expect(api.send).toHaveBeenCalledWith(false, 7, expect.any(String), 'Need help', undefined, expect.any(AbortSignal))
    expect((view.get('textarea').element as HTMLTextAreaElement).value).toBe('')
    expect(view.text()).toContain('Need help')
  })
  it('keeps draft and idempotency key after a network failure', async () => {
    const view = await open(); await view.get('textarea').setValue('retry this')
    api.send.mockRejectedValueOnce({ message: 'Network failed' })
    await view.get('form').trigger('submit'); await flushPromises()
    const id = api.send.mock.calls[0][2]
    expect(view.get('[role="alert"]').text()).toContain('Network failed')
    expect((view.get('textarea').element as HTMLTextAreaElement).value).toBe('retry this')
    await view.get('form').trigger('submit'); await flushPromises()
    expect(api.send.mock.calls[1][2]).toBe(id)
  })
  it('blocks empty, overlong and concurrent submissions including Enter', async () => {
    const view = await open(); await view.get('form').trigger('submit'); expect(api.send).not.toHaveBeenCalled()
    await view.get('textarea').setValue('x'.repeat(4001)); await view.get('textarea').trigger('keydown', { key: 'Enter' }); expect(api.send).not.toHaveBeenCalled()
    await view.get('textarea').setValue('valid')
    const pending = deferred<SupportMessage>(); api.send.mockReturnValue(pending.promise)
    await view.get('form').trigger('submit'); await view.get('textarea').trigger('keydown', { key: 'Enter' }); expect(api.send).toHaveBeenCalledOnce()
    pending.resolve(message(2)); await flushPromises()
  })
  it('shows preprocessing errors and sends the prepared image, releasing preview URLs', async () => {
    const view = await open()
    const input = view.get('input[type="file"]')
    async function choose(file: File) { Object.defineProperty(input.element, 'files', { configurable: true, value: [file] }); await input.trigger('change'); await flushPromises() }
    prepare.mockRejectedValueOnce(new SupportImageError('invalidImage'))
    await choose(new File(['svg'], 'x.svg', { type: 'image/svg+xml' })); expect(view.text()).toContain('support.invalidImage')
    prepare.mockRejectedValueOnce(new SupportImageError('imageTooLarge'))
    await choose(new File(['large'], 'x.png', { type: 'image/png' })); expect(view.find('.support-file').exists()).toBe(false)
    expect(view.text()).toContain('support.imageTooLarge')
    const valid = new File(['processed'], 'ok.webp', { type: 'image/webp' })
    prepare.mockResolvedValueOnce(valid)
    await choose(new File(['original'], 'ok.png', { type: 'image/png' })); expect(view.get('.support-file').text()).toContain('ok.webp')
    await view.get('form').trigger('submit'); await flushPromises()
    expect(api.send).toHaveBeenCalledWith(false, 7, expect.any(String), '', valid, expect.any(AbortSignal))
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:preview')
  })
  it('blocks sending while an image is being prepared and cancels its preview after unmount', async () => {
    const pending = deferred<File>(); prepare.mockReturnValueOnce(pending.promise)
    const view = await open(); await view.get('textarea').setValue('caption')
    const input = view.get('input[type="file"]')
    const original = new File(['original'], 'ok.png', { type: 'image/png' })
    Object.defineProperty(input.element, 'files', { configurable: true, value: [original] }); await input.trigger('change')
    expect(view.get('[role="status"]').text()).toBe('support.preparingImage')
    expect(view.get('.support-send').attributes('disabled')).toBeDefined()
    await view.get('textarea').trigger('keydown', { key: 'Enter' }); await view.get('form').trigger('submit')
    expect(api.send).not.toHaveBeenCalled()
    const signal = prepare.mock.calls[0][1] as AbortSignal
    view.unmount(); wrapper = undefined; expect(signal.aborted).toBe(true)
    pending.resolve(original); await flushPromises(); expect(URL.createObjectURL).not.toHaveBeenCalled()
  })
  it('does not skip or acknowledge unseen incoming messages when send and polling overlap', async () => {
    api.messages.mockResolvedValueOnce({ items: [message(10)], has_more: false })
    const view = await open()
    const incoming = deferred<SupportPage>(); api.messages.mockReturnValueOnce(incoming.promise)
    await vi.advanceTimersByTimeAsync(3000)
    api.send.mockResolvedValueOnce(message(12, { text: 'reply' }))
    await view.get('textarea').setValue('reply'); await view.get('form').trigger('submit'); await flushPromises()
    await view.get('.support-messages').trigger('scroll'); await flushPromises()
    expect(api.read.mock.calls.map(c => c[2])).not.toContain(12)
    incoming.resolve({ items: [message(11, { from_admin: true, text: 'incoming' })], has_more: false }); await flushPromises()
    expect(view.text()).toContain('incoming'); expect(view.text()).toContain('reply')
    expect(api.read.mock.calls.at(-1)?.[2]).toBe(11)
    api.messages.mockResolvedValueOnce({ items: [message(12)], has_more: false })
    await vi.advanceTimersByTimeAsync(3000); await flushPromises()
    expect(api.messages.mock.calls.at(-1)?.[2]).toEqual({ after: 11 })
  })
  it('loads earlier messages without losing the latest and keeps expired placeholders', async () => {
    api.messages.mockResolvedValueOnce({ items: [message(50, { has_image: true })], has_more: true })
    const view = await open(); expect(view.text()).toContain('support.expired')
    api.messages.mockResolvedValueOnce({ items: [message(49)], has_more: false })
    await view.get('.support-older').trigger('click'); await flushPromises()
    expect(api.messages.mock.calls[1][2]).toEqual({ before: 50 })
    expect(view.findAll('article')).toHaveLength(2)
  })
  it('pauses polling while closed and aborts in-flight requests on unmount', async () => {
    const view = await open(); const signal = api.messages.mock.calls[0][3] as AbortSignal
    await view.setProps({ active: false }); const before = api.messages.mock.calls.length
    await vi.advanceTimersByTimeAsync(15000); expect(api.messages).toHaveBeenCalledTimes(before)
    view.unmount(); wrapper = undefined; expect(signal.aborted).toBe(true)
  })
  it('does not restart polling when an in-flight request settles after unmount', async () => {
    const pending = deferred<SupportPage>(); api.messages.mockReturnValueOnce(pending.promise)
    const view = await open(); view.unmount(); wrapper = undefined
    pending.resolve({ items: [], has_more: false }); await flushPromises()
    await vi.advanceTimersByTimeAsync(15000)
    expect(api.messages).toHaveBeenCalledOnce(); expect(vi.getTimerCount()).toBe(0)
  })
  it('clears a recovered history error without clearing an unrelated send failure', async () => {
    api.messages.mockRejectedValueOnce(new Error('history offline'))
    const view = await open(); expect(view.get('[role="alert"]').text()).toContain('history offline')
    await vi.advanceTimersByTimeAsync(3000); await flushPromises()
    expect(view.find('[role="alert"]').exists()).toBe(false)
    await view.get('textarea').setValue('retry')
    api.send.mockRejectedValueOnce(new Error('send offline'))
    await view.get('form').trigger('submit'); await flushPromises()
    await vi.advanceTimersByTimeAsync(3000); await flushPromises()
    expect(view.get('[role="alert"]').text()).toContain('send offline')
  })
  it('serializes read acknowledgements while scrolling', async () => {
    const pending = deferred<object>(); api.read.mockReturnValueOnce(pending.promise)
    api.messages.mockResolvedValueOnce({ items: [message(1)], has_more: false })
    const view = await open()
    for (let i = 0; i < 10; i++) await view.get('.support-messages').trigger('scroll')
    expect(api.read).toHaveBeenCalledOnce()
    pending.resolve({}); await flushPromises()
  })
  it('preserves image, caption and retry identity when leaving a conversation', async () => {
    const view = await open(true)
    const original = new File(['pixels'], 'screen.png', { type: 'image/png' })
    const input = view.get('input[type="file"]')
    Object.defineProperty(input.element, 'files', { configurable: true, value: [original] })
    await input.trigger('change'); await flushPromises(); await view.get('textarea').setValue('caption')
    api.send.mockRejectedValueOnce(new Error('network offline'))
    await view.get('form').trigger('submit'); await flushPromises()
    const request = api.send.mock.calls.at(-1)?.[2]
    view.unmount(); wrapper = undefined
    const saved = view.emitted('draft')?.[0]
    expect(saved?.[0]).toBe(7)
    wrapper = mount(SupportThread, { props: { admin: true, user: 7, active: true, initialDraft: saved?.[1] as import('@/api/support').SupportDraft }, global: { stubs: { SupportImage: true } } })
    await flushPromises(); expect(wrapper.get('.support-file').text()).toContain('screen.png')
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('caption')
    await wrapper.get('form').trigger('submit'); await flushPromises()
    expect(api.send.mock.calls.at(-1)?.[2]).toBe(request)
    expect(api.send.mock.calls.at(-1)?.[4]).toBe(original)
  })
  it('sends on browsers without secure-context randomUUID', async () => {
    vi.spyOn(globalThis.crypto, 'randomUUID', 'get').mockReturnValue(undefined as unknown as Crypto['randomUUID'])
    const view = await open(); await view.get('textarea').setValue('http deployment')
    await view.get('form').trigger('submit'); await flushPromises()
    expect(api.send.mock.calls[0][2]).toMatch(/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/)
  })
})

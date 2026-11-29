import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import DrawingView from '../DrawingView.vue'
import DrawingGalleryView from '../DrawingGalleryView.vue'
import { drawingDimensions, type DrawingOptions } from '@/api/drawing'
import { clearDrawingCache, writeDrawingCache } from '@/utils/drawingCache'

const { api, listKeys, showSuccess } = vi.hoisted(() => ({
  api: { conversations: vi.fn(), createConversation: vi.fn(), deleteConversation: vi.fn(), messages: vi.fn(), models: vi.fn(), storage: vi.fn(), generate: vi.fn(), gallery: vi.fn(), deleteAssets: vi.fn() },
  listKeys: vi.fn(), showSuccess: vi.fn(),
}))
vi.mock('@/api/drawing', async importOriginal => ({ ...await importOriginal<typeof import('@/api/drawing')>(), drawingAPI: api }))
vi.mock('@/api/keys', () => ({ keysAPI: { list: listKeys } }))
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess, showError: vi.fn() }) }))
const stubs = {
  AppLayout: { template: '<div><slot /></div>' },
  Icon: true, DrawingImage: true, DrawingPreview: true,
  RouterLink: { template: '<a><slot /></a>' },
  Select: { props: ['modelValue', 'options', 'id', 'disabled'], emits: ['update:modelValue'], template: '<select :id="id" :value="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', typeof modelValue === \'number\' ? Number($event.target.value) : $event.target.value)"><option v-for="option in options" :key="option.value" :value="option.value" :disabled="option.disabled">{{ option.label }}</option></select>' },
}
const model = { id: 'gpt-image-2.6-flare', protocol: 'images', ratios: ['1:1', '3:2', '2:3', '7:4', '4:7', 'auto', 'custom'], resolutions: ['1K', '2K', '4K'], quality: true, legacy_size: false }
const quota = { used_bytes: 0, reserved_bytes: 0, limit_bytes: 100 * 1048576, per_image_reservation_bytes: 20 * 1048576 }
let wrapper: VueWrapper | undefined
beforeEach(() => {
  clearDrawingCache(); localStorage.setItem('auth_token', 'drawing-test-session')
  vi.clearAllMocks()
  api.conversations.mockResolvedValue([]); api.messages.mockResolvedValue([])
  api.createConversation.mockResolvedValue({ id: 'chat-1', title: '新对话', updated_at: '' })
  api.storage.mockResolvedValue({ ...quota }); api.models.mockResolvedValue([model]); api.generate.mockResolvedValue({ id: 'job-1' })
  api.gallery.mockResolvedValue([]); api.deleteAssets.mockResolvedValue({}); api.deleteConversation.mockResolvedValue({})
  listKeys.mockResolvedValue({ items: [{ id: 7, name: 'My key', key: 'never-send-this-secret', group: { name: 'Images', platform: 'openai', allow_image_generation: true } }], pages: 1 })
  vi.spyOn(window, 'confirm').mockReturnValue(true)
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.restoreAllMocks(); clearDrawingCache(); localStorage.removeItem('auth_token') })
async function openDrawing() { wrapper = mount(DrawingView, { global: { stubs } }); await flushPromises(); return wrapper }

describe('AI drawing workspace', () => {
  it('blocks generation when server disk protection is active', async () => {
    api.storage.mockResolvedValue({ ...quota, generation_blocked: true, generation_block_reason: 'disk_full' })
    const view = await openDrawing(); await view.get('textarea').setValue('A tree')
    expect(view.text()).toContain('drawing.diskFull')
    expect(view.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await view.get('form').trigger('submit'); expect(api.generate).not.toHaveBeenCalled()
  })
  it('loads history without waiting for a slow key request', async () => {
    listKeys.mockReturnValue(new Promise(() => {}))
    api.conversations.mockResolvedValue([{ id: 'chat-1', title: 'Existing chat' }])
    await openDrawing()
    expect(api.messages).toHaveBeenCalledWith('chat-1')
  })
  it('immediately restores cached conversation history while refreshing', async () => {
    writeDrawingCache('selectedConversation', 'chat-1')
    writeDrawingCache('conversations:0', [{ id: 'chat-1', title: 'Existing chat' }])
    writeDrawingCache('messages:chat-1:0', [{ id: 'm', seq: 1, request: { prompt: 'Cached conversation', options: { resolution: '1K', count: 1 } }, model: model.id, status: 'completed', assets: [] }])
    api.conversations.mockReturnValue(new Promise(() => {})); api.messages.mockReturnValue(new Promise(() => {}))
    const view = await openDrawing()
    expect(view.text()).toContain('Cached conversation')
    expect(view.find('.message-turn').exists()).toBe(true)
  })
  it('submits the selected key ID and requested controls, without sending key secrets', async () => {
    const view = await openDrawing()
    await view.get('textarea').setValue('A watercolor bicycle')
    expect(view.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
    await view.get('form').trigger('submit'); await flushPromises()
    expect(api.generate).toHaveBeenCalledOnce()
    const [request, files] = api.generate.mock.calls[0]
    expect(request).toMatchObject({ api_key_id: 7, conversation_id: 'chat-1', mode: 'generate', prompt: 'A watercolor bicycle', options: { model: 'auto', resolution: '1K', count: 1 } })
    expect(JSON.stringify(request)).not.toContain('never-send-this-secret')
    expect(files).toEqual([])
  })
  it('blocks new generation when storage cannot accommodate the request', async () => {
    api.storage.mockResolvedValue({ ...quota, used_bytes: 90 * 1048576 })
    const view = await openDrawing(); await view.get('textarea').setValue('A tree')
    expect(view.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    expect(view.text()).toContain('drawing.full')
    await view.get('form').trigger('submit'); expect(api.generate).not.toHaveBeenCalled()
  })
  it('requires a local image for editing', async () => {
    const view = await openDrawing(); await view.findAll('[role="tab"]')[0].trigger('click'); await view.get('textarea').setValue('Make it blue')
    expect(view.find('input[type="file"]').exists()).toBe(true)
    expect(view.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  })
  it('keeps all supported choices but disables controls unsupported by the selected model', async () => {
    api.models.mockResolvedValue([{ ...model, id: 'gemini-3.1-flash-image', protocol: 'gemini', ratios: ['1:1', '3:2', '2:3', 'auto'], quality: false }])
    const view = await openDrawing(); await view.get('[aria-label="drawing.settings"]').trigger('click')
    expect(view.get('#drawing-quality option[value="high"]').attributes('disabled')).toBeDefined()
    expect(view.get('#drawing-ratio option[value="4:7"]').attributes('disabled')).toBeDefined()
    expect(view.get('#drawing-resolution option[value="4K"]').attributes('disabled')).toBeUndefined()
  })
  it('displays the requested ratio and resolution using aligned dimensions', () => {
    expect(drawingDimensions({ ratio: '4:7', resolution: '2K' } as DrawingOptions)).toBe('1168 × 2048')
    expect(drawingDimensions({ ratio: 'auto', resolution: '4K' } as DrawingOptions)).toBe('Auto')
  })
})
describe('Gallery', () => {
  it('shows image cards without waiting for storage statistics', async () => {
    api.storage.mockReturnValue(new Promise(() => {}))
    api.gallery.mockResolvedValue([{ id: 'a', kind: 'generated', prompt: 'A tree', width: 1024, height: 1024, byte_size: 1000, model: model.id }])
    wrapper = mount(DrawingGalleryView, { global: { stubs } }); await flushPromises()
    expect(wrapper.find('.gallery-card').exists()).toBe(true)
  })
  it('deletes selected images and refreshes the released storage', async () => {
    api.gallery.mockResolvedValue([{ id: 'a', kind: 'generated', prompt: 'A tree', width: 1024, height: 1024, byte_size: 1000, model: model.id }, { id: 'b', kind: 'generated', prompt: 'A lake', width: 1024, height: 1024, byte_size: 1000, model: model.id }])
    wrapper = mount(DrawingGalleryView, { global: { stubs } }); await flushPromises()
    await wrapper.get('.image-check input').setValue(true)
    api.gallery.mockResolvedValue([])
    await wrapper.get('.delete-selected').trigger('click'); await flushPromises()
    expect(api.deleteAssets).toHaveBeenCalledWith(['a'])
    expect(api.storage).toHaveBeenCalledTimes(2)
    expect(showSuccess).toHaveBeenCalledWith('drawing.deleted')
  })
})

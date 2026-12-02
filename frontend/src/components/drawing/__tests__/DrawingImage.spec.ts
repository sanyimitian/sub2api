import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import DrawingImage from '../DrawingImage.vue'
import { drawingAPI, type DrawingAsset } from '@/api/drawing'
import { clearDrawingCache, writeDrawingCache } from '@/utils/drawingCache'
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
const asset = { id: 'image-1', width: 1024, height: 1024, prompt: 'Test' } as DrawingAsset
beforeEach(() => {
  clearDrawingCache(); localStorage.setItem('auth_token', 'image-test')
  vi.stubGlobal('IntersectionObserver', undefined)
  vi.stubGlobal('URL', { createObjectURL: vi.fn(() => 'blob:preview'), revokeObjectURL: vi.fn() })
})
afterEach(() => { clearDrawingCache(); vi.restoreAllMocks(); vi.unstubAllGlobals() })
describe('DrawingImage', () => {
  it('retries a failed image when the containing list is refreshed', async () => {
    const request = vi.spyOn(drawingAPI, 'image').mockRejectedValueOnce(new Error('Temporary network failure'))
      .mockResolvedValueOnce(new Blob(['recovered']))
    const view = mount(DrawingImage, { props: { asset, full: true } })
    await flushPromises()
    expect(view.text()).toContain('drawing.imageMissing')
    await view.setProps({ asset: { ...asset } }); await flushPromises()
    expect(request).toHaveBeenCalledTimes(2)
    expect(view.find('img').exists()).toBe(true)
    expect(view.text()).not.toContain('drawing.imageMissing')
    view.unmount()
  })
  it('renders cached thumbnails immediately without waiting for visibility or downloading', () => {
    writeDrawingCache('image:image-1:thumb', new Blob(['thumbnail']))
    const request = vi.spyOn(drawingAPI, 'image')
    const view = mount(DrawingImage, { props: { asset } })
    expect(view.get('img').attributes('src')).toBe('blob:preview')
    expect(request).not.toHaveBeenCalled()
    view.unmount(); expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:preview')
  })
  it('requests the original for full preview', async () => {
    const request = vi.spyOn(drawingAPI, 'image').mockResolvedValue(new Blob(['original']))
    const view = mount(DrawingImage, { props: { asset, full: true } })
    await flushPromises()
    expect(request).toHaveBeenCalledWith('image-1', false)
    expect(view.find('img').exists()).toBe(true)
    view.unmount()
  })
})

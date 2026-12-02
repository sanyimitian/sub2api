import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import DrawingTaskPanel from '../DrawingTaskPanel.vue'
import type { DrawingTask, DrawingTaskPage } from '@/api/drawing'

const { tasks } = vi.hoisted(() => ({ tasks: vi.fn() }))
vi.mock('@/api/drawing', async original => ({ ...await original<typeof import('@/api/drawing')>(), drawingAPI: { tasks } }))
vi.mock('vue-i18n', async original => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } }) }))
let wrapper: VueWrapper | undefined
const task = (id: string, seq: number, status = 'completed'): DrawingTask => ({ id, seq, model: 'gpt-image-2.6', status, created_at: '2026-12-02T00:00:00Z', error: '', assets: [], conversation_title: `Project ${id}`, request: { conversation_id: `chat-${id}`, api_key_id: 7, mode: 'generate', prompt: `Image ${id}`, options: { resolution: '1K', count: 1, ratio: '1:1' } } } as DrawingTask)
async function open() { wrapper = mount(DrawingTaskPanel, { global: { stubs: { Icon: true, DrawingImage: true, DrawingPreview: true } } }); await flushPromises(); return wrapper }
beforeEach(() => { vi.useFakeTimers(); tasks.mockReset(); tasks.mockResolvedValue({ items: [], next_before: 0 }) })
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.useRealTimers() })

describe('Drawing task panel', () => {
  it('keeps polling the new filter while the initial request has not returned', async () => {
    tasks.mockReturnValueOnce(new Promise(() => {}))
    const view = await open()
    tasks.mockResolvedValue({ items: [task('new', 10, 'processing')], next_before: 0 })
    await view.get('select').setValue('processing'); await flushPromises()
    expect(view.text()).toContain('Image new')
    tasks.mockResolvedValue({ items: [], next_before: 0 })
    await vi.advanceTimersByTimeAsync(5000); await flushPromises()
    expect(view.findAll('.task-card')).toHaveLength(0)
  })
  it('paginates across conversations and resets the cursor when filtering', async () => {
    tasks.mockResolvedValueOnce({ items: [task('a', 9)], next_before: 9 }).mockResolvedValueOnce({ items: [task('b', 8)], next_before: 0 })
    const view = await open()
    await view.get('.load-more').trigger('click'); await flushPromises()
    expect(tasks).toHaveBeenLastCalledWith('', 9)
    expect(view.findAll('.task-card')).toHaveLength(2)
    tasks.mockResolvedValue({ items: [task('failed', 3, 'failed')], next_before: 0 })
    await view.get('select').setValue('failed'); await flushPromises()
    expect(tasks).toHaveBeenLastCalledWith('failed', 0)
    expect(view.findAll('.task-card')).toHaveLength(1)
    expect(view.text()).toContain('Image failed')
  })
  it('ignores a stale response after the status filter changes', async () => {
    let resolveOld!: (page: DrawingTaskPage) => void
    tasks.mockReturnValueOnce(new Promise(resolve => { resolveOld = resolve }))
    const view = await open()
    tasks.mockResolvedValue({ items: [task('new', 10, 'failed')], next_before: 0 })
    await view.get('select').setValue('failed'); await flushPromises()
    resolveOld({ items: [task('stale', 9)], next_before: 9 }); await flushPromises()
    expect(view.text()).toContain('Image new'); expect(view.text()).not.toContain('Image stale')
  })
  it('refreshes task transitions, honors the refresh switch and stops polling when unmounted', async () => {
    tasks.mockResolvedValueOnce({ items: [task('a', 9, 'processing')], next_before: 0 })
    const view = await open()
    expect(view.text()).toContain('drawing.statusprocessing')
    tasks.mockResolvedValue({ items: [task('a', 9)], next_before: 0 })
    await vi.advanceTimersByTimeAsync(5000)
    expect(view.text()).toContain('drawing.statuscompleted')
    await view.get('input[type="checkbox"]').setValue(false)
    const count = tasks.mock.calls.length
    await vi.advanceTimersByTimeAsync(10000); expect(tasks).toHaveBeenCalledTimes(count)
    view.unmount(); wrapper = undefined
    await vi.advanceTimersByTimeAsync(10000); expect(tasks).toHaveBeenCalledTimes(count)
  })
  it('emits task navigation and reuse without creating a paid request', async () => {
    const item = task('a', 9, 'failed')
    tasks.mockResolvedValue({ items: [item], next_before: 0 })
    const view = await open()
    await view.get('.task-actions button').trigger('click')
    await view.get('.task-button.primary').trigger('click')
    expect(view.emitted('open')).toEqual([[item]])
    expect(view.emitted('reuse')).toEqual([[item]])
  })
})

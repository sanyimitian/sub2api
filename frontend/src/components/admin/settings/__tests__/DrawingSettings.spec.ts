import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import DrawingSettings from '../DrawingSettings.vue'
const mocks = vi.hoisted(() => ({ settings: vi.fn(), saveSettings: vi.fn(), clearPublicSettingsCache: vi.fn(), fetchPublicSettings: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/drawing', () => ({ drawingAPI: mocks, drawingError: (e: Error) => e.message }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
beforeEach(() => {
  vi.clearAllMocks()
  mocks.settings.mockResolvedValue({ storage_mb: 100, enabled: true })
  mocks.saveSettings.mockResolvedValue({}); mocks.fetchPublicSettings.mockResolvedValue({ drawing_enabled: false })
})
describe('Drawing settings', () => {
  it('loads the switch, saves it with quota and refreshes menu visibility', async () => {
    const view = mount(DrawingSettings); await flushPromises()
    expect(view.get('[role=switch]').attributes('aria-checked')).toBe('true')
    await view.get('[role=switch]').trigger('click'); await view.get('input').setValue(250)
    await view.get('button.btn-primary').trigger('click'); await flushPromises()
    expect(mocks.saveSettings).toHaveBeenCalledWith(250, false)
    expect(mocks.clearPublicSettingsCache).toHaveBeenCalledOnce()
    expect(mocks.fetchPublicSettings).toHaveBeenCalledWith(true)
    expect(mocks.showSuccess).toHaveBeenCalledOnce(); view.unmount()
  })
  it('prevents saving defaults when loading existing settings fails', async () => {
    mocks.settings.mockRejectedValue(new Error('Load failed'))
    const view = mount(DrawingSettings); await flushPromises()
    expect(view.get('[role=alert]').text()).toBe('Load failed')
    expect(view.get('button.btn-primary').attributes('disabled')).toBeDefined()
    expect(view.get('[role=switch]').attributes('disabled')).toBeDefined(); view.unmount()
  })
  it('keeps menus unchanged when saving fails', async () => {
    mocks.saveSettings.mockRejectedValue(new Error('Save failed'))
    const view = mount(DrawingSettings); await flushPromises()
    await view.get('[role=switch]').trigger('click'); await view.get('button.btn-primary').trigger('click'); await flushPromises()
    expect(view.get('[role=alert]').text()).toBe('Save failed')
    expect(mocks.fetchPublicSettings).not.toHaveBeenCalled(); view.unmount()
  })
})

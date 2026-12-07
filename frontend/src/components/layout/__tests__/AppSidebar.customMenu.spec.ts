import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { CustomMenuItem } from '@/types'
import AppSidebar from '../AppSidebar.vue'

const { appStore, authStore, adminStore } = vi.hoisted(() => ({
  appStore: {
    sidebarCollapsed: false,
    mobileOpen: false,
    publicSettingsLoaded: true,
    cachedPublicSettings: { custom_menu_items: [] as CustomMenuItem[] },
    setMobileOpen: vi.fn(),
  },
  authStore: { isAdmin: false, isSimpleMode: false },
  adminStore: { customMenuItems: [] as CustomMenuItem[], fetch: vi.fn() },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => appStore,
  useAuthStore: () => authStore,
  useAdminSettingsStore: () => adminStore,
  useOnboardingStore: () => ({ isCurrentStep: () => false }),
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => appStore }))
vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({ canUseBatchImage: { value: false }, refreshBatchImageAccess: vi.fn() }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/common/VersionBadge.vue', () => ({ default: { template: '<span />' } }))
vi.mock('@/components/model-identification/IdentificationNav.vue', () => ({ default: { template: '<span />' } }))

const wrappers: ReturnType<typeof mount>[] = []
const shopURL = 'https://catfk.com/shop/ZR8ELK6K/iw8197?category=topup'

function menu(overrides: Partial<CustomMenuItem> = {}): CustomMenuItem {
  return {
    id: 'shop', label: 'Recharge', url: shopURL, icon_svg: '', visibility: 'user', sort_order: 0,
    ...overrides,
  }
}

async function mountSidebar() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' } }],
  })
  await router.push('/dashboard')
  await router.isReady()
  const wrapper = mount(AppSidebar, {
    global: {
      plugins: [router],
      stubs: { VersionBadge: true, Icon: true, IdentificationNav: true },
    },
  })
  wrappers.push(wrapper)
  const link = wrapper.findAll('a').find(anchor => anchor.text() === 'Recharge')!
  expect(link).toBeDefined()
  return { wrapper, router, link }
}

beforeEach(() => {
  vi.clearAllMocks()
  Object.assign(authStore, { isAdmin: false, isSimpleMode: false })
  Object.assign(appStore, { sidebarCollapsed: false, mobileOpen: false })
  appStore.cachedPublicSettings.custom_menu_items = []
  adminStore.customMenuItems = []
})

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount())
  vi.useRealTimers()
})

describe('custom menu navigation', () => {
  it.each([
    { isAdmin: false, isSimpleMode: false, visibility: 'user' as const },
    { isAdmin: true, isSimpleMode: false, visibility: 'user' as const },
    { isAdmin: true, isSimpleMode: false, visibility: 'admin' as const },
    { isAdmin: true, isSimpleMode: true, visibility: 'admin' as const },
  ])('opens the original URL directly for $visibility menus (admin=$isAdmin, simple=$isSimpleMode)', async (mode) => {
    Object.assign(authStore, mode)
    const item = menu({ open_in_new_tab: true, visibility: mode.visibility })
    appStore.cachedPublicSettings.custom_menu_items = [item]
    adminStore.customMenuItems = [item]
    const { link, router } = await mountSidebar()

    expect(link.attributes()).toMatchObject({ href: shopURL, target: '_blank', rel: 'noopener noreferrer' })
    const click = new MouseEvent('click', { bubbles: true, cancelable: true })
    link.element.dispatchEvent(click)
    await flushPromises()
    expect(click.defaultPrevented).toBe(false)
    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it.each([undefined, false])('keeps embedded navigation for existing or disabled settings (%s)', async (openInNewTab) => {
    appStore.cachedPublicSettings.custom_menu_items = [menu({ open_in_new_tab: openInNewTab })]
    const { link, router } = await mountSidebar()
    expect(link.attributes('href')).toBe('/custom/shop')
    expect(link.attributes('target')).toBeUndefined()
    await link.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/custom/shop')
  })

  it.each([
    { url: 'md:guide' },
    { url: 'https://example.com/unused', page_slug: 'guide' },
  ])('opens Markdown pages through their internal route in a new tab (%j)', async (page) => {
    appStore.cachedPublicSettings.custom_menu_items = [menu({ ...page, open_in_new_tab: true })]
    const { link, router } = await mountSidebar()
    expect(link.attributes()).toMatchObject({ href: '/custom/shop', target: '_blank', rel: 'noopener noreferrer' })
    await link.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it.each(['javascript:alert(1)', '//example.com/shop'])('never renders an unsafe external destination (%s)', async (url) => {
    appStore.cachedPublicSettings.custom_menu_items = [menu({ url, open_in_new_tab: true })]
    const { link } = await mountSidebar()
    expect(link.attributes('href')).toBe('/custom/shop')
  })

  it('keeps the external link usable with a collapsed sidebar and closes the mobile menu after clicking', async () => {
    appStore.mobileOpen = true
    appStore.sidebarCollapsed = true
    appStore.cachedPublicSettings.custom_menu_items = [menu({ open_in_new_tab: true })]
    const { link } = await mountSidebar()
    expect(link.attributes('href')).toBe(shopURL)
    expect(link.attributes('title')).toBe('Recharge')
    vi.useFakeTimers()
    await link.trigger('click')
    vi.advanceTimersByTime(150)
    expect(appStore.setMobileOpen).toHaveBeenCalledWith(false)
  })
})

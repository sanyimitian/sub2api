import { createApp, h } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import SiteRegionGate from '@/components/common/SiteRegionGate.vue'
import { startSiteRegionGate } from '@/composables/siteRegionGate'
import router, { loadHomeView } from './router'
import i18n, { initI18n, preloadHomeLocale } from './i18n'
import { useAppStore } from '@/stores/app'
import { updateFavicon } from '@/utils/branding'
import { isIOSDevice } from '@/utils/device'
import './style.css'

function initIOSViewportZoomFix() {
  // iOS Safari 在输入框字号小于 16px 时聚焦会自动放大页面，且失焦后不会恢复。
  // 限制 maximum-scale 可阻止该行为；iOS 10+ 用户仍可双指手动缩放，不影响可访问性。
  // 仅在 iOS 设备上注入，避免影响 Android Chrome 的手动缩放能力。
  if (!isIOSDevice()) return

  const viewport = document.querySelector('meta[name="viewport"]')
  if (!viewport) return

  const content = viewport.getAttribute('content') || ''
  if (/maximum-scale/i.test(content)) return
  viewport.setAttribute('content', `${content}, maximum-scale=1.0`)
}

function initThemeClass() {
  const savedTheme = localStorage.getItem('theme')
  const shouldUseDark =
    savedTheme === 'dark' ||
    (!savedTheme && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', shouldUseDark)
}

function preloadHome(defaultLanguage?: string) {
  const poster = new Image()
  poster.fetchPriority = 'high'
  poster.src = '/synapse-hero-poster.jpg'

  // 猜测的语言只用于预取；失败时交给正式的语言初始化和路由加载处理。
  void preloadHomeLocale(defaultLanguage).catch(() => {})
  return loadHomeView().catch(() => {})
}

function initVitePreloadErrorRecovery() {
  // 热升级/滚动发版后，已打开的旧标签页按需加载已被新版本替换的静态资源时，
  // 后端对缺失的 /assets/* 返回 404 + no-store，此处与 router.onError 共享
  // 10 秒防死循环保护，自动刷新一次拉取最新 index.html。
  window.addEventListener('vite:preloadError', (event) => {
    const reloadKey = 'chunk_reload_attempted'
    const lastReload = sessionStorage.getItem(reloadKey)
    const now = Date.now()
    if (!lastReload || now - parseInt(lastReload, 10) > 10000) {
      event.preventDefault()
      sessionStorage.setItem(reloadKey, now.toString())
      window.location.reload()
    }
  })
}

async function bootstrap(gate?: ReturnType<typeof startSiteRegionGate>) {
  // Apply theme class globally before app mount to keep all routes consistent.
  initThemeClass()
  initIOSViewportZoomFix()
  initVitePreloadErrorRecovery()

  const app = createApp({ render: () => h(SiteRegionGate, { gate }, { default: () => h(App) }) })
  const pinia = createPinia()
  app.use(pinia)

  // Initialize settings from injected config BEFORE mounting (prevents flash)
  // This must happen after pinia is installed but before router and i18n
  const appStore = useAppStore()
  appStore.initFromInjectedConfig()

  updateFavicon(appStore.siteLogo)

  // 注入页面可能来自其他实例的旧缓存，初始化语言前必须获取最新公开设置。
  const settingsRequest = appStore.fetchPublicSettings(true)
  const homeReady = gate && preloadHome(appStore.cachedPublicSettings?.default_language)
  const settings = await settingsRequest
  await Promise.all([initI18n(settings?.default_language, !!gate), homeReady])

  app.use(router)
  app.use(i18n)

  // 等待路由器完成初始导航后再挂载，避免竞态条件导致的空白渲染
  await router.isReady()
  app.mount('#app')
}

const homeEntry = router.resolve(window.location.pathname).name === 'Home'
const gate = homeEntry ? startSiteRegionGate() : undefined
bootstrap(gate).catch(error => {
  gate?.dispose()
  throw error
})

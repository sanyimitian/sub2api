import { createI18n } from 'vue-i18n'

export type LocaleCode = 'en' | 'zh'

type LocaleMessages = Record<string, any>

const LOCALE_KEY = 'sub2api_locale'
const DEFAULT_LOCALE: LocaleCode = 'zh'

const localeLoaders: Record<LocaleCode, () => Promise<{ default: LocaleMessages }>> = {
  en: () => import('./locales/en'),
  zh: () => import('./locales/zh')
}

const homeLocaleLoaders = {
  en: () => import('./locales/en/home'),
  zh: () => import('./locales/zh/home')
}

function isLocaleCode(value: string): value is LocaleCode {
  return value === 'en' || value === 'zh'
}

function getDefaultLocale(defaultLanguage?: string): LocaleCode {
  const saved = localStorage.getItem(LOCALE_KEY)
  if (saved && isLocaleCode(saved)) {
    return saved
  }

  return defaultLanguage && isLocaleCode(defaultLanguage) ? defaultLanguage : DEFAULT_LOCALE
}

export const i18n = createI18n({
  legacy: false,
  locale: getDefaultLocale(),
  fallbackLocale: DEFAULT_LOCALE,
  messages: {},
  // 禁用 HTML 消息警告 - 引导步骤使用富文本内容（driver.js 支持 HTML）
  // 这些内容是内部定义的，不存在 XSS 风险
  warnHtmlMessage: false
})

const fullLocales = new Set<LocaleCode>()

// 预取只下载模块，实际语言仍由最新设置和浏览器偏好决定。
export function preloadHomeLocale(defaultLanguage?: string) {
  return homeLocaleLoaders[getDefaultLocale(defaultLanguage)]()
}

export async function loadLocaleMessages(locale: LocaleCode, homeOnly = false): Promise<void> {
  if (fullLocales.has(locale)) return
  const loader = homeOnly ? homeLocaleLoaders[locale] : localeLoaders[locale]
  const module = await loader()
  i18n.global.setLocaleMessage(locale, module.default)
  if (!homeOnly) fullLocales.add(locale)
}

export async function initI18n(defaultLanguage?: string, homeOnly = false): Promise<void> {
  const current = getDefaultLocale(defaultLanguage)
  await loadLocaleMessages(current, homeOnly)
  i18n.global.locale.value = current
  // 成功取得站点默认值后再记住，避免请求失败时把临时中文写成用户偏好。
  if (defaultLanguage && isLocaleCode(defaultLanguage)) {
    localStorage.setItem(LOCALE_KEY, current)
  }
  document.documentElement.setAttribute('lang', current)
}

export async function setLocale(locale: string): Promise<void> {
  if (!isLocaleCode(locale)) {
    return
  }

  await loadLocaleMessages(locale)
  i18n.global.locale.value = locale
  localStorage.setItem(LOCALE_KEY, locale)
  document.documentElement.setAttribute('lang', locale)

  // 同步更新浏览器页签标题，使其跟随语言切换
  const { resolveRouteDocumentTitle } = await import('@/router/title')
  const { default: router } = await import('@/router')
  const { useAppStore } = await import('@/stores/app')
  const { useAuthStore } = await import('@/stores/auth')
  const { useAdminSettingsStore } = await import('@/stores/adminSettings')
  const route = router.currentRoute.value
  const appStore = useAppStore()
  const authStore = useAuthStore()
  const adminSettingsStore = useAdminSettingsStore()
  const customMenuItems = [
    ...(appStore.cachedPublicSettings?.custom_menu_items ?? []),
    ...(authStore.isAdmin ? adminSettingsStore.customMenuItems : []),
  ]
  document.title = resolveRouteDocumentTitle(route, appStore.siteName, customMenuItems)
}

export function getLocale(): LocaleCode {
  const current = i18n.global.locale.value
  return isLocaleCode(current) ? current : DEFAULT_LOCALE
}

export const availableLocales = [
  { code: 'en', name: 'English', flag: '🇺🇸' },
  { code: 'zh', name: '中文', flag: '🇨🇳' }
] as const

export default i18n




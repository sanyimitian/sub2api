import { afterEach, describe, expect, it } from 'vitest'
import { getLocale, i18n, initI18n, loadLocaleMessages, preloadHomeLocale } from '@/i18n'

afterEach(() => localStorage.clear())

describe('首页语言包', () => {
  it.each(['zh', 'en'] as const)('首页使用 %s 精简文案，进入其他页面时补齐全部文案', async language => {
    await preloadHomeLocale(language === 'zh' ? 'en' : 'zh')
    expect(localStorage.getItem('sub2api_locale')).toBeNull()
    await initI18n(language, true)
    expect(getLocale()).toBe(language)
    for (const key of [
      'home.hub.titleLine1', 'nav.modelPlaza', 'regionAccess.sitePending', 'announcements.title',
      'adminCompliance.title', 'support.title', 'common.close',
    ]) {
      expect(i18n.global.te(key, language), key).toBe(true)
    }
    expect(i18n.global.te('admin.dashboard.title', language)).toBe(false)
    const title = i18n.global.t('home.hub.titleLine1')
    await loadLocaleMessages(language)
    expect(i18n.global.te('admin.dashboard.title', language)).toBe(true)
    expect(i18n.global.t('home.hub.titleLine1')).toBe(title)
  })
})

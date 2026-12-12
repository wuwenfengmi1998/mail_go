import { createI18n } from 'vue-i18n'
import zhCN from './locales/zh-CN'
import enUS from './locales/en-US'
import jaJP from './locales/ja-JP'

export const SUPPORTED_LOCALES = [
  { code: 'zh-CN', label: '中文' },
  { code: 'ja-JP', label: '日本語' },
  { code: 'en-US', label: 'English' },
] as const

export type Locale = (typeof SUPPORTED_LOCALES)[number]['code']

const LOCALE_KEY = 'mailgo-locale'

export function isLocale(value: string | null | undefined): value is Locale {
  return SUPPORTED_LOCALES.some((item) => item.code === value)
}

function detectLocale(): Locale {
  const saved = localStorage.getItem(LOCALE_KEY)
  if (isLocale(saved)) {
    return saved
  }
  const language = navigator.language
  if (language.startsWith('zh')) {
    return 'zh-CN'
  }
  if (language.startsWith('ja')) {
    return 'ja-JP'
  }
  return 'en-US'
}

export const i18n = createI18n({
  legacy: false,
  locale: detectLocale(),
  fallbackLocale: 'zh-CN',
  messages: {
    'zh-CN': zhCN,
    'ja-JP': jaJP,
    'en-US': enUS,
  },
})

document.documentElement.lang = i18n.global.locale.value

export function setLocale(locale: Locale) {
  i18n.global.locale.value = locale
  localStorage.setItem(LOCALE_KEY, locale)
  document.documentElement.lang = locale
}

// 后端用户语言偏好（auto|zh|en|ja）→ 前端 locale
export function localeFromUserPreference(value: string | null | undefined): Locale | null {
  switch (value) {
    case 'zh':
      return 'zh-CN'
    case 'ja':
      return 'ja-JP'
    case 'en':
      return 'en-US'
    default:
      return null
  }
}

export function applyUserLanguage(value: string | null | undefined) {
  const locale = localeFromUserPreference(value)
  if (locale) {
    setLocale(locale)
  } else if (value === 'auto') {
    // 跟随浏览器：仅在浏览器语言受支持时切换
    const language = navigator.language
    if (language.startsWith('zh')) {
      setLocale('zh-CN')
    } else if (language.startsWith('ja')) {
      setLocale('ja-JP')
    } else {
      setLocale('en-US')
    }
  }
}

export function currentLocale(): Locale {
  const value = i18n.global.locale.value
  return isLocale(value) ? value : 'en-US'
}

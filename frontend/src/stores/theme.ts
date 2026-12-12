import { computed, ref, watch } from 'vue'
import { defineStore } from 'pinia'

export type ThemeId = 'emerald' | 'indigo' | 'orange' | 'blue'
export type ColorMode = 'light' | 'dark' | 'system'
export type EffectiveMode = 'light' | 'dark'

export interface ThemeOption {
  id: ThemeId
  color: string
}

export const themeOptions: ThemeOption[] = [
  { id: 'emerald', color: '#059669' },
  { id: 'indigo', color: '#4f46e5' },
  { id: 'orange', color: '#ea580c' },
  { id: 'blue', color: '#2563eb' },
]

const THEME_KEY = 'mailgo-theme'
const MODE_KEY = 'mailgo-mode'

function isThemeId(value: string | null | undefined): value is ThemeId {
  return themeOptions.some((item) => item.id === value)
}

function isColorMode(value: string | null | undefined): value is ColorMode {
  return value === 'light' || value === 'dark' || value === 'system'
}

const storedTheme = localStorage.getItem(THEME_KEY)
const storedMode = localStorage.getItem(MODE_KEY)

export const useThemeStore = defineStore('theme', () => {
  const theme = ref<ThemeId>(isThemeId(storedTheme) ? storedTheme : 'emerald')
  const mode = ref<ColorMode>(isColorMode(storedMode) ? storedMode : 'system')

  const media = window.matchMedia('(prefers-color-scheme: dark)')
  const systemDark = ref(media.matches)
  media.addEventListener('change', (event) => {
    systemDark.value = event.matches
  })

  const effectiveMode = computed<EffectiveMode>(() =>
    mode.value === 'system' ? (systemDark.value ? 'dark' : 'light') : mode.value,
  )

  watch(
    [theme, effectiveMode],
    () => {
      document.documentElement.dataset.theme = theme.value
      document.documentElement.dataset.mode = effectiveMode.value
    },
    { immediate: true },
  )

  watch(theme, (value) => localStorage.setItem(THEME_KEY, value))
  watch(mode, (value) => localStorage.setItem(MODE_KEY, value))

  function setTheme(value: ThemeId) {
    theme.value = value
  }

  function setMode(value: ColorMode) {
    mode.value = value
  }

  return { theme, mode, effectiveMode, setTheme, setMode }
})

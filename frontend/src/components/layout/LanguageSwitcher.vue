<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { updateLanguage } from '@/api/auth'
import { SUPPORTED_LOCALES, setLocale, type Locale } from '@/i18n'
import { useAuthStore } from '@/stores/auth'

const { t, locale } = useI18n()
const auth = useAuthStore()

function backendLanguage(value: Locale): string {
  switch (value) {
    case 'zh-CN':
      return 'zh'
    case 'ja-JP':
      return 'ja'
    default:
      return 'en'
  }
}

function onChange(event: Event) {
  const value = (event.target as HTMLSelectElement).value as Locale
  setLocale(value)
  if (auth.isAuthenticated) {
    void updateLanguage(backendLanguage(value))
      .then(() => {
        if (auth.user) {
          auth.applyProfile({ ...auth.user, language: backendLanguage(value) })
        }
      })
      .catch(() => {
        // 偏好同步失败不打断本地切换
      })
  }
}
</script>

<template>
  <div class="flex shrink-0 items-center gap-1.5 text-xs">
    <span class="whitespace-nowrap text-content-3">{{ t('language.title') }}</span>
    <select
      :value="locale"
      class="h-6 rounded-full border border-line bg-surface px-2 text-xs text-content-2 outline-none transition-colors hover:border-primary hover:text-primary"
      @change="onChange"
    >
      <option v-for="item in SUPPORTED_LOCALES" :key="item.code" :value="item.code">
        {{ item.label }}
      </option>
    </select>
  </div>
</template>

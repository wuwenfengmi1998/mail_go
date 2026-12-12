<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { themeOptions, useThemeStore, type ColorMode, type ThemeId } from '@/stores/theme'

const { t } = useI18n()
const themeStore = useThemeStore()

const presetLabelKeys = {
  emerald: 'theme.emerald',
  indigo: 'theme.indigo',
  orange: 'theme.orange',
  blue: 'theme.blue',
} as const satisfies Record<ThemeId, string>

const modeOptions = [
  { value: 'light', labelKey: 'theme.light' },
  { value: 'dark', labelKey: 'theme.dark' },
  { value: 'system', labelKey: 'theme.system' },
] as const satisfies { value: ColorMode; labelKey: string }[]

function onThemeSelect(value: ThemeId) {
  themeStore.setTheme(value)
}

function onModeSelect(value: ColorMode) {
  themeStore.setMode(value)
}
</script>

<template>
  <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
    <div class="flex items-center gap-1.5 text-xs">
      <span class="text-content-3">{{ t('theme.title') }}</span>
      <button
        v-for="item in themeOptions"
        :key="item.id"
        type="button"
        :title="t(presetLabelKeys[item.id])"
        :aria-label="t(presetLabelKeys[item.id])"
        :aria-pressed="themeStore.theme === item.id"
        class="grid h-6 w-6 place-items-center rounded-full border-2 transition-colors"
        :class="themeStore.theme === item.id ? 'border-primary' : 'border-transparent'"
        @click="onThemeSelect(item.id)"
      >
        <span class="h-4 w-4 rounded-full" :style="{ backgroundColor: item.color }" />
      </button>
    </div>

    <div class="flex items-center gap-1 rounded-full border border-line p-0.5">
      <button
        v-for="item in modeOptions"
        :key="item.value"
        type="button"
        class="rounded-full px-2.5 py-0.5 text-xs transition-colors"
        :class="
          themeStore.mode === item.value
            ? 'bg-primary font-medium text-on-primary'
            : 'text-content-2 hover:text-primary'
        "
        @click="onModeSelect(item.value)"
      >
        {{ t(item.labelKey) }}
      </button>
    </div>
  </div>
</template>

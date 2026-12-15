<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useThemeStore } from '@/stores/theme'
import type { QuoteMeta } from '@/utils/mailQuote'
import { emailSrcdoc } from '@/utils/mailHtml'

const props = withDefaults(
  defineProps<{
    meta?: QuoteMeta
    text?: string
    html?: string
  }>(),
  {
    meta: () => ({}),
    text: '',
    html: '',
  },
)

const { t } = useI18n()
const theme = useThemeStore()
const open = ref(false)
const frame = ref<HTMLIFrameElement | null>(null)

const frameHtml = computed(() =>
  props.html ? emailSrcdoc(props.html, theme.effectiveMode === 'dark') : '',
)
const primary = computed(
  () => props.meta.from || props.meta.attribution || t('mail.view.historyTitle'),
)
const secondary = computed(() =>
  [props.meta.date, props.meta.subject].filter(Boolean).join(' · '),
)

function toggle() {
  open.value = !open.value
}

function resizeFrame() {
  const element = frame.value
  if (!element?.contentDocument?.body) {
    return
  }
  element.style.height = `${element.contentDocument.body.scrollHeight + 20}px`
}
</script>

<template>
  <section class="rounded-xl border border-line bg-page/30">
    <button
      type="button"
      class="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-page/60"
      :aria-expanded="open"
      @click="toggle"
    >
      <span class="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-page text-content-3">
        <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
          <polyline points="3 3 3 8 8 8" />
          <path d="M12 7v5l3 2" />
        </svg>
      </span>
      <span class="min-w-0 flex-1">
        <span class="block truncate text-sm font-medium text-content-1">
          {{ primary }}
        </span>
        <span v-if="secondary" class="mt-0.5 block truncate text-xs text-content-3">
          {{ secondary }}
        </span>
      </span>
      <span class="shrink-0 text-xs text-content-3">
        {{ open ? t('mail.view.historyCollapse') : t('mail.view.historyExpand') }}
      </span>
      <svg
        class="h-4 w-4 shrink-0 text-content-3 transition-transform"
        :class="open ? 'rotate-180' : ''"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
      >
        <path d="m6 9 6 6 6-6" />
      </svg>
    </button>

    <div v-if="open" class="border-t border-line px-3 py-3 sm:px-4">
      <iframe
        v-if="html"
        ref="frame"
        class="mail-frame w-full rounded-lg border border-line"
        :srcdoc="frameHtml"
        sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
        referrerpolicy="no-referrer"
        @load="resizeFrame"
      />
      <pre
        v-else
        class="whitespace-pre-wrap break-words rounded-lg bg-surface px-3 py-3 font-sans text-xs leading-6 text-content-2"
      >{{ text }}</pre>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MessageDetail } from '@/api/types'
import { useSiteStore } from '@/stores/site'
import { useThemeStore } from '@/stores/theme'
import { formatDateTime } from '@/utils/format'
import { emailSrcdoc } from '@/utils/mailHtml'
import { parseQuotedHtml, parseQuotedText } from '@/utils/mailQuote'

const props = defineProps<{
  message: MessageDetail
}>()

const { t, locale } = useI18n()
const site = useSiteStore()
const theme = useThemeStore()
const open = ref(false)
const frame = ref<HTMLIFrameElement | null>(null)

const primary = computed(
  () => props.message.from_addr || props.message.from_email,
)
const secondary = computed(() =>
  [
    formatDateTime(props.message.date, locale.value, site.site.timezone, false),
    props.message.subject,
  ]
    .filter(Boolean)
    .join(' · '),
)

// 回复链已经按邮件头列全祖先，正文里再嵌套的旧引用只显示当前这封
// 邮件新增内容，避免同一段历史在多级卡片中重复出现。
const preview = computed(() => {
  const msg = props.message
  if (msg.html_body) {
    const parsed = parseQuotedHtml(msg.html_body)
    const html =
      parsed.hasQuote && parsed.bodyHtml.trim() ? parsed.bodyHtml : msg.html_body
    return { mode: 'html' as const, html, text: '' }
  }
  const parsed = parseQuotedText(msg.text_body || '')
  const text =
    parsed.hasQuote && parsed.body.trim() ? parsed.body : msg.text_body || ''
  return { mode: 'text' as const, html: '', text }
})

const frameHtml = computed(() =>
  preview.value.mode === 'html'
    ? emailSrcdoc(preview.value.html, theme.effectiveMode === 'dark')
    : '',
)

function toggle() {
  open.value = !open.value
}

function resizeFrame() {
  const element = frame.value
  if (!element?.contentDocument?.body) {
    return
  }
  element.style.height = `${Math.min(element.contentDocument.body.scrollHeight + 20, 420)}px`
}
</script>

<template>
  <div>
    <button
      type="button"
      class="flex w-full items-center gap-3 px-3 py-2.5 text-left transition-colors hover:bg-page/50"
      :aria-expanded="open"
      :title="open ? t('mail.view.historyCollapse') : t('mail.view.historyExpand')"
      @click="toggle"
    >
      <span class="min-w-0 flex-1">
        <span class="block truncate text-sm font-medium text-content-1">
          {{ primary }}
        </span>
        <span v-if="secondary" class="mt-0.5 block truncate text-xs text-content-3">
          {{ secondary }}
        </span>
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
    <div v-if="open" class="border-t border-line px-3 py-2.5">
      <div
        v-if="preview.mode === 'html'"
        class="mail-frame overflow-hidden rounded-lg border border-line"
      >
        <iframe
          ref="frame"
          class="mail-frame w-full min-h-16"
          :srcdoc="frameHtml"
          sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
          referrerpolicy="no-referrer"
          @load="resizeFrame"
        />
      </div>
      <pre
        v-else
        class="max-h-80 overflow-y-auto whitespace-pre-wrap break-words rounded-lg bg-page/40 px-3 py-2 font-sans text-xs leading-6 text-content-2"
      >{{ preview.text }}</pre>
    </div>
  </div>
</template>

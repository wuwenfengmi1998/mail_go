<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import Quill from 'quill'
import 'quill/dist/quill.snow.css'
import { getMessage, sendMessage } from '@/api/mail'
import type { MessageDetail } from '@/api/types'
import QuotaBar from '@/components/common/QuotaBar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import RecipientInput from '@/components/mail/RecipientInput.vue'
import { useAuthStore } from '@/stores/auth'
import { useFoldersStore } from '@/stores/folders'
import { useSiteStore } from '@/stores/site'
import { formatBytes, formatDateTime } from '@/utils/format'
import { emailSrcdoc } from '@/utils/mailHtml'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const folders = useFoldersStore()
const site = useSiteStore()

const to = ref(typeof route.query.to === 'string' ? route.query.to : '')
const cc = ref('')
const subject = ref(typeof route.query.subject === 'string' ? route.query.subject : '')
const editorRef = ref<HTMLElement | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const files = ref<File[]>([])
const sending = ref(false)
const error = ref('')
const replyTarget = ref<MessageDetail | null>(null)
const replyCardOpen = ref(false)
const replyFrame = ref<HTMLIFrameElement | null>(null)
let quill: Quill | null = null

const usedBytes = computed(() => auth.user?.used_bytes ?? 0)
const quotaBytes = computed(() => auth.user?.quota_bytes ?? 0)
const replyFrameHtml = computed(() =>
  replyTarget.value?.html_body ? emailSrcdoc(replyTarget.value.html_body) : '',
)
const replyId = computed(() => {
  const value = route.query.reply
  if (typeof value !== 'string') return 0
  const id = Number(value)
  return Number.isInteger(id) && id > 0 ? id : 0
})

onMounted(async () => {
  if (editorRef.value) {
    quill = new Quill(editorRef.value, {
      theme: 'snow',
      placeholder: t('mail.compose.bodyPlaceholder'),
      modules: {
        toolbar: [
          [{ header: [1, 2, 3, false] }],
          ['bold', 'italic', 'underline', 'strike'],
          [{ color: [] }, { background: [] }],
          [{ list: 'ordered' }, { list: 'bullet' }],
          ['link', 'image'],
          ['clean'],
        ],
      },
    })
  }
  if (replyId.value) {
    await loadReply(replyId.value)
  }
})

function formatReplySubject(value: string): string {
  const trimmed = value.trim()
  if (!trimmed) {
    return 'Re:'
  }
  if (/^(re|回复|答复)\s*[:：]/i.test(trimmed)) {
    return trimmed
  }
  return `Re: ${trimmed}`
}

async function loadReply(id: number) {
  try {
    const original = await getMessage(id)
    replyTarget.value = original
    let recipient = original.reply_to || original.from_email || ''
    const ownEmail = (auth.email || '').toLowerCase()
    if (ownEmail && recipient.toLowerCase() === ownEmail && original.to_email) {
      recipient = original.to_email
    }
    to.value = recipient
    subject.value = formatReplySubject(original.subject || '')
    quill?.setSelection(0, 0)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  }
}

function pickFiles() {
  fileInput.value?.click()
}

function onFilesSelected(event: Event) {
  const input = event.target as HTMLInputElement
  if (!input.files) return
  files.value = [...files.value, ...Array.from(input.files)]
  input.value = ''
}

function removeFile(index: number) {
  files.value = files.value.filter((_, itemIndex) => itemIndex !== index)
}

async function send() {
  error.value = ''
  if (!to.value.trim()) {
    error.value = t('mail.compose.toPlaceholder')
    return
  }
  sending.value = true
  try {
    const form = new FormData()
    form.set('to', to.value.trim())
    form.set('cc', cc.value.trim())
    form.set('subject', subject.value)
    form.set('body', quill?.getText() ?? '')
    form.set('html_body', quill?.root.innerHTML ?? '')
    if (replyTarget.value) {
      form.set('reply_to_id', String(replyTarget.value.id))
    }
    for (const file of files.value) {
      form.append('attachments', file, file.name)
    }
    await sendMessage(form)
    await folders.load(true)
    await router.push({ name: 'folder', params: { name: 'Sent' } })
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    sending.value = false
  }
}

function cancel() {
  if (window.history.length > 1) {
    router.back()
  } else {
    void router.push({ name: 'folder', params: { name: 'INBOX' } })
  }
}

function fileSize(size: number): string {
  return formatBytes(size)
}

function resizeReplyFrame() {
  const element = replyFrame.value
  if (!element?.contentDocument?.body) {
    return
  }
  element.style.height = `${Math.min(element.contentDocument.body.scrollHeight + 20, 420)}px`
}
</script>

<template>
  <MailLayout>
    <section class="flex min-h-[calc(100vh-9.5rem)] flex-col overflow-hidden rounded-2xl bg-surface shadow-sm ring-1 ring-line">
      <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3 sm:px-5">
        <button
          type="button"
          :disabled="sending"
          class="flex h-8 items-center gap-1.5 rounded-full bg-primary px-4 text-xs font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:opacity-60"
          @click="send"
        >
          <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <line x1="22" y1="2" x2="11" y2="13" />
            <polygon points="22 2 15 22 11 13 2 9 22 2" />
          </svg>
          {{ sending ? t('mail.compose.sending') : t('mail.compose.send') }}
        </button>
        <button
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
          @click="pickFiles"
        >
          <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48" />
          </svg>
          {{ t('mail.compose.attach') }}
        </button>
        <input ref="fileInput" type="file" multiple class="hidden" @change="onFilesSelected" />
        <button
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
          @click="cancel"
        >
          {{ t('mail.compose.cancel') }}
        </button>
        <span class="ml-auto text-xs text-content-3">{{ t('mail.compose.title') }}</span>
      </header>

      <section
        v-if="replyTarget"
        class="border-b border-line bg-page/30 px-4 py-3 sm:px-5"
      >
        <div class="overflow-hidden rounded-xl border border-line bg-surface text-xs">
          <button
            type="button"
            class="flex w-full items-center gap-3 px-3 py-2.5 text-left transition-colors hover:bg-page/60"
            :aria-expanded="replyCardOpen"
            :title="replyCardOpen
              ? t('mail.compose.collapseReplyContext')
              : t('mail.compose.expandReplyContext')"
            @click="replyCardOpen = !replyCardOpen"
          >
            <span class="min-w-0 flex-1">
              <span class="block truncate font-medium text-content-1">
                {{ t('mail.compose.replyingTo', { name: replyTarget.from_name || replyTarget.from_email }) }}
              </span>
              <span v-if="!replyCardOpen" class="mt-0.5 block truncate text-content-3">
                {{ replyTarget.subject || t('mail.list.noSubject') }} ·
                {{ formatDateTime(replyTarget.date, locale, site.site.timezone, false) }}
              </span>
            </span>
            <svg
              class="h-4 w-4 shrink-0 text-content-3 transition-transform"
              :class="replyCardOpen ? 'rotate-180' : ''"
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

          <div v-if="replyCardOpen" class="border-t border-line px-3 py-2.5">
            <dl class="grid gap-1 sm:grid-cols-[5.5rem_1fr]">
              <dt class="text-content-3">{{ t('mail.compose.replyFrom') }}</dt>
              <dd class="min-w-0 truncate text-content-2">
                {{ replyTarget.from_addr || replyTarget.from_email }}
              </dd>
              <dt class="text-content-3">{{ t('mail.compose.to') }}</dt>
              <dd class="min-w-0 truncate text-content-2">
                {{ replyTarget.to_addr || t('common.none') }}
              </dd>
              <dt class="text-content-3">{{ t('mail.compose.replyDate') }}</dt>
              <dd class="min-w-0 truncate text-content-2">
                {{ formatDateTime(replyTarget.date, locale, site.site.timezone, false) }}
              </dd>
              <dt class="text-content-3">{{ t('mail.compose.subject') }}</dt>
              <dd class="min-w-0 truncate text-content-2">
                {{ replyTarget.subject || t('mail.list.noSubject') }}
              </dd>
            </dl>
            <div
              v-if="replyTarget.html_body"
              class="mt-3 overflow-hidden rounded-lg border border-line bg-white"
            >
              <iframe
                ref="replyFrame"
                class="w-full min-h-16 bg-white"
                :srcdoc="replyFrameHtml"
                sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
                referrerpolicy="no-referrer"
                @load="resizeReplyFrame"
              />
            </div>
            <pre
              v-else-if="replyTarget.text_body"
              class="mt-3 max-h-80 overflow-y-auto whitespace-pre-wrap break-words rounded-lg bg-page/40 px-3 py-2 font-sans text-xs leading-6 text-content-2"
            >{{ replyTarget.text_body }}</pre>
          </div>
        </div>
      </section>

      <p v-if="error" class="m-3 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
        {{ error }}
      </p>

      <div class="grid gap-0 border-b border-line sm:grid-cols-[5.5rem_1fr] sm:items-center">
        <label class="whitespace-nowrap px-4 pt-3 text-xs text-content-3 sm:py-0 sm:pl-5 sm:text-sm">{{ t('mail.compose.to') }}</label>
        <RecipientInput
          v-model="to"
          :placeholder="t('mail.compose.toPlaceholder')"
          :aria-label="t('mail.compose.to')"
          :exclude="cc"
        />
      </div>
      <div class="grid gap-0 border-b border-line sm:grid-cols-[5.5rem_1fr] sm:items-center">
        <label class="whitespace-nowrap px-4 pt-3 text-xs text-content-3 sm:py-0 sm:pl-5 sm:text-sm">{{ t('mail.compose.cc') }}</label>
        <RecipientInput
          v-model="cc"
          :placeholder="t('mail.compose.ccPlaceholder')"
          :aria-label="t('mail.compose.cc')"
          :exclude="to"
        />
      </div>
      <div class="grid gap-0 border-b border-line sm:grid-cols-[5.5rem_1fr] sm:items-center">
        <label class="whitespace-nowrap px-4 pt-3 text-xs text-content-3 sm:py-0 sm:pl-5 sm:text-sm">{{ t('mail.compose.subject') }}</label>
        <input
          v-model="subject"
          type="text"
          :placeholder="t('mail.compose.subjectPlaceholder')"
          class="w-full border-0 bg-transparent px-4 pb-3 text-sm outline-none placeholder:text-content-3 sm:py-3 sm:pl-0"
        />
      </div>

      <div v-if="files.length" class="flex flex-wrap gap-2 border-b border-line px-4 py-3 sm:px-5">
        <span
          v-for="(file, index) in files"
          :key="`${file.name}-${index}`"
          class="flex items-center gap-2 rounded-full bg-page px-3 py-1 text-xs text-content-2"
        >
          📎 {{ file.name }}
          <span class="text-content-3">({{ fileSize(file.size) }})</span>
          <button
            type="button"
            class="text-content-3 transition-colors hover:text-red-500"
            :title="t('mail.compose.remove')"
            @click="removeFile(index)"
          >
            ✕
          </button>
        </span>
      </div>

      <div class="flex-1">
        <div ref="editorRef" class="h-full min-h-72" />
      </div>

      <footer class="flex flex-wrap items-center gap-3 border-t border-line bg-page/30 px-4 py-3 text-xs text-content-3 sm:px-5">
        <span>{{ t('mail.compose.quota') }}</span>
        <div class="w-40"><QuotaBar :used="usedBytes" :quota="quotaBytes" /></div>
        <span>{{ formatBytes(usedBytes) }} / {{ formatBytes(quotaBytes) }}</span>
      </footer>
    </section>
  </MailLayout>
</template>

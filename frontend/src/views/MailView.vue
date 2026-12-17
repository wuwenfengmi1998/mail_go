<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { deleteMessage, getMessage, purgeMessage, restoreMessage } from '@/api/mail'
import type { MessageDetail } from '@/api/types'
import AuthBadges from '@/components/common/AuthBadges.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import CalendarInviteCard from '@/components/mail/CalendarInviteCard.vue'
import MailAttachments from '@/components/mail/MailAttachments.vue'
import MailHistoryCard from '@/components/mail/MailHistoryCard.vue'
import MailReplyChainCard from '@/components/mail/MailReplyChainCard.vue'
import { useFoldersStore } from '@/stores/folders'
import { useMailSelectionStore } from '@/stores/mailSelection'
import { useSiteStore } from '@/stores/site'
import { useThemeStore } from '@/stores/theme'
import { folderLabel, formatDateTime } from '@/utils/format'
import { emailSrcdoc } from '@/utils/mailHtml'
import {
  parseQuotedHtml,
  parseQuotedText,
  type QuoteMeta,
} from '@/utils/mailQuote'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const site = useSiteStore()
const theme = useThemeStore()
const folders = useFoldersStore()
const selection = useMailSelectionStore()

const message = ref<MessageDetail | null>(null)
const loading = ref(false)
const error = ref('')
const busy = ref(false)
const frame = ref<HTMLIFrameElement | null>(null)

interface DisplayBody {
  mode: 'html' | 'text'
  html: string
  text: string
  historyHtml: string
  historyText: string
  meta: QuoteMeta
  hasHistory: boolean
}

const displayBody = computed<DisplayBody | null>(() => {
  const msg = message.value
  if (!msg) {
    return null
  }
  if (msg.html_body) {
    const parsed = parseQuotedHtml(msg.html_body)
    if (parsed.hasQuote) {
      return {
        mode: 'html',
        html: parsed.bodyHtml,
        text: '',
        historyHtml: parsed.quotedHtml,
        historyText: '',
        meta: parsed.meta,
        hasHistory: true,
      }
    }
    return {
      mode: 'html',
      html: msg.html_body,
      text: '',
      historyHtml: '',
      historyText: '',
      meta: {},
      hasHistory: false,
    }
  }
  const parsed = parseQuotedText(msg.text_body || '')
  if (parsed.hasQuote && parsed.body.trim()) {
    return {
      mode: 'text',
      html: '',
      text: parsed.body,
      historyHtml: '',
      historyText: parsed.quoted,
      meta: parsed.meta,
      hasHistory: true,
    }
  }
  return {
    mode: 'text',
    html: '',
    text: msg.text_body || '',
    historyHtml: '',
    historyText: '',
    meta: {},
    hasHistory: false,
  }
})

const frameHtml = computed(() =>
  displayBody.value?.mode === 'html'
    ? emailSrcdoc(displayBody.value.html, theme.effectiveMode === 'dark')
    : '',
)

interface DialogState {
  open: boolean
  type: 'delete' | 'purge'
  title: string
  message: string
}

const dialog = ref<DialogState>({ open: false, type: 'delete', title: '', message: '' })

const folderName = ref(String(route.params.name ?? 'INBOX'))
const messageId = Number(route.params.id)

async function load() {
  loading.value = true
  error.value = ''
  try {
    message.value = await getMessage(messageId)
    folderName.value = message.value.folder || folderName.value
    // 阅读后未读数变化，刷新侧边栏角标
    void folders.load(true)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function back() {
  const state = window.history.state as { returnTo?: unknown } | null
  const returnTo = state?.returnTo
  if (
    typeof returnTo === 'string' &&
    returnTo.startsWith('/') &&
    !returnTo.startsWith('//')
  ) {
    void router.push(returnTo)
    return
  }
  void router.push({ name: 'folder', params: { name: folderName.value } })
}

function reply() {
  if (!message.value) return
  void router.push({
    name: 'compose',
    query: { reply: String(message.value.id) },
  })
}

function openDelete() {
  if (!message.value) return
  const trash = message.value.folder === 'Trash'
  dialog.value = {
    open: true,
    type: trash ? 'purge' : 'delete',
    title: trash ? t('mail.view.permanentDelete') : t('mail.view.delete'),
    message: trash ? t('mail.view.permanentDeleteConfirm') : t('mail.view.deleteConfirm'),
  }
}

async function confirmDelete() {
  if (!message.value) return
  busy.value = true
  try {
    if (dialog.value.type === 'purge') {
      await purgeMessage(message.value.id)
    } else {
      await deleteMessage(message.value.id)
    }
    selection.removeFromAll([message.value.id])
    dialog.value.open = false
    await folders.load(true)
    back()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

async function restore() {
  if (!message.value) return
  busy.value = true
  try {
    await restoreMessage(message.value.id)
    selection.removeFromAll([message.value.id])
    await folders.load(true)
    back()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

function resizeFrame() {
  const element = frame.value
  if (!element?.contentDocument?.body) return
  element.style.height = `${element.contentDocument.body.scrollHeight + 24}px`
}
</script>

<template>
  <MailLayout>
    <section class="overflow-hidden rounded-2xl bg-surface shadow-sm ring-1 ring-line">
      <header class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3 sm:px-5">
        <button
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
          @click="back"
        >
          <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <line x1="19" y1="12" x2="5" y2="12" />
            <polyline points="12 19 5 12 12 5" />
          </svg>
          {{ t('mail.view.back') }}
        </button>
        <button
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-full bg-primary px-3 text-xs font-medium text-on-primary transition-colors hover:bg-primary-hover"
          @click="reply"
        >
          {{ t('mail.view.reply') }}
        </button>
        <template v-if="message?.folder === 'Trash' || message?.folder === 'Junk'">
          <button
            type="button"
            class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
            :disabled="busy"
            @click="restore"
          >
            {{ message?.folder === 'Trash' ? t('mail.view.restore') : t('mail.view.notSpam') }}
          </button>
        </template>
        <button
          type="button"
          class="ml-auto flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500"
          :disabled="busy"
          @click="openDelete"
        >
          {{ message?.folder === 'Trash' ? t('mail.view.permanentDelete') : t('mail.view.delete') }}
        </button>
      </header>

      <p v-if="error" class="m-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
        {{ error }}
      </p>

      <div v-if="loading" class="space-y-4 p-6">
        <div class="h-6 w-2/3 animate-pulse rounded bg-line" />
        <div class="h-4 w-1/3 animate-pulse rounded bg-line/70" />
        <div class="h-40 animate-pulse rounded-xl bg-line/40" />
      </div>

      <template v-else-if="message">
        <div class="border-b border-line px-5 py-5 sm:px-7">
          <h1 class="text-lg font-semibold leading-snug break-words">
            {{ message.subject || t('mail.list.noSubject') }}
          </h1>

          <div class="mt-4 flex items-center gap-3">
            <UserAvatar :name="message.from_email" size-class="h-10 w-10 text-sm" />
            <div class="min-w-0">
              <p class="truncate text-sm font-medium">{{ message.from_name }}</p>
              <p class="truncate text-xs text-content-3">{{ message.from_email }}</p>
            </div>
            <span class="ml-auto shrink-0 text-xs text-content-3">
              {{ formatDateTime(message.date, locale, site.site.timezone, false) }}
            </span>
          </div>

          <p v-if="message.cc_addr" class="mt-3 text-xs text-content-3">
            {{ t('mail.view.cc') }}{{ message.cc_addr }}
          </p>

          <div class="mt-4">
            <AuthBadges :message="message" />
          </div>
        </div>

        <div
          v-if="message.calendar_invite"
          class="border-b border-line px-5 py-4 sm:px-7"
        >
          <CalendarInviteCard
            :key="message.id"
            :invite="message.calendar_invite"
            :message-id="message.id"
            @responded="load"
          />
        </div>

        <MailAttachments
          v-if="message.attachments?.length"
          :attachments="message.attachments"
          class="border-b border-line px-5 py-4 sm:px-7"
        />

        <div class="px-5 py-5 sm:px-7">
          <template v-if="displayBody">
            <div
              v-if="displayBody.mode === 'html' && displayBody.html.trim()"
              class="overflow-hidden rounded-xl border border-line"
            >
              <iframe
                ref="frame"
                class="mail-frame w-full"
                :srcdoc="frameHtml"
                sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
                referrerpolicy="no-referrer"
                @load="resizeFrame"
              />
            </div>
            <pre
              v-else-if="displayBody.mode === 'text'"
              class="whitespace-pre-wrap font-sans text-sm leading-7"
            >{{ displayBody.text }}</pre>
            <MailReplyChainCard
              v-if="message.reply_chain?.length"
              class="mt-4"
              :title="t('mail.view.historyTitle')"
              :messages="message.reply_chain"
              :has-more="message.reply_chain_has_more ?? false"
              :next-offset="message.reply_chain_next_offset ?? 0"
              :owner-message-id="message.id"
            />
            <MailHistoryCard
              v-else-if="displayBody.hasHistory"
              class="mt-4"
              :meta="displayBody.meta"
              :html="displayBody.historyHtml"
              :text="displayBody.historyText"
            />
          </template>
        </div>
      </template>
    </section>

    <ConfirmDialog
      :open="dialog.open"
      :title="dialog.title"
      :message="dialog.message"
      :busy="busy"
      @confirm="confirmDelete"
      @cancel="dialog.open = false"
    />
  </MailLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import { getUnmatchedMail } from '@/api/admin'
import type { UnmatchedMailDetail } from '@/api/types'
import AuthBadges from '@/components/common/AuthBadges.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import MailAttachments from '@/components/mail/MailAttachments.vue'
import { useSiteStore } from '@/stores/site'
import { useThemeStore } from '@/stores/theme'
import { formatBytes, formatDateTime } from '@/utils/format'
import { emailSrcdoc } from '@/utils/mailHtml'

const { t, locale } = useI18n()
const route = useRoute()
const site = useSiteStore()
const theme = useThemeStore()

const message = ref<UnmatchedMailDetail | null>(null)
const loading = ref(false)
const error = ref('')

const frameHtml = computed(() =>
  message.value?.html_body
    ? emailSrcdoc(message.value.html_body, theme.effectiveMode === 'dark')
    : '',
)

onMounted(async () => {
  loading.value = true
  try {
    message.value = await getUnmatchedMail(Number(route.params.id))
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.unmatchedMails.loadDetailFailed')
  } finally {
    loading.value = false
  }
})

function kindLabel(kind: string): string {
  if (kind === 'unknown_domain') return t('admin.unmatchedMails.kindUnknownDomain')
  if (kind === 'sender_auth_failed') return t('admin.unmatchedMails.kindSenderAuthFailed')
  return t('admin.unmatchedMails.kindUnknownUser')
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader
      :title="t('admin.unmatchedMails.detailTitle')"
      :subtitle="message?.subject || t('admin.unmatchedMails.noSubject')"
    >
      <template #actions>
        <RouterLink
          :to="{ name: 'admin-unmatched-mails' }"
          class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
        >
          {{ t('admin.unmatchedMails.back') }}
        </RouterLink>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>
    <p v-if="loading" class="mt-6 text-sm text-content-3">{{ t('common.loading') }}</p>

    <template v-else-if="message">
      <div class="mt-6 rounded-xl border border-line p-4 text-sm leading-7">
        <p><span class="text-content-3">{{ t('admin.unmatchedMails.detailFrom') }}: </span><span class="font-mono">{{ message.envelope_from || '—' }}</span></p>
        <p><span class="text-content-3">{{ t('admin.unmatchedMails.detailTo') }}: </span><span class="font-mono">{{ message.envelope_to || '—' }}</span></p>
        <p>
          <span class="text-content-3">{{ t('admin.unmatchedMails.kind') }}: </span>
          <span class="rounded-full bg-page px-2 py-0.5 text-xs">{{ kindLabel(message.kind) }}</span>
        </p>
        <p><span class="text-content-3">{{ t('admin.unmatchedMails.detailClient') }}: </span><span class="font-mono">{{ message.client_ip || '—' }} / {{ message.helo || '—' }}</span></p>
        <p><span class="text-content-3">{{ t('admin.mails.sender') }}: </span>{{ message.from_addr || '—' }}</p>
        <p><span class="text-content-3">{{ t('admin.mails.recipient') }}: </span>{{ message.to_addr || '—' }}</p>
        <p v-if="message.message_id"><span class="text-content-3">Message-ID: </span><span class="font-mono text-xs">{{ message.message_id }}</span></p>
        <p><span class="text-content-3">{{ t('admin.unmatchedMails.detailTime') }}: </span>{{ formatDateTime(message.created_at, locale, site.site.timezone) }}</p>
        <p><span class="text-content-3">{{ t('admin.unmatchedMails.detailSize') }}: </span>{{ formatBytes(message.size_bytes) }}</p>
      </div>

      <div class="mt-4">
        <AuthBadges :message="message" />
      </div>

      <MailAttachments
        v-if="message.attachments?.length"
        :attachments="message.attachments"
        admin
        api-base="/admin/unmatched-mail-attachments"
        class="mt-4 rounded-xl border border-line p-4"
      />

      <div class="mt-4">
        <div v-if="message.html_body" class="overflow-hidden rounded-xl border border-line">
          <iframe
            class="mail-frame w-full"
            style="min-height: 420px"
            :srcdoc="frameHtml"
            sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"
            referrerpolicy="no-referrer"
          />
        </div>
        <pre v-else class="whitespace-pre-wrap rounded-xl border border-line p-4 font-sans text-sm leading-7">{{ message.text_body }}</pre>
      </div>

      <details class="mt-4 rounded-xl border border-line p-4">
        <summary class="cursor-pointer text-sm font-medium">{{ t('admin.unmatchedMails.detailRaw') }}</summary>
        <pre class="mt-3 overflow-x-auto whitespace-pre-wrap break-all rounded-lg bg-page p-3 font-mono text-xs leading-5">{{ message.raw_data }}</pre>
      </details>
    </template>
  </section>
</template>

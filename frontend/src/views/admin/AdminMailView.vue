<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import { downloadAdminAttachment, getMail } from '@/api/admin'
import type { MessageDetail } from '@/api/types'
import AuthBadges from '@/components/common/AuthBadges.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import { useSiteStore } from '@/stores/site'
import { saveBlob } from '@/utils/download'
import { folderLabel, formatBytes, formatDateTime } from '@/utils/format'

const { t, locale } = useI18n()
const route = useRoute()
const site = useSiteStore()

const message = ref<MessageDetail | null>(null)
const loading = ref(false)
const error = ref('')

onMounted(async () => {
  loading.value = true
  try {
    message.value = await getMail(Number(route.params.id))
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.mails.loadFailed')
  } finally {
    loading.value = false
  }
})

async function download(id: number, filename: string) {
  try {
    const blob = await downloadAdminAttachment(id)
    saveBlob(blob, filename)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.mails.title')" :subtitle="message?.subject || t('admin.mails.noSubject')">
      <template #actions>
        <RouterLink
          :to="{ name: 'admin-mails' }"
          class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
        >
          {{ t('admin.mails.back') }}
        </RouterLink>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>
    <p v-if="loading" class="mt-6 text-sm text-content-3">{{ t('common.loading') }}</p>

    <template v-else-if="message">
      <div class="mt-6 rounded-xl border border-line p-4 text-sm leading-7">
        <p>
          <span class="text-content-3">{{ t('admin.mails.sender') }}: </span>
          {{ message.from_name }}
          <span v-if="message.from_email && message.from_email !== message.from_name" class="text-content-3">
            &lt;{{ message.from_email }}&gt;
          </span>
        </p>
        <p><span class="text-content-3">{{ t('admin.mails.recipient') }}: </span>{{ message.to_addr }}</p>
        <p v-if="message.cc_addr"><span class="text-content-3">{{ t('admin.mails.cc') }}</span>{{ message.cc_addr }}</p>
        <p><span class="text-content-3">{{ t('admin.mails.owner') }}: </span>{{ message.owner_username || '—' }}</p>
        <p><span class="text-content-3">{{ t('admin.mails.folder') }}: </span>{{ folderLabel(t, message.folder) }}</p>
        <p><span class="text-content-3">{{ t('admin.mails.time') }}</span>{{ formatDateTime(message.date, locale, site.site.timezone) }}</p>
      </div>

      <div class="mt-4">
        <AuthBadges :message="message" />
      </div>

      <div class="mt-4">
        <div v-if="message.html_body" class="overflow-hidden rounded-xl border border-line">
          <iframe
            class="w-full bg-white"
            style="min-height: 420px"
            :srcdoc="message.html_body"
            sandbox="allow-same-origin"
            referrerpolicy="no-referrer"
          />
        </div>
        <pre v-else class="whitespace-pre-wrap rounded-xl border border-line p-4 font-sans text-sm leading-7">{{ message.text_body }}</pre>
      </div>

      <div v-if="message.attachments?.length" class="mt-5">
        <h2 class="mb-2 text-sm font-medium">{{ t('admin.mails.attachments') }}</h2>
        <div class="flex flex-wrap gap-2">
          <button
            v-for="attachment in message.attachments"
            :key="attachment.id"
            type="button"
            class="flex items-center gap-2 rounded-full border border-line bg-page px-3 py-1.5 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
            @click="download(attachment.id, attachment.file_name)"
          >
            📎 {{ attachment.file_name }}
            <span class="text-content-3">({{ formatBytes(attachment.file_size) }})</span>
          </button>
        </div>
      </div>
    </template>
  </section>
</template>

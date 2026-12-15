<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import { getMail } from '@/api/admin'
import type { MessageDetail } from '@/api/types'
import AuthBadges from '@/components/common/AuthBadges.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import MailAttachments from '@/components/mail/MailAttachments.vue'
import { useSiteStore } from '@/stores/site'
import { useThemeStore } from '@/stores/theme'
import { folderLabel, formatDateTime } from '@/utils/format'
import { emailSrcdoc } from '@/utils/mailHtml'

const { t, locale } = useI18n()
const route = useRoute()
const site = useSiteStore()
const theme = useThemeStore()

const message = ref<MessageDetail | null>(null)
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
    message.value = await getMail(Number(route.params.id))
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.mails.loadFailed')
  } finally {
    loading.value = false
  }
})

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

      <MailAttachments
        v-if="message.attachments?.length"
        :attachments="message.attachments"
        admin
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
    </template>
  </section>
</template>

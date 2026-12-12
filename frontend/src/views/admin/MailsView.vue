<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { getMails } from '@/api/admin'
import type { MessageSummary } from '@/api/types'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import { useSiteStore } from '@/stores/site'
import { folderLabel, formatDateTime } from '@/utils/format'

const PAGE_SIZE = 20
const folderOptions = ['', 'INBOX', 'Sent', 'Drafts', 'Junk', 'Trash']

const { t, locale } = useI18n()
const router = useRouter()
const site = useSiteStore()

const items = ref<MessageSummary[]>([])
const total = ref(0)
const page = ref(1)
const folder = ref('')
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getMails(page.value, PAGE_SIZE, folder.value)
    items.value = response.items
    total.value = response.total
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.mails.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function selectFolder(value: string) {
  folder.value = value
  page.value = 1
  void load()
}

function goPage(value: number) {
  page.value = value
  void load()
}

function openMail(message: MessageSummary) {
  void router.push({ name: 'admin-mail', params: { id: message.id } })
}

function folderText(value: string): string {
  return value ? folderLabel(t, value) : '—'
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.mails.title')" :subtitle="t('admin.mails.subtitle')" />

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div class="mt-5 flex flex-wrap gap-1.5">
      <button
        v-for="option in folderOptions"
        :key="option || 'all'"
        type="button"
        class="h-8 rounded-full px-3 text-xs transition-colors"
        :class="
          folder === option
            ? 'bg-primary font-medium text-on-primary'
            : 'border border-line text-content-2 hover:border-primary hover:text-primary'
        "
        @click="selectFolder(option)"
      >
        {{ option ? folderLabel(t, option) : t('admin.mails.all') }}
      </button>
    </div>

    <div class="mt-4 overflow-x-auto">
      <table class="w-full min-w-[900px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">{{ t('admin.mails.sender') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.mails.recipient') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.mails.subject') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.mails.owner') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.mails.folder') }}</th>
            <th class="py-2 font-medium">{{ t('admin.mails.date') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="6" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="6" class="py-8 text-center text-content-3">{{ t('admin.mails.empty') }}</td>
          </tr>
          <template v-else>
          <tr
            v-for="message in items"
            :key="message.id"
            class="cursor-pointer transition-colors hover:bg-page"
            @click="openMail(message)"
          >
            <td class="max-w-56 truncate py-3 pr-4">{{ message.from_name }}</td>
            <td class="max-w-56 truncate py-3 pr-4">{{ message.to_email }}</td>
            <td class="max-w-72 truncate py-3 pr-4">
              {{ message.subject || t('admin.mails.noSubject') }}
            </td>
            <td class="py-3 pr-4">{{ message.owner_username || '—' }}</td>
            <td class="py-3 pr-4">{{ folderText(message.folder) }}</td>
            <td class="whitespace-nowrap py-3">{{ formatDateTime(message.date, locale, site.site.timezone, false) }}</td>
          </tr>
          </template>
        </tbody>
      </table>
    </div>

    <PaginationBar :page="page" :page-size="PAGE_SIZE" :total="total" @update:page="goPage" />
  </section>
</template>

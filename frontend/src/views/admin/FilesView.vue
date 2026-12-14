<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import {
  deleteAdminAttachment,
  downloadAdminAttachment,
  getAttachments,
  recalculateUserUsage,
} from '@/api/admin'
import type { AdminAttachment } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import { useSiteStore } from '@/stores/site'
import { saveBlob } from '@/utils/download'
import { formatBytes, formatDateTime } from '@/utils/format'

const PAGE_SIZE = 20

// 与后端 isPreviewableImage 白名单保持一致：仅栅格图片可 inline 预览。
const PREVIEWABLE_TYPES = new Set([
  'image/png',
  'image/jpeg',
  'image/jpg',
  'image/gif',
  'image/webp',
  'image/bmp',
  'image/avif',
  'image/x-icon',
  'image/vnd.microsoft.icon',
])

const { t, locale } = useI18n()
const site = useSiteStore()

const items = ref<AdminAttachment[]>([])
const total = ref(0)
const page = ref(1)
const keyword = ref('')
const appliedQuery = ref('')
const loading = ref(false)
const error = ref('')
const notice = ref('')

const target = ref<AdminAttachment | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')

const recalcOpen = ref(false)
const recalcBusy = ref(false)
const recalcError = ref('')

function contentTypeOf(item: AdminAttachment): string {
  return item.content_type.split(';')[0]?.trim().toLowerCase() ?? ''
}

function isPreviewableImage(item: AdminAttachment): boolean {
  return PREVIEWABLE_TYPES.has(contentTypeOf(item))
}

function previewUrl(id: number): string {
  return `/api/admin/attachments/${id}/preview`
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getAttachments(page.value, PAGE_SIZE, appliedQuery.value)
    items.value = response.items
    total.value = response.total
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.files.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function applySearch() {
  appliedQuery.value = keyword.value.trim()
  page.value = 1
  notice.value = ''
  void load()
}

function resetSearch() {
  keyword.value = ''
  applySearch()
}

function goPage(value: number) {
  page.value = value
  void load()
}

async function download(item: AdminAttachment) {
  error.value = ''
  try {
    const blob = await downloadAdminAttachment(item.id)
    saveBlob(blob, item.file_name)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  }
}

function openDelete(item: AdminAttachment) {
  deleteError.value = ''
  target.value = item
}

function closeDelete() {
  if (deleteBusy.value) return
  target.value = null
  deleteError.value = ''
}

async function confirmDelete() {
  if (!target.value) return
  deleteBusy.value = true
  deleteError.value = ''
  notice.value = ''
  try {
    await deleteAdminAttachment(target.value.id)
    target.value = null
    if (items.value.length === 1 && page.value > 1) {
      page.value -= 1
    }
    await load()
  } catch (err) {
    deleteError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    deleteBusy.value = false
  }
}

function openRecalc() {
  recalcError.value = ''
  recalcOpen.value = true
}

function closeRecalc() {
  if (recalcBusy.value) return
  recalcOpen.value = false
  recalcError.value = ''
}

async function confirmRecalc() {
  recalcBusy.value = true
  recalcError.value = ''
  notice.value = ''
  try {
    const response = await recalculateUserUsage()
    recalcOpen.value = false
    notice.value = t('admin.files.recalculated', { count: response.updated_users })
    await load()
  } catch (err) {
    recalcError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    recalcBusy.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.files.title')" :subtitle="t('admin.files.subtitle')">
      <template #actions>
        <button
          type="button"
          class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
          @click="openRecalc"
        >
          {{ t('admin.files.recalculate') }}
        </button>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>
    <p v-if="notice" class="mt-4 rounded-lg bg-primary/10 px-3 py-2 text-xs text-primary">
      {{ notice }}
    </p>

    <form class="mt-5 flex flex-wrap gap-2" @submit.prevent="applySearch">
      <input
        v-model="keyword"
        type="text"
        :placeholder="t('admin.files.searchPlaceholder')"
        class="h-9 min-w-0 flex-1 rounded-lg border border-line bg-surface px-3 text-xs outline-none focus:border-primary sm:max-w-sm"
      />
      <button
        type="submit"
        class="h-9 rounded-full bg-primary px-4 text-xs font-medium text-on-primary transition-colors hover:bg-primary-hover"
      >
        {{ t('admin.files.search') }}
      </button>
      <button
        type="button"
        class="h-9 rounded-full border border-line px-4 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
        @click="resetSearch"
      >
        {{ t('admin.files.reset') }}
      </button>
    </form>

    <div class="mt-4 overflow-x-auto">
      <table class="w-full min-w-[1100px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">ID</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.files.fileName') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.files.size') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.files.type') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.files.owner') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.files.message') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.files.createdAt') }}</th>
            <th class="py-2 font-medium">{{ t('admin.files.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="8" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="8" class="py-8 text-center text-content-3">{{ t('admin.files.empty') }}</td>
          </tr>
          <template v-else>
            <tr v-for="item in items" :key="item.id">
              <td class="py-3 pr-4 text-content-3">{{ item.id }}</td>
              <td class="max-w-56 truncate py-3 pr-4 font-medium" :title="item.file_name">
                {{ item.file_name }}
              </td>
              <td class="whitespace-nowrap py-3 pr-4">{{ formatBytes(item.file_size) }}</td>
              <td class="max-w-40 truncate py-3 pr-4 text-xs text-content-3" :title="item.content_type">
                {{ item.content_type || '—' }}
              </td>
              <td class="max-w-52 truncate py-3 pr-4" :title="item.owner_email">
                {{ item.owner_email || '—' }}
              </td>
              <td class="max-w-64 truncate py-3 pr-4">
                <RouterLink
                  v-if="item.message_exists"
                  :to="{ name: 'admin-mail', params: { id: item.message_id } }"
                  class="text-content-2 transition-colors hover:text-primary"
                  :title="item.message_subject || t('admin.mails.noSubject')"
                >
                  {{ item.message_subject || t('admin.mails.noSubject') }}
                </RouterLink>
                <span v-else class="text-xs text-content-3">{{ t('admin.files.orphan') }}</span>
              </td>
              <td class="whitespace-nowrap py-3 pr-4">
                {{ formatDateTime(item.created_at, locale, site.site.timezone, false) }}
              </td>
              <td class="py-3">
                <div class="flex flex-wrap gap-1.5">
                  <button
                    type="button"
                    class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                    @click="download(item)"
                  >
                    {{ t('admin.files.download') }}
                  </button>
                  <a
                    v-if="isPreviewableImage(item)"
                    :href="previewUrl(item.id)"
                    target="_blank"
                    rel="noopener"
                    class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                  >
                    {{ t('admin.files.preview') }}
                  </a>
                  <button
                    type="button"
                    class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500"
                    @click="openDelete(item)"
                  >
                    {{ t('common.delete') }}
                  </button>
                </div>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>

    <PaginationBar :page="page" :page-size="PAGE_SIZE" :total="total" @update:page="goPage" />

    <ConfirmDialog
      :open="Boolean(target)"
      :title="t('common.delete')"
      :message="t('admin.files.deleteConfirm', { name: target?.file_name ?? '' })"
      :busy="deleteBusy"
      :error="deleteError"
      @confirm="confirmDelete"
      @cancel="closeDelete"
    />

    <ConfirmDialog
      :open="recalcOpen"
      :title="t('admin.files.recalculate')"
      :message="t('admin.files.recalculateConfirm')"
      :confirm-label="t('admin.files.recalculate')"
      :busy="recalcBusy"
      :error="recalcError"
      :danger="false"
      @confirm="confirmRecalc"
      @cancel="closeRecalc"
    />
  </section>
</template>

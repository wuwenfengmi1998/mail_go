<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  batchDeleteContacts,
  dedupeContacts,
  deleteContact,
  exportContacts,
  getContact,
  getContacts,
  importContacts,
  type ContactImportResult,
} from '@/api/contacts'
import type { Contact, ContactBook } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import ContactDetailDialog from '@/components/contacts/ContactDetailDialog.vue'
import ContactFormDialog from '@/components/contacts/ContactFormDialog.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import { saveBlob } from '@/utils/download'
import { avatarStyle } from '@/utils/format'

const PAGE_SIZE = 20

const { t } = useI18n()

const items = ref<Contact[]>([])
const total = ref(0)
const page = ref(1)
const book = ref<ContactBook>('default')
const searchInput = ref('')
const query = ref('')
const loading = ref(false)
const error = ref('')
const notice = ref('')
const selectedIds = ref<Set<number>>(new Set())
const selectAllInput = ref<HTMLInputElement | null>(null)

const detailOpen = ref(false)
const detailContact = ref<Contact | null>(null)
const detailLoading = ref(false)

const formOpen = ref(false)
const editingContact = ref<Contact | null>(null)

const deleteTarget = ref<Contact | null>(null)
const deleteBusy = ref(false)
const deleteError = ref('')

const batchConfirmOpen = ref(false)
const batchBusy = ref(false)
const batchError = ref('')

const importInput = ref<HTMLInputElement | null>(null)
const importBusy = ref(false)
const importResult = ref<ContactImportResult | null>(null)
const importResultOpen = ref(false)
const exportMenuOpen = ref(false)
const exportBusy = ref(false)
const dedupeConfirmOpen = ref(false)
const dedupeBusy = ref(false)
const dedupeError = ref('')

let loadSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | undefined

const isCollected = computed(() => book.value === 'collected')
const pageSubtitle = computed(() =>
  isCollected.value ? t('contacts.collectedSubtitle') : t('contacts.subtitle'),
)
const columnCount = computed(() => (isCollected.value ? 2 : 6))

const allSelected = computed(
  () => items.value.length > 0 && items.value.every((item) => selectedIds.value.has(item.id)),
)
const selectedCount = computed(() => selectedIds.value.size)
const partiallySelected = computed(() => selectedCount.value > 0 && !allSelected.value)

watchEffect(() => {
  if (selectAllInput.value) {
    selectAllInput.value.indeterminate = partiallySelected.value
  }
})

async function load() {
  const seq = ++loadSeq
  loading.value = true
  error.value = ''
  try {
    const response = await getContacts(page.value, PAGE_SIZE, query.value, book.value)
    if (seq !== loadSeq) {
      return
    }
    items.value = response.items
    total.value = response.total
    selectedIds.value = new Set()
  } catch (err) {
    if (seq === loadSeq) {
      error.value = err instanceof Error ? err.message : t('contacts.loadFailed')
    }
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

onMounted(load)

watch(searchInput, (value) => {
  if (searchTimer) {
    clearTimeout(searchTimer)
  }
  searchTimer = setTimeout(() => {
    searchTimer = undefined
    const next = value.trim()
    if (next === query.value) {
      return
    }
    query.value = next
    page.value = 1
    void load()
  }, 300)
})

onUnmounted(() => {
  if (searchTimer) {
    clearTimeout(searchTimer)
  }
})

function clearSearch() {
  searchInput.value = ''
  if (query.value) {
    query.value = ''
    page.value = 1
    void load()
  }
}

function goPage(value: number) {
  page.value = value
  void load()
}

function switchBook(next: ContactBook) {
  if (book.value === next) {
    return
  }
  book.value = next
  page.value = 1
  query.value = ''
  searchInput.value = ''
  selectedIds.value = new Set()
  notice.value = ''
  error.value = ''
  closeDetail()
  formOpen.value = false
  void load()
}

function toggleRow(id: number) {
  const next = new Set(selectedIds.value)
  if (next.has(id)) {
    next.delete(id)
  } else {
    next.add(id)
  }
  selectedIds.value = next
}

function toggleAll() {
  if (allSelected.value) {
    selectedIds.value = new Set()
    return
  }
  selectedIds.value = new Set(items.value.map((item) => item.id))
}

async function openDetail(id: number) {
  error.value = ''
  detailLoading.value = true
  try {
    detailContact.value = await getContact(id, book.value)
    detailOpen.value = true
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('contacts.loadFailed')
  } finally {
    detailLoading.value = false
  }
}

function closeDetail() {
  detailOpen.value = false
  detailContact.value = null
}

function openCreate() {
  editingContact.value = null
  formOpen.value = true
}

function openEdit(contact: Contact) {
  detailOpen.value = false
  detailContact.value = null
  editingContact.value = contact
  formOpen.value = true
}

async function onSaved() {
  formOpen.value = false
  editingContact.value = null
  notice.value = t('contacts.saved')
  setTimeout(() => {
    if (notice.value === t('contacts.saved')) {
      notice.value = ''
    }
  }, 2500)
  await load()
}

function requestDelete(contact: Contact) {
  detailOpen.value = false
  detailContact.value = null
  deleteTarget.value = contact
  deleteError.value = ''
}

async function confirmDelete() {
  if (!deleteTarget.value) {
    return
  }
  deleteBusy.value = true
  deleteError.value = ''
  try {
    await deleteContact(deleteTarget.value.id)
    deleteTarget.value = null
    await load()
  } catch (err) {
    deleteError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    deleteBusy.value = false
  }
}

function openBatchDelete() {
  if (!selectedCount.value) {
    return
  }
  batchError.value = ''
  batchConfirmOpen.value = true
}

async function confirmBatchDelete() {
  batchBusy.value = true
  batchError.value = ''
  try {
    await batchDeleteContacts(Array.from(selectedIds.value))
    batchConfirmOpen.value = false
    await load()
  } catch (err) {
    batchError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    batchBusy.value = false
  }
}

function emailSummary(contact: Contact): string {
  return contact.emails.map((item) => item.value).filter(Boolean).join(', ') || '—'
}

function phoneSummary(contact: Contact): string {
  return contact.phones.map((item) => item.value).filter(Boolean).join(', ') || '—'
}

function primaryEmail(contact: Contact): string {
  return contact.emails.find((item) => item.value.trim())?.value.trim() ?? ''
}

function pickImportFile() {
  importInput.value?.click()
}

async function onImportFileSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) {
    return
  }
  importBusy.value = true
  error.value = ''
  try {
    const result = await importContacts(file, book.value)
    importResult.value = result
    importResultOpen.value = true
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('contacts.importFailed')
  } finally {
    importBusy.value = false
  }
}

async function doExport(format: 'vcard' | 'csv') {
  exportMenuOpen.value = false
  exportBusy.value = true
  error.value = ''
  try {
    const blob = await exportContacts(format, book.value)
    saveBlob(blob, format === 'csv' ? 'contacts.csv' : 'contacts.vcf')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('contacts.exportFailed')
  } finally {
    exportBusy.value = false
  }
}

function openDedupeConfirm() {
  dedupeError.value = ''
  dedupeConfirmOpen.value = true
}

async function confirmDedupe() {
  dedupeBusy.value = true
  dedupeError.value = ''
  try {
    const result = await dedupeContacts()
    dedupeConfirmOpen.value = false
    notice.value =
      result.groups > 0
        ? t('contacts.dedupeDone', { groups: result.groups, removed: result.removed })
        : t('contacts.dedupeNone')
    await load()
  } catch (err) {
    dedupeError.value = err instanceof Error ? err.message : t('contacts.dedupeFailed')
  } finally {
    dedupeBusy.value = false
  }
}
</script>

<template>
  <MailLayout>
    <section class="rounded-2xl bg-surface p-5 shadow-sm ring-1 ring-line sm:p-7">
      <PageHeader :title="t('contacts.title')" :subtitle="pageSubtitle">
        <template #actions>
          <span v-if="detailLoading" class="text-xs text-content-3">{{ t('common.loading') }}</span>
          <button
            v-if="!isCollected"
            type="button"
            class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
            @click="openCreate"
          >
            + {{ t('contacts.add') }}
          </button>
        </template>
      </PageHeader>

      <div class="mt-4 inline-flex rounded-full border border-line bg-page p-1">
        <button
          type="button"
          class="h-8 rounded-full px-4 text-sm transition-colors"
          :class="
            book === 'default'
              ? 'bg-surface font-medium text-primary shadow-sm'
              : 'text-content-2 hover:text-primary'
          "
          @click="switchBook('default')"
        >
          {{ t('contacts.books.default') }}
        </button>
        <button
          type="button"
          class="h-8 rounded-full px-4 text-sm transition-colors"
          :class="
            book === 'collected'
              ? 'bg-surface font-medium text-primary shadow-sm'
              : 'text-content-2 hover:text-primary'
          "
          @click="switchBook('collected')"
        >
          {{ t('contacts.books.collected') }}
        </button>
      </div>

      <div class="mt-5 flex flex-wrap items-center gap-2">
        <div class="flex h-9 min-w-0 flex-1 items-center gap-2 rounded-full border border-line bg-page px-3 sm:max-w-sm">
          <svg class="h-4 w-4 shrink-0 text-content-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5" />
          </svg>
          <input
            v-model="searchInput"
            type="search"
            :placeholder="t('contacts.searchPlaceholder')"
            :aria-label="t('common.search')"
            class="h-full min-w-0 flex-1 bg-transparent text-sm outline-none placeholder:text-content-3"
          />
          <button
            v-if="searchInput"
            type="button"
            class="text-content-3 transition-colors hover:text-content-1"
            :aria-label="t('common.close')"
            @click="clearSearch"
          >
            ×
          </button>
        </div>
        <button
          v-if="!isCollected && selectedCount > 0"
          type="button"
          class="h-9 rounded-full border border-red-400/70 px-4 text-sm text-red-500 transition-colors hover:bg-red-500/10"
          @click="openBatchDelete"
        >
          {{ t('contacts.batchDelete') }} ({{ selectedCount }})
        </button>
        <template v-if="!isCollected">
          <button
            type="button"
            :disabled="importBusy"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary disabled:opacity-60"
            @click="pickImportFile"
          >
            {{ importBusy ? t('contacts.importing') : t('contacts.import') }}
          </button>
          <input
            ref="importInput"
            type="file"
            accept=".vcf,.vcard,.csv"
            class="hidden"
            @change="onImportFileSelected"
          />
          <button
            type="button"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
            @click="openDedupeConfirm"
          >
            {{ t('contacts.dedupe') }}
          </button>
        </template>
        <div class="relative">
          <button
            type="button"
            :disabled="exportBusy"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary disabled:opacity-60"
            :aria-expanded="exportMenuOpen"
            @click="exportMenuOpen = !exportMenuOpen"
          >
            {{ exportBusy ? t('contacts.exporting') : t('contacts.export') }} ▾
          </button>
          <template v-if="exportMenuOpen">
            <div class="fixed inset-0 z-10" @click="exportMenuOpen = false" />
            <div class="absolute right-0 top-full z-20 mt-1 w-44 overflow-hidden rounded-xl border border-line bg-surface p-1 shadow-lg">
              <button
                type="button"
                class="flex w-full items-center rounded-lg px-3 py-2 text-left text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
                @click="doExport('vcard')"
              >
                {{ t('contacts.exportVCard') }}
              </button>
              <button
                type="button"
                class="flex w-full items-center rounded-lg px-3 py-2 text-left text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
                @click="doExport('csv')"
              >
                {{ t('contacts.exportCsv') }}
              </button>
            </div>
          </template>
        </div>
      </div>

      <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
        {{ error }}
      </p>
      <p v-if="notice" class="mt-4 rounded-lg bg-primary/10 px-3 py-2 text-xs text-primary">
        {{ notice }}
      </p>

      <div class="mt-4 overflow-x-auto">
        <table class="w-full text-sm" :class="isCollected ? '' : 'min-w-[760px]'">
          <thead>
            <tr class="border-b border-line text-left text-xs text-content-3">
              <th v-if="!isCollected" class="w-10 py-2 pr-2 font-medium">
                <input
                  ref="selectAllInput"
                  type="checkbox"
                  class="h-4 w-4 accent-[var(--app-primary)]"
                  :checked="allSelected"
                  :aria-label="t('contacts.selectAll')"
                  @change="toggleAll"
                />
              </th>
              <th class="py-2 pr-4 font-medium">{{ t('contacts.displayName') }}</th>
              <th class="py-2 pr-4 font-medium">{{ t('contacts.emails') }}</th>
              <th v-if="!isCollected" class="py-2 pr-4 font-medium">{{ t('contacts.phones') }}</th>
              <th v-if="!isCollected" class="py-2 pr-4 font-medium">{{ t('contacts.organization') }}</th>
              <th v-if="!isCollected" class="py-2 font-medium">{{ t('common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-line/70">
            <tr v-if="loading">
              <td :colspan="columnCount" class="py-10 text-center text-content-3">{{ t('common.loading') }}</td>
            </tr>
            <tr v-else-if="!items.length">
              <td :colspan="columnCount">
                <EmptyState :text="query ? t('contacts.searchEmpty') : t('contacts.empty')" icon="📇" />
              </td>
            </tr>
            <template v-else>
              <tr
                v-for="item in items"
                :key="item.id"
                class="cursor-pointer transition-colors hover:bg-page/70"
                @click="openDetail(item.id)"
              >
                <td v-if="!isCollected" class="py-3 pr-2" @click.stop>
                  <input
                    type="checkbox"
                    class="h-4 w-4 accent-[var(--app-primary)]"
                    :checked="selectedIds.has(item.id)"
                    :aria-label="t('contacts.selectRow', { name: item.fn })"
                    @change="toggleRow(item.id)"
                  />
                </td>
                <td class="py-3 pr-4">
                  <div class="flex items-center gap-2.5">
                    <UserAvatar
                      v-if="isCollected"
                      :name="primaryEmail(item) || item.fn"
                      size-class="h-8 w-8 text-xs"
                    />
                    <img
                      v-else-if="item.photo"
                      :src="item.photo"
                      :alt="item.fn"
                      class="h-8 w-8 shrink-0 rounded-full object-cover ring-1 ring-line"
                    />
                    <span
                      v-else
                      class="grid h-8 w-8 shrink-0 place-items-center rounded-full text-xs font-semibold"
                      :style="avatarStyle(item.fn || item.uid)"
                    >
                      {{ (item.fn || '?').slice(0, 1).toUpperCase() }}
                    </span>
                    <div class="min-w-0">
                      <p class="truncate font-medium">{{ item.fn }}</p>
                      <p v-if="!isCollected && item.nickname" class="truncate text-xs text-content-3">{{ item.nickname }}</p>
                    </div>
                  </div>
                </td>
                <td class="max-w-[240px] truncate py-3 pr-4 text-content-2">{{ emailSummary(item) }}</td>
                <td v-if="!isCollected" class="max-w-[200px] truncate py-3 pr-4 text-content-2">{{ phoneSummary(item) }}</td>
                <td v-if="!isCollected" class="max-w-[200px] truncate py-3 pr-4 text-content-2">
                  {{ [item.title, item.organization].filter(Boolean).join(' · ') || '—' }}
                </td>
                <td v-if="!isCollected" class="py-3" @click.stop>
                  <div class="flex flex-wrap gap-1.5">
                    <button
                      type="button"
                      class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                      @click="openEdit(item)"
                    >
                      {{ t('common.edit') }}
                    </button>
                    <button
                      type="button"
                      class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500"
                      @click="requestDelete(item)"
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
    </section>

    <!-- 详情 -->
    <ContactDetailDialog
      :open="detailOpen && Boolean(detailContact)"
      :contact="detailContact"
      :readonly="isCollected"
      :collected="isCollected"
      @close="closeDetail"
      @edit="openEdit"
      @delete="requestDelete"
    />

    <ContactFormDialog
      :open="formOpen"
      :contact="editingContact"
      @saved="onSaved"
      @close="formOpen = false"
    />

    <ConfirmDialog
      :open="Boolean(deleteTarget)"
      :title="t('common.delete')"
      :message="t('contacts.deleteConfirm', { name: deleteTarget?.fn ?? '' })"
      :busy="deleteBusy"
      :error="deleteError"
      @confirm="confirmDelete"
      @cancel="deleteTarget = null"
    />

    <ConfirmDialog
      :open="batchConfirmOpen"
      :title="t('contacts.batchDelete')"
      :message="t('contacts.batchDeleteConfirm', { count: selectedCount })"
      :busy="batchBusy"
      :error="batchError"
      @confirm="confirmBatchDelete"
      @cancel="batchConfirmOpen = false"
    />

    <ConfirmDialog
      :open="dedupeConfirmOpen"
      :title="t('contacts.dedupe')"
      :message="t('contacts.dedupeConfirm')"
      :busy="dedupeBusy"
      :error="dedupeError"
      :danger="false"
      @confirm="confirmDedupe"
      @cancel="dedupeConfirmOpen = false"
    />

    <Teleport to="body">
      <div
        v-if="importResultOpen && importResult"
        class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
        @click.self="importResultOpen = false"
      >
        <div
          role="dialog"
          aria-modal="true"
          :aria-label="t('contacts.importResultTitle')"
          class="flex max-h-[80vh] w-full max-w-md flex-col overflow-hidden rounded-2xl bg-surface shadow-xl"
        >
          <div class="border-b border-line px-5 py-4">
            <h2 class="text-base font-semibold">{{ t('contacts.importResultTitle') }}</h2>
          </div>
          <div class="min-h-0 flex-1 overflow-y-auto px-5 py-4">
            <p class="text-sm text-content-2">
              {{
                t('contacts.importSummary', {
                  total: importResult.total,
                  imported: importResult.imported,
                  merged: importResult.merged,
                  skipped: importResult.skipped,
                  failed: importResult.failed,
                })
              }}
            </p>
            <ul
              v-if="importResult.errors.length"
              class="mt-3 max-h-48 space-y-1 overflow-y-auto rounded-lg bg-red-500/10 p-3 text-xs text-red-500 dark:text-red-400"
            >
              <li v-for="(item, index) in importResult.errors" :key="index">{{ item }}</li>
            </ul>
          </div>
          <div class="flex justify-end border-t border-line px-5 py-3">
            <button
              type="button"
              class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
              @click="importResultOpen = false"
            >
              {{ t('common.close') }}
            </button>
          </div>
        </div>
      </div>
    </Teleport>
  </MailLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import {
  batchDeleteUnmatchedMails,
  clearUnmatchedMails,
  deleteUnmatchedMail,
  getUnmatchedMails,
  updateUnmatchedSettings,
} from '@/api/admin'
import type { UnmatchedMail } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import StatCard from '@/components/common/StatCard.vue'
import { useSiteStore } from '@/stores/site'
import { formatBytes, formatDateTime } from '@/utils/format'

const PAGE_SIZE = 20
const GB = 1024 * 1024 * 1024

const { t, locale } = useI18n()
const router = useRouter()
const site = useSiteStore()

const form = reactive({
  q: '',
  kind: '',
  from: '',
  to: '',
})
const applied = reactive({ ...form })
const page = ref(1)
const total = ref(0)
const items = ref<UnmatchedMail[]>([])
const loading = ref(false)
const error = ref('')
const notice = ref('')

const enabled = ref(true)
const quotaBytes = ref(0)
const usedBytes = ref(0)
const quotaInput = ref('5')
const settingsBusy = ref(false)
const quotaBusy = ref(false)

const selectedIds = ref<number[]>([])
const selectAllInput = ref<HTMLInputElement | null>(null)
const allSelected = computed(
  () =>
    items.value.length > 0 &&
    items.value.every((item) => selectedIds.value.includes(item.id)),
)
const partiallySelected = computed(() => {
  if (!items.value.length) {
    return false
  }
  const count = items.value.filter((item) => selectedIds.value.includes(item.id)).length
  return count > 0 && count < items.value.length
})
watch(partiallySelected, async (value) => {
  await nextTick()
  if (selectAllInput.value) {
    selectAllInput.value.indeterminate = value
  }
})

const usagePercent = computed(() => {
  if (quotaBytes.value <= 0) {
    return 0
  }
  return Math.min(100, Math.round((usedBytes.value / quotaBytes.value) * 100))
})

type ConfirmMode = 'single' | 'batch' | 'clear'
const confirmMode = ref<ConfirmMode | null>(null)
const confirmIds = ref<number[]>([])
const confirmError = ref('')
const busy = ref(false)

const confirmOpen = computed(() => confirmMode.value !== null)
const confirmTitle = computed(() => {
  switch (confirmMode.value) {
    case 'single':
      return t('admin.unmatchedMails.delete')
    case 'batch':
      return t('admin.unmatchedMails.batchDelete')
    case 'clear':
      return t('admin.unmatchedMails.clearAll')
    default:
      return ''
  }
})
const confirmMessage = computed(() => {
  switch (confirmMode.value) {
    case 'single':
      return t('admin.unmatchedMails.deleteConfirm')
    case 'batch':
      return t('admin.unmatchedMails.batchConfirm', { count: confirmIds.value.length })
    case 'clear':
      return t('admin.unmatchedMails.clearConfirm', {
        count: total.value,
        size: formatBytes(usedBytes.value),
      })
    default:
      return ''
  }
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getUnmatchedMails({
      page: page.value,
      pageSize: PAGE_SIZE,
      ...applied,
    })
    items.value = response.items
    total.value = response.total
    enabled.value = response.enabled
    quotaBytes.value = response.quota_bytes
    usedBytes.value = response.used_bytes
    quotaInput.value = String(Math.max(1, Math.round(response.quota_bytes / GB)))
    const pageIds = new Set(response.items.map((item) => item.id))
    selectedIds.value = selectedIds.value.filter((id) => pageIds.has(id))
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.unmatchedMails.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function applyFilters() {
  Object.assign(applied, form)
  page.value = 1
  selectedIds.value = []
  void load()
}

function resetFilters() {
  form.q = ''
  form.kind = ''
  form.from = ''
  form.to = ''
  applyFilters()
}

function goPage(value: number) {
  page.value = value
  selectedIds.value = []
  void load()
}

async function toggleEnabled() {
  const next = !enabled.value
  settingsBusy.value = true
  error.value = ''
  notice.value = ''
  try {
    const response = await updateUnmatchedSettings({ enabled: next })
    enabled.value = response.enabled
    quotaBytes.value = response.quota_bytes
    usedBytes.value = response.used_bytes
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.unmatchedMails.settingsFailed')
  } finally {
    settingsBusy.value = false
  }
}

async function saveQuota() {
  const parsed = Number(quotaInput.value)
  if (!Number.isInteger(parsed) || parsed <= 0) {
    error.value = t('admin.unmatchedMails.quotaInvalid')
    return
  }
  quotaBusy.value = true
  error.value = ''
  notice.value = ''
  try {
    const response = await updateUnmatchedSettings({ quota_gb: parsed })
    enabled.value = response.enabled
    quotaBytes.value = response.quota_bytes
    usedBytes.value = response.used_bytes
    quotaInput.value = String(Math.max(1, Math.round(response.quota_bytes / GB)))
    notice.value = t('admin.unmatchedMails.quotaSaved')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.unmatchedMails.settingsFailed')
  } finally {
    quotaBusy.value = false
  }
}

function isSelected(id: number): boolean {
  return selectedIds.value.includes(id)
}

function toggleRow(id: number) {
  const index = selectedIds.value.indexOf(id)
  if (index >= 0) {
    selectedIds.value.splice(index, 1)
  } else {
    selectedIds.value.push(id)
  }
}

function toggleSelectAll() {
  if (allSelected.value) {
    const pageIds = new Set(items.value.map((item) => item.id))
    selectedIds.value = selectedIds.value.filter((id) => !pageIds.has(id))
    return
  }
  for (const item of items.value) {
    if (!selectedIds.value.includes(item.id)) {
      selectedIds.value.push(item.id)
    }
  }
}

function clearSelection() {
  selectedIds.value = []
}

function openSingle(item: UnmatchedMail) {
  confirmMode.value = 'single'
  confirmIds.value = [item.id]
  confirmError.value = ''
}

function openBatch() {
  if (!selectedIds.value.length) {
    return
  }
  confirmMode.value = 'batch'
  confirmIds.value = [...selectedIds.value]
  confirmError.value = ''
}

function openClear() {
  confirmMode.value = 'clear'
  confirmIds.value = []
  confirmError.value = ''
}

async function confirmAction() {
  const mode = confirmMode.value
  if (!mode) {
    return
  }
  busy.value = true
  confirmError.value = ''
  error.value = ''
  notice.value = ''
  try {
    if (mode === 'single') {
      const id = confirmIds.value[0]
      if (id === undefined) {
        throw new Error(t('admin.unmatchedMails.deleteFailed'))
      }
      await deleteUnmatchedMail(id)
      selectedIds.value = selectedIds.value.filter((item) => item !== id)
      if (items.value.length === 1 && page.value > 1) {
        page.value -= 1
      }
    } else if (mode === 'batch') {
      const ids = [...confirmIds.value]
      await batchDeleteUnmatchedMails(ids)
      if (items.value.every((item) => ids.includes(item.id)) && page.value > 1) {
        page.value -= 1
      }
      selectedIds.value = []
    } else {
      await clearUnmatchedMails()
      page.value = 1
      selectedIds.value = []
    }
    confirmMode.value = null
    await load()
  } catch (err) {
    const message = err instanceof Error ? err.message : t('admin.unmatchedMails.deleteFailed')
    confirmError.value = message
    error.value = message
  } finally {
    busy.value = false
  }
}

function openMail(item: UnmatchedMail) {
  void router.push({ name: 'admin-unmatched-mail', params: { id: item.id } })
}

function kindLabel(kind: string): string {
  if (kind === 'unknown_domain') return t('admin.unmatchedMails.kindUnknownDomain')
  if (kind === 'sender_auth_failed') return t('admin.unmatchedMails.kindSenderAuthFailed')
  return t('admin.unmatchedMails.kindUnknownUser')
}

function kindTone(kind: string): string {
  if (kind === 'unknown_domain') return 'bg-amber-500/10 text-amber-600 dark:text-amber-400'
  if (kind === 'sender_auth_failed') return 'bg-rose-500/10 text-rose-600 dark:text-rose-400'
  return 'bg-sky-500/10 text-sky-600 dark:text-sky-400'
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.unmatchedMails.title')" :subtitle="t('admin.unmatchedMails.subtitle')">
      <template #actions>
        <button
          type="button"
          class="flex h-9 items-center rounded-full border border-red-300 px-4 text-sm font-medium text-red-500 transition-colors hover:bg-red-500 hover:text-white disabled:cursor-not-allowed disabled:opacity-50 dark:border-red-800"
          :disabled="!total || loading || busy"
          @click="openClear"
        >
          {{ t('admin.unmatchedMails.clearAll') }}
        </button>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>
    <p v-if="notice" class="mt-4 rounded-lg bg-primary/10 px-3 py-2 text-xs text-primary">
      {{ notice }}
    </p>

    <div class="mt-5 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <StatCard :label="t('admin.unmatchedMails.statsCount')" :value="total" />
      <StatCard :label="t('admin.unmatchedMails.statsUsed')" :value="formatBytes(usedBytes)" />
      <StatCard :label="t('admin.unmatchedMails.statsQuota')" :value="formatBytes(quotaBytes)" />
      <StatCard :label="t('admin.unmatchedMails.statsPercent')" :value="`${usagePercent}%`" />
    </div>

    <div class="mt-4 grid gap-4 rounded-xl border border-line bg-page/40 p-4 lg:grid-cols-2">
      <div class="flex items-start justify-between gap-4">
        <div>
          <p class="text-sm font-medium">{{ t('admin.unmatchedMails.switchLabel') }}</p>
          <p class="mt-1 text-xs text-content-3">{{ t('admin.unmatchedMails.switchHint') }}</p>
          <p class="mt-2 text-xs" :class="enabled ? 'text-primary' : 'text-content-3'">
            {{ enabled ? t('admin.unmatchedMails.switchOn') : t('admin.unmatchedMails.switchOff') }}
          </p>
        </div>
        <button
          type="button"
          role="switch"
          :aria-checked="enabled"
          :aria-label="t('admin.unmatchedMails.switchLabel')"
          :disabled="settingsBusy"
          class="relative mt-1 inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-60"
          :class="enabled ? 'bg-primary' : 'bg-line'"
          @click="toggleEnabled"
        >
          <span
            class="inline-block h-5 w-5 rounded-full bg-white shadow transition-transform"
            :class="enabled ? 'translate-x-5' : 'translate-x-0.5'"
          />
        </button>
      </div>

      <div class="flex flex-wrap items-end gap-2">
        <label class="flex min-w-44 flex-1 flex-col gap-1 text-xs text-content-3">
          {{ t('admin.unmatchedMails.quotaLabel') }}
          <input
            v-model="quotaInput"
            type="number"
            min="1"
            step="1"
            :placeholder="t('admin.unmatchedMails.quotaPlaceholder')"
            class="h-9 w-full rounded-lg border border-line bg-surface px-3 text-sm text-content-1 outline-none focus:border-primary"
          />
        </label>
        <button
          type="button"
          class="h-9 rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="quotaBusy"
          @click="saveQuota"
        >
          {{ t('admin.unmatchedMails.saveQuota') }}
        </button>
      </div>
    </div>

    <form
      class="mt-4 grid gap-2 rounded-xl border border-line bg-page/40 p-3 sm:grid-cols-2 xl:grid-cols-6"
      @submit.prevent="applyFilters"
    >
      <input
        v-model="form.q"
        type="text"
        :placeholder="t('admin.unmatchedMails.qPlaceholder')"
        class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary xl:col-span-2"
      />
      <select
        v-model="form.kind"
        class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary"
      >
        <option value="">{{ t('admin.unmatchedMails.allKinds') }}</option>
        <option value="unknown_user">{{ t('admin.unmatchedMails.kindUnknownUser') }}</option>
        <option value="unknown_domain">{{ t('admin.unmatchedMails.kindUnknownDomain') }}</option>
        <option value="sender_auth_failed">{{ t('admin.unmatchedMails.kindSenderAuthFailed') }}</option>
      </select>
      <input
        v-model="form.from"
        type="date"
        :aria-label="t('admin.unmatchedMails.from')"
        class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary"
      />
      <input
        v-model="form.to"
        type="date"
        :aria-label="t('admin.unmatchedMails.to')"
        class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary"
      />
      <div class="flex gap-2">
        <button
          type="submit"
          class="h-9 rounded-full bg-primary px-4 text-xs font-medium text-on-primary hover:bg-primary-hover"
        >
          {{ t('admin.unmatchedMails.filter') }}
        </button>
        <button
          type="button"
          class="h-9 rounded-full border border-line px-3 text-xs text-content-2 hover:border-primary hover:text-primary"
          @click="resetFilters"
        >
          {{ t('admin.unmatchedMails.reset') }}
        </button>
      </div>
    </form>

    <div class="mt-4 flex flex-wrap items-center gap-2">
      <label class="-mx-2 flex h-9 cursor-pointer select-none items-center gap-2 rounded-lg px-2 text-xs text-content-2 transition-colors hover:bg-page">
        <input
          ref="selectAllInput"
          type="checkbox"
          :checked="allSelected"
          :disabled="!items.length"
          class="h-4 w-4 cursor-pointer accent-[var(--app-primary)]"
          @change="toggleSelectAll"
        />
        {{ t('admin.unmatchedMails.selectAll') }}
      </label>
      <button
        type="button"
        class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500 disabled:cursor-not-allowed disabled:opacity-50"
        :disabled="!selectedIds.length || loading || busy"
        @click="openBatch"
      >
        {{ t('admin.unmatchedMails.batchDelete') }}
      </button>
      <span v-if="selectedIds.length" class="rounded-full bg-primary/10 px-2.5 py-1 text-xs font-medium text-primary">
        {{ t('admin.unmatchedMails.selectedCount', { count: selectedIds.length }) }}
      </span>
      <button
        v-if="selectedIds.length"
        type="button"
        class="h-8 rounded-full px-2 text-xs text-content-3 transition-colors hover:bg-page hover:text-primary"
        @click="clearSelection"
      >
        {{ t('common.cancel') }}
      </button>
      <span class="ml-auto text-xs text-content-3">{{ total }}</span>
    </div>

    <div class="mt-2 overflow-x-auto">
      <table class="w-full min-w-[1050px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="w-8 py-2 pr-2 font-medium"></th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.unmatchedMails.time') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.unmatchedMails.envelopeFrom') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.unmatchedMails.envelopeTo') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.unmatchedMails.kind') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.unmatchedMails.subject') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.unmatchedMails.size') }}</th>
            <th class="py-2 font-medium">{{ t('admin.unmatchedMails.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="8" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="8" class="py-8 text-center text-content-3">{{ t('admin.unmatchedMails.empty') }}</td>
          </tr>
          <template v-else>
            <tr
              v-for="item in items"
              :key="item.id"
              class="cursor-pointer transition-colors hover:bg-page"
              :class="isSelected(item.id) ? 'bg-primary/5' : ''"
              @click="openMail(item)"
            >
              <td class="py-3 pr-2" @click.stop>
                <input
                  type="checkbox"
                  :checked="isSelected(item.id)"
                  class="h-4 w-4 cursor-pointer accent-[var(--app-primary)]"
                  :aria-label="item.subject || t('admin.unmatchedMails.noSubject')"
                  @change="toggleRow(item.id)"
                />
              </td>
              <td class="whitespace-nowrap py-3 pr-4 text-xs">
                {{ formatDateTime(item.created_at, locale, site.site.timezone) }}
              </td>
              <td class="max-w-56 truncate py-3 pr-4 font-mono text-xs">{{ item.envelope_from || '—' }}</td>
              <td class="max-w-56 truncate py-3 pr-4 font-mono text-xs">{{ item.envelope_to || '—' }}</td>
              <td class="py-3 pr-4">
                <span class="whitespace-nowrap rounded-full px-2 py-0.5 text-[11px]" :class="kindTone(item.kind)">
                  {{ kindLabel(item.kind) }}
                </span>
              </td>
              <td class="max-w-72 truncate py-3 pr-4">
                {{ item.subject || t('admin.unmatchedMails.noSubject') }}
              </td>
              <td class="whitespace-nowrap py-3 pr-4 text-xs">{{ formatBytes(item.size_bytes) }}</td>
              <td class="whitespace-nowrap py-3" @click.stop>
                <div class="flex gap-2">
                  <button
                    type="button"
                    class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                    @click="openMail(item)"
                  >
                    {{ t('admin.unmatchedMails.view') }}
                  </button>
                  <button
                    type="button"
                    class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500"
                    @click="openSingle(item)"
                  >
                    {{ t('admin.unmatchedMails.delete') }}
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
      :open="confirmOpen"
      :title="confirmTitle"
      :message="confirmMessage"
      :busy="busy"
      :error="confirmError"
      @confirm="confirmAction"
      @cancel="confirmMode = null"
    />
  </section>
</template>

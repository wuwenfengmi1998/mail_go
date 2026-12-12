<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cancelOutbound, getOutbound, retryOutbound } from '@/api/admin'
import type { OutboundItem } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import StatCard from '@/components/common/StatCard.vue'
import { useSiteStore } from '@/stores/site'
import { formatDateTime } from '@/utils/format'

const PAGE_SIZE = 20
const statusOptions = ['', 'pending', 'deferred', 'sent', 'failed', 'canceled']

const { t, locale } = useI18n()
const site = useSiteStore()

const items = ref<OutboundItem[]>([])
const total = ref(0)
const page = ref(1)
const status = ref('')
const counts = ref<Record<string, number>>({})
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const cancelTarget = ref<OutboundItem | null>(null)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getOutbound(page.value, PAGE_SIZE, status.value)
    items.value = response.items
    total.value = response.total
    counts.value = response.status_counts
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.outbound.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function selectStatus(value: string) {
  status.value = value
  page.value = 1
  void load()
}

function goPage(value: number) {
  page.value = value
  void load()
}

function statusLabel(value: string): string {
  const key = `admin.outbound.${value}`
  const text = t(key)
  return text === key ? value : text
}

function statusTone(value: string): string {
  switch (value) {
    case 'sent':
      return 'bg-primary/10 text-primary'
    case 'failed':
      return 'bg-red-500/10 text-red-500'
    case 'deferred':
      return 'bg-amber-500/10 text-amber-600'
    case 'pending':
      return 'bg-sky-500/10 text-sky-600'
    default:
      return 'bg-page text-content-3'
  }
}

async function retry(item: OutboundItem) {
  busy.value = true
  try {
    await retryOutbound(item.id)
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

async function confirmCancel() {
  if (!cancelTarget.value) return
  busy.value = true
  try {
    await cancelOutbound(cancelTarget.value.id)
    cancelTarget.value = null
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

function canRetry(item: OutboundItem): boolean {
  return ['failed', 'deferred', 'canceled', 'pending'].includes(item.status)
}

function canCancel(item: OutboundItem): boolean {
  return ['pending', 'deferred'].includes(item.status)
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.outbound.title')" :subtitle="t('admin.outbound.subtitle')" />

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div class="mt-5 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <StatCard :label="t('admin.outbound.pending')" :value="counts.pending ?? 0" />
      <StatCard :label="t('admin.outbound.deferred')" :value="counts.deferred ?? 0" />
      <StatCard :label="t('admin.outbound.sent')" :value="counts.sent ?? 0" />
      <StatCard :label="t('admin.outbound.failed')" :value="counts.failed ?? 0" />
    </div>

    <div class="mt-5 flex flex-wrap gap-1.5">
      <button
        v-for="option in statusOptions"
        :key="option || 'all'"
        type="button"
        class="h-8 rounded-full px-3 text-xs transition-colors"
        :class="
          status === option
            ? 'bg-primary font-medium text-on-primary'
            : 'border border-line text-content-2 hover:border-primary hover:text-primary'
        "
        @click="selectStatus(option)"
      >
        {{ option ? statusLabel(option) : t('admin.outbound.all') }}
      </button>
    </div>

    <div class="mt-4 overflow-x-auto">
      <table class="w-full min-w-[1000px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">ID</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.outbound.from') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.outbound.to') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.outbound.status') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.outbound.attempts') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.outbound.nextRetry') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.outbound.lastResponse') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.outbound.createdAt') }}</th>
            <th class="py-2 font-medium">{{ t('common.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="9" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="9" class="py-8 text-center text-content-3">{{ t('admin.outbound.empty') }}</td>
          </tr>
          <template v-else>
            <tr v-for="item in items" :key="item.id">
              <td class="py-3 pr-4 text-content-3">{{ item.id }}</td>
              <td class="max-w-52 truncate py-3 pr-4">{{ item.from_addr }}</td>
              <td class="max-w-52 truncate py-3 pr-4">{{ item.to_addr }}</td>
              <td class="py-3 pr-4">
                <span class="rounded-full px-2 py-0.5 text-[11px]" :class="statusTone(item.status)">
                  {{ statusLabel(item.status) }}
                </span>
              </td>
              <td class="py-3 pr-4">{{ item.attempts }}</td>
              <td class="whitespace-nowrap py-3 pr-4">
                {{ ['pending', 'deferred'].includes(item.status) ? formatDateTime(item.next_attempt_at, locale, site.site.timezone, false) : '—' }}
              </td>
              <td class="max-w-64 break-all py-3 pr-4 text-xs text-content-3">
                {{ item.last_response || item.last_error || '—' }}
              </td>
              <td class="whitespace-nowrap py-3 pr-4">{{ formatDateTime(item.created_at, locale, site.site.timezone, false) }}</td>
              <td class="py-3">
                <div class="flex flex-wrap gap-1.5">
                  <button
                    v-if="canRetry(item)"
                    type="button"
                    :disabled="busy"
                    class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:opacity-50"
                    @click="retry(item)"
                  >
                    {{ t('admin.outbound.retry') }}
                  </button>
                  <button
                    v-if="canCancel(item)"
                    type="button"
                    :disabled="busy"
                    class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500 disabled:opacity-50"
                    @click="cancelTarget = item"
                  >
                    {{ t('admin.outbound.cancel') }}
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
      :open="Boolean(cancelTarget)"
      :title="t('admin.outbound.cancel')"
      :message="t('admin.outbound.cancelConfirm')"
      :busy="busy"
      @confirm="confirmCancel"
      @cancel="cancelTarget = null"
    />
  </section>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cleanupProtocolLogs, getProtocolLogs } from '@/api/admin'
import type { ProtocolLog, ProtocolLogPage } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import StatCard from '@/components/common/StatCard.vue'
import { useSiteStore } from '@/stores/site'
import { formatDateTime } from '@/utils/format'

const PAGE_SIZE = 50

const { t, locale } = useI18n()
const site = useSiteStore()

const form = reactive({
  protocol: '',
  success: '',
  ip: '',
  username: '',
  from: '',
  to: '',
})
const applied = reactive({ ...form })
const page = ref(1)
const total = ref(0)
const items = ref<ProtocolLog[]>([])
const data = ref<ProtocolLogPage | null>(null)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const cleanupOpen = ref(false)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getProtocolLogs({
      page: page.value,
      pageSize: PAGE_SIZE,
      ...applied,
    })
    items.value = response.items
    total.value = response.total
    data.value = response
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.protocolLogs.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function applyFilters() {
  Object.assign(applied, form)
  page.value = 1
  void load()
}

function resetFilters() {
  form.protocol = ''
  form.success = ''
  form.ip = ''
  form.username = ''
  form.from = ''
  form.to = ''
  applyFilters()
}

function goPage(value: number) {
  page.value = value
  void load()
}

async function confirmCleanup() {
  busy.value = true
  try {
    await cleanupProtocolLogs()
    cleanupOpen.value = false
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

function failures(protocol: string, scope: 'today' | 'all'): number {
  const source = scope === 'today' ? data.value?.today_stats : data.value?.all_stats
  return source?.[protocol]?.fail ?? 0
}

function protocolTone(protocol: string): string {
  switch (protocol) {
    case 'smtp':
      return 'bg-sky-500/10 text-sky-600'
    case 'imap':
      return 'bg-violet-500/10 text-violet-600'
    default:
      return 'bg-teal-500/10 text-teal-600'
  }
}

function logDuration(log: ProtocolLog): string {
  if (!log.duration_ms) return '—'
  return `${Math.round(log.duration_ms / 1000)}s`
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.protocolLogs.title')" :subtitle="t('admin.protocolLogs.subtitle')">
      <template #actions>
        <button
          type="button"
          class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
          @click="cleanupOpen = true"
        >
          {{ t('admin.protocolLogs.cleanup') }}
        </button>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div class="mt-5 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <StatCard :label="t('admin.protocolLogs.todaySmtpFail')" :value="failures('smtp', 'today')" />
      <StatCard :label="t('admin.protocolLogs.todayImapFail')" :value="failures('imap', 'today')" />
      <StatCard :label="t('admin.protocolLogs.todayPop3Fail')" :value="failures('pop3', 'today')" />
      <StatCard
        :label="t('admin.protocolLogs.allFail')"
        :value="failures('smtp', 'all') + failures('imap', 'all') + failures('pop3', 'all')"
      />
    </div>

    <form class="mt-5 grid gap-2 rounded-xl border border-line bg-page/40 p-3 sm:grid-cols-2 xl:grid-cols-7" @submit.prevent="applyFilters">
      <select v-model="form.protocol" class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary">
        <option value="">{{ t('admin.protocolLogs.allProtocols') }}</option>
        <option value="smtp">SMTP</option>
        <option value="imap">IMAP</option>
        <option value="pop3">POP3</option>
      </select>
      <select v-model="form.success" class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary">
        <option value="">{{ t('admin.protocolLogs.allStatuses') }}</option>
        <option value="success">{{ t('admin.protocolLogs.success') }}</option>
        <option value="fail">{{ t('admin.protocolLogs.fail') }}</option>
      </select>
      <input v-model="form.ip" type="text" :placeholder="t('admin.protocolLogs.ipPlaceholder')" class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary" />
      <input v-model="form.username" type="text" :placeholder="t('admin.protocolLogs.usernamePlaceholder')" class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary" />
      <input v-model="form.from" type="date" class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary" />
      <input v-model="form.to" type="date" class="h-9 rounded-lg border border-line bg-surface px-2 text-xs outline-none focus:border-primary" />
      <div class="flex gap-2">
        <button type="submit" class="h-9 rounded-full bg-primary px-4 text-xs font-medium text-on-primary hover:bg-primary-hover">
          {{ t('admin.protocolLogs.filter') }}
        </button>
        <button type="button" class="h-9 rounded-full border border-line px-3 text-xs text-content-2 hover:border-primary hover:text-primary" @click="resetFilters">
          {{ t('admin.protocolLogs.reset') }}
        </button>
      </div>
    </form>

    <div class="mt-4 overflow-x-auto">
      <table class="w-full min-w-[1100px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.time') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.protocol') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.port') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.clientIp') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.username') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('common.status') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.failReason') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.detail') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.protocolLogs.msgCount') }}</th>
            <th class="py-2 font-medium">{{ t('admin.protocolLogs.duration') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="10" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="10" class="py-8 text-center text-content-3">{{ t('admin.protocolLogs.empty') }}</td>
          </tr>
          <template v-else>
          <tr v-for="log in items" :key="log.id">
            <td class="whitespace-nowrap py-2 pr-4">{{ formatDateTime(log.created_at, locale, site.site.timezone) }}</td>
            <td class="py-2 pr-4">
              <span class="rounded-full px-2 py-0.5 text-[11px] uppercase" :class="protocolTone(log.protocol)">
                {{ log.protocol }}
              </span>
            </td>
            <td class="py-2 pr-4">{{ log.port }}</td>
            <td class="py-2 pr-4 font-mono text-xs">{{ log.client_ip }}</td>
            <td class="py-2 pr-4">{{ log.username || '—' }}</td>
            <td class="py-2 pr-4">
              <span
                class="rounded-full px-2 py-0.5 text-[11px]"
                :class="log.success ? 'bg-primary/10 text-primary' : 'bg-red-500/10 text-red-500'"
              >
                {{ log.success ? t('admin.protocolLogs.success') : t('admin.protocolLogs.fail') }}
              </span>
            </td>
            <td class="max-w-48 break-words py-2 pr-4 text-xs">{{ log.fail_reason || '—' }}</td>
            <td class="max-w-72 break-words py-2 pr-4 text-xs text-content-3">{{ log.detail || '—' }}</td>
            <td class="py-2 pr-4">{{ log.msg_count || '—' }}</td>
            <td class="py-2">{{ logDuration(log) }}</td>
          </tr>
          </template>
        </tbody>
      </table>
    </div>

    <PaginationBar :page="page" :page-size="PAGE_SIZE" :total="total" @update:page="goPage" />

    <ConfirmDialog
      :open="cleanupOpen"
      :title="t('admin.protocolLogs.cleanup')"
      :message="t('admin.protocolLogs.cleanupConfirm', { days: data?.keep_days ?? 30 })"
      :busy="busy"
      @confirm="confirmCleanup"
      @cancel="cleanupOpen = false"
    />
  </section>
</template>

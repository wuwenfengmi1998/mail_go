<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { disconnectConnection, getConnections } from '@/api/admin'
import type { ConnectionInfo } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import StatCard from '@/components/common/StatCard.vue'
import { useSiteStore } from '@/stores/site'
import { formatDateTime, formatDuration } from '@/utils/format'

const { t, locale } = useI18n()
const site = useSiteStore()

const items = ref<ConnectionInfo[]>([])
const counts = ref({ total: 0, smtp: 0, imap: 0, pop3: 0 })
const error = ref('')
const busy = ref(false)
const now = ref(Date.now())
const target = ref<ConnectionInfo | null>(null)
let timer: number | undefined

async function load() {
  try {
    const response = await getConnections()
    items.value = response.items
    counts.value = response.counts
    now.value = Date.now()
    error.value = ''
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.connections.loadFailed')
  }
}

onMounted(() => {
  void load()
  timer = window.setInterval(load, 5000)
})

onUnmounted(() => {
  if (timer) window.clearInterval(timer)
})

async function confirmDisconnect() {
  if (!target.value) return
  busy.value = true
  try {
    await disconnectConnection(target.value.id)
    target.value = null
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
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

function duration(item: ConnectionInfo): string {
  return formatDuration(now.value - new Date(item.connected).getTime())
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.connections.title')" :subtitle="t('admin.connections.subtitle')">
      <template #actions>
        <span class="text-xs text-content-3">{{ t('admin.connections.autoRefresh') }}</span>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div class="mt-5 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <StatCard :label="t('admin.connections.total')" :value="counts.total" />
      <StatCard label="SMTP" :value="counts.smtp" />
      <StatCard label="IMAP" :value="counts.imap" />
      <StatCard label="POP3" :value="counts.pop3" />
    </div>

    <div class="mt-5 overflow-x-auto">
      <table class="w-full min-w-[1000px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.id') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.protocol') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.ip') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.port') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.username') }}</th>
            <th class="py-2 pr-4 font-medium">TLS</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.connected') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.duration') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.connections.lastActive') }}</th>
            <th class="py-2 font-medium">{{ t('common.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="!items.length">
            <td colspan="10" class="py-8 text-center text-content-3">{{ t('admin.connections.empty') }}</td>
          </tr>
          <template v-else>
          <tr v-for="item in items" :key="item.id">
            <td class="py-3 pr-4 text-content-3">{{ item.id }}</td>
            <td class="py-3 pr-4">
              <span class="rounded-full px-2 py-0.5 text-[11px] uppercase" :class="protocolTone(item.protocol)">
                {{ item.protocol }}
              </span>
            </td>
            <td class="py-3 pr-4 font-mono text-xs">{{ item.ip }}</td>
            <td class="py-3 pr-4">{{ item.port }}</td>
            <td class="py-3 pr-4">{{ item.user || '—' }}</td>
            <td class="py-3 pr-4">
              <span
                class="rounded-full px-2 py-0.5 text-[11px]"
                :class="item.tls ? 'bg-primary/10 text-primary' : 'bg-page text-content-3'"
              >
                {{ item.tls ? 'TLS' : t('admin.connections.plaintext') }}
              </span>
            </td>
            <td class="whitespace-nowrap py-3 pr-4">{{ formatDateTime(item.connected, locale, site.site.timezone) }}</td>
            <td class="py-3 pr-4">{{ duration(item) }}</td>
            <td class="whitespace-nowrap py-3 pr-4">{{ formatDateTime(item.last_active, locale, site.site.timezone) }}</td>
            <td class="py-3">
              <button
                type="button"
                class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500"
                @click="target = item"
              >
                {{ t('admin.connections.disconnect') }}
              </button>
            </td>
          </tr>
          </template>
        </tbody>
      </table>
    </div>

    <ConfirmDialog
      :open="Boolean(target)"
      :title="t('admin.connections.disconnect')"
      :message="t('admin.connections.disconnectConfirm', { ip: target?.ip ?? '' })"
      :busy="busy"
      @confirm="confirmDisconnect"
      @cancel="target = null"
    />
  </section>
</template>

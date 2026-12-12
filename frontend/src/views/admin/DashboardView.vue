<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { getDashboard } from '@/api/admin'
import type { AdminDashboard } from '@/api/types'
import PageHeader from '@/components/common/PageHeader.vue'
import StatCard from '@/components/common/StatCard.vue'
import { folderLabel, formatBytes } from '@/utils/format'

const { t } = useI18n()
const data = ref<AdminDashboard | null>(null)
const error = ref('')

onMounted(async () => {
  try {
    data.value = await getDashboard()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.dashboard.loadFailed')
  }
})

function label(name: string): string {
  return folderLabel(t, name)
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.dashboard.title')" :subtitle="t('admin.dashboard.subtitle')" />

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <template v-if="data">
      <div class="mt-6 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard :label="t('admin.dashboard.domains')" :value="data.domain_count" />
        <StatCard :label="t('admin.dashboard.users')" :value="data.user_count" />
        <StatCard :label="t('admin.dashboard.totalMails')" :value="data.total_mails" />
        <StatCard :label="t('admin.dashboard.bannedIps')" :value="data.ban_count" />
      </div>

      <div class="mt-6 grid gap-5 xl:grid-cols-2">
        <div class="rounded-xl border border-line p-4">
          <h3 class="mb-3 text-sm font-semibold">{{ t('admin.dashboard.mailDistribution') }}</h3>
          <div class="overflow-x-auto">
            <table class="w-full text-sm">
              <thead>
                <tr class="border-b border-line text-left text-xs text-content-3">
                  <th class="py-2 pr-4 font-medium">{{ t('admin.dashboard.folder') }}</th>
                  <th class="py-2 pr-4 font-medium">{{ t('admin.dashboard.count') }}</th>
                  <th class="py-2 font-medium">{{ t('admin.dashboard.size') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-line/70">
                <tr>
                  <td class="py-2 pr-4">{{ label('INBOX') }} (INBOX)</td>
                  <td class="py-2 pr-4">{{ data.inbox_count }}</td>
                  <td class="py-2">{{ formatBytes(data.inbox_size) }}</td>
                </tr>
                <tr>
                  <td class="py-2 pr-4">{{ label('Sent') }} (Sent)</td>
                  <td class="py-2 pr-4">{{ data.sent_count }}</td>
                  <td class="py-2">{{ formatBytes(data.sent_size) }}</td>
                </tr>
                <tr>
                  <td class="py-2 pr-4">{{ label('Drafts') }} (Drafts)</td>
                  <td class="py-2 pr-4">{{ data.drafts_count }}</td>
                  <td class="py-2">—</td>
                </tr>
                <tr>
                  <td class="py-2 pr-4">{{ label('Junk') }} (Junk)</td>
                  <td class="py-2 pr-4">{{ data.junk_count }}</td>
                  <td class="py-2">—</td>
                </tr>
                <tr>
                  <td class="py-2 pr-4">{{ label('Trash') }} (Trash)</td>
                  <td class="py-2 pr-4">{{ data.trash_count }}</td>
                  <td class="py-2">—</td>
                </tr>
                <tr class="font-medium">
                  <td class="py-2 pr-4">{{ t('admin.dashboard.totals') }}</td>
                  <td class="py-2 pr-4">{{ data.total_mails }}</td>
                  <td class="py-2">{{ formatBytes(data.total_size) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <div class="rounded-xl border border-line p-4">
          <h3 class="mb-3 text-sm font-semibold">{{ t('admin.dashboard.traffic') }}</h3>
          <div class="overflow-x-auto">
            <table class="w-full text-sm">
              <thead>
                <tr class="border-b border-line text-left text-xs text-content-3">
                  <th class="py-2 pr-4 font-medium">{{ t('admin.dashboard.period') }}</th>
                  <th class="py-2 pr-4 font-medium">{{ t('admin.dashboard.received') }}</th>
                  <th class="py-2 font-medium">{{ t('admin.dashboard.sent') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-line/70">
                <tr>
                  <td class="py-2 pr-4">{{ t('admin.dashboard.today') }}</td>
                  <td class="py-2 pr-4">{{ data.today_received }}</td>
                  <td class="py-2">{{ data.today_sent }}</td>
                </tr>
                <tr>
                  <td class="py-2 pr-4">{{ t('admin.dashboard.last7Days') }}</td>
                  <td class="py-2 pr-4">{{ data.week_received }}</td>
                  <td class="py-2">{{ data.week_sent }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <div class="mt-6 rounded-xl border border-line p-4">
        <h3 class="mb-3 text-sm font-semibold">{{ t('admin.dashboard.quickActions') }}</h3>
        <div class="flex flex-wrap gap-2">
          <RouterLink
            :to="{ name: 'admin-domain-new' }"
            class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
          >
            {{ t('admin.dashboard.newDomain') }}
          </RouterLink>
          <RouterLink
            :to="{ name: 'admin-user-new' }"
            class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
          >
            {{ t('admin.dashboard.newUser') }}
          </RouterLink>
          <RouterLink
            :to="{ name: 'admin-mails' }"
            class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
          >
            {{ t('admin.dashboard.viewAllMails') }}
          </RouterLink>
          <RouterLink
            :to="{ name: 'admin-bans' }"
            class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
          >
            {{ t('admin.dashboard.viewBans') }}
          </RouterLink>
        </div>
      </div>
    </template>
  </section>
</template>

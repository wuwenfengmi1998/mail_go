<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getBans, unban } from '@/api/admin'
import type { BanItem } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import { useSiteStore } from '@/stores/site'
import { formatDateTime } from '@/utils/format'

const PAGE_SIZE = 20

const { t, locale } = useI18n()
const site = useSiteStore()

const items = ref<BanItem[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const target = ref<BanItem | null>(null)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getBans(page.value, PAGE_SIZE)
    items.value = response.items
    total.value = response.total
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.bans.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function goPage(value: number) {
  page.value = value
  void load()
}

async function confirmUnban() {
  if (!target.value) return
  busy.value = true
  try {
    await unban(target.value.id)
    target.value = null
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.bans.title')" :subtitle="t('admin.bans.subtitle')" />

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div class="mt-5 overflow-x-auto">
      <table class="w-full min-w-[860px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">{{ t('admin.bans.ip') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.bans.reason') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.bans.failCount') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.bans.banCount') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.bans.expiresAt') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.bans.status') }}</th>
            <th class="py-2 font-medium">{{ t('common.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="7" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="7" class="py-8 text-center text-content-3">{{ t('admin.bans.empty') }}</td>
          </tr>
          <template v-else>
          <tr v-for="item in items" :key="item.id">
            <td class="py-3 pr-4 font-mono text-xs">{{ item.ip_address }}</td>
            <td class="max-w-72 truncate py-3 pr-4">{{ item.reason || '—' }}</td>
            <td class="py-3 pr-4">{{ item.fail_count }}</td>
            <td class="py-3 pr-4">{{ item.ban_count }}</td>
            <td class="whitespace-nowrap py-3 pr-4">{{ formatDateTime(item.expires_at, locale, site.site.timezone) }}</td>
            <td class="py-3 pr-4">
              <span
                class="rounded-full px-2 py-0.5 text-[11px]"
                :class="item.active ? 'bg-red-500/10 text-red-500' : 'bg-page text-content-3'"
              >
                {{ item.active ? t('admin.bans.active') : t('admin.bans.expired') }}
              </span>
            </td>
            <td class="py-3">
              <button
                type="button"
                class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                @click="target = item"
              >
                {{ t('admin.bans.unban') }}
              </button>
            </td>
          </tr>
          </template>
        </tbody>
      </table>
    </div>

    <PaginationBar :page="page" :page-size="PAGE_SIZE" :total="total" @update:page="goPage" />

    <ConfirmDialog
      :open="Boolean(target)"
      :title="t('admin.bans.unban')"
      :message="t('admin.bans.unbanConfirm', { ip: target?.ip_address ?? '' })"
      :busy="busy"
      :danger="false"
      @confirm="confirmUnban"
      @cancel="target = null"
    />
  </section>
</template>

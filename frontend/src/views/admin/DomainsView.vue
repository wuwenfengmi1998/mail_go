<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { deleteDomain, getDomains } from '@/api/admin'
import type { DomainInfo } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'

const PAGE_SIZE = 20

const { t } = useI18n()
const router = useRouter()

const items = ref<DomainInfo[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(false)
const error = ref('')
const busy = ref(false)
const target = ref<DomainInfo | null>(null)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getDomains(page.value, PAGE_SIZE)
    items.value = response.items
    total.value = response.total
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.domains.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function goPage(value: number) {
  page.value = value
  void load()
}

function openDelete(item: DomainInfo) {
  target.value = item
}

async function confirmDelete() {
  if (!target.value) return
  busy.value = true
  try {
    await deleteDomain(target.value.id)
    target.value = null
    await load()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

function edit(id: number) {
  void router.push({ name: 'admin-domain-edit', params: { id } })
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader :title="t('admin.domains.title')" :subtitle="t('admin.domains.subtitle')">
      <template #actions>
        <RouterLink
          :to="{ name: 'admin-domain-new' }"
          class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
        >
          {{ t('admin.domains.add') }}
        </RouterLink>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div class="mt-5 overflow-x-auto">
      <table class="w-full min-w-[720px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">ID</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.domains.name') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.domains.smtpPort') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.domains.imapPort') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.domains.pop3Port') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.domains.tls') }}</th>
            <th class="py-2 font-medium">{{ t('common.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="7" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="7" class="py-8 text-center text-content-3">{{ t('admin.domains.empty') }}</td>
          </tr>
          <template v-else>
          <tr v-for="item in items" :key="item.id">
            <td class="py-3 pr-4 text-content-3">{{ item.id }}</td>
            <td class="py-3 pr-4 font-medium">{{ item.name }}</td>
            <td class="py-3 pr-4">{{ item.smtp_port }}</td>
            <td class="py-3 pr-4">{{ item.imap_port }}</td>
            <td class="py-3 pr-4">{{ item.pop3_port }}</td>
            <td class="py-3 pr-4">
              <span
                class="rounded-full px-2 py-0.5 text-[11px]"
                :class="item.tls_enabled ? 'bg-primary/10 text-primary' : 'bg-page text-content-3'"
              >
                {{ item.tls_enabled ? 'TLS' : '—' }}
              </span>
            </td>
            <td class="py-3">
              <div class="flex flex-wrap gap-1.5">
                <RouterLink
                  :to="{ name: 'admin-domain-dns', params: { id: item.id } }"
                  class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                >
                  {{ t('admin.domains.dns') }}
                </RouterLink>
                <button
                  type="button"
                  class="rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                  @click="edit(item.id)"
                >
                  {{ t('common.edit') }}
                </button>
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
      :message="t('admin.domains.deleteConfirm', { name: target?.name ?? '' })"
      :busy="busy"
      @confirm="confirmDelete"
      @cancel="target = null"
    />
  </section>
</template>

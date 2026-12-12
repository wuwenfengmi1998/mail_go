<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRouter } from 'vue-router'
import { deleteUser, getUsers } from '@/api/admin'
import type { User } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import { formatBytes } from '@/utils/format'

const PAGE_SIZE = 20

const { t } = useI18n()
const router = useRouter()

const items = ref<User[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(false)
const error = ref('')
const busy = ref(false)
const target = ref<User | null>(null)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await getUsers(page.value, PAGE_SIZE)
    items.value = response.items
    total.value = response.total
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.users.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function goPage(value: number) {
  page.value = value
  void load()
}

function edit(id: number) {
  void router.push({ name: 'admin-user-edit', params: { id } })
}

async function confirmDelete() {
  if (!target.value) return
  busy.value = true
  try {
    await deleteUser(target.value.id)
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
    <PageHeader :title="t('admin.users.title')" :subtitle="t('admin.users.subtitle')">
      <template #actions>
        <RouterLink
          :to="{ name: 'admin-user-new' }"
          class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
        >
          {{ t('admin.users.add') }}
        </RouterLink>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div class="mt-5 overflow-x-auto">
      <table class="w-full min-w-[860px] text-sm">
        <thead>
          <tr class="border-b border-line text-left text-xs text-content-3">
            <th class="py-2 pr-4 font-medium">ID</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.users.username') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.users.domain') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.users.quota') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.users.used') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.users.status') }}</th>
            <th class="py-2 pr-4 font-medium">{{ t('admin.users.role') }}</th>
            <th class="py-2 font-medium">{{ t('common.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-line/70">
          <tr v-if="loading">
            <td colspan="8" class="py-8 text-center text-content-3">{{ t('common.loading') }}</td>
          </tr>
          <tr v-else-if="!items.length">
            <td colspan="8" class="py-8 text-center text-content-3">{{ t('admin.users.empty') }}</td>
          </tr>
          <template v-else>
          <tr v-for="item in items" :key="item.id">
            <td class="py-3 pr-4 text-content-3">{{ item.id }}</td>
            <td class="py-3 pr-4 font-medium">{{ item.email }}</td>
            <td class="py-3 pr-4">{{ item.domain.name || '—' }}</td>
            <td class="py-3 pr-4">{{ formatBytes(item.quota_bytes) }}</td>
            <td class="py-3 pr-4">{{ formatBytes(item.used_bytes) }}</td>
            <td class="py-3 pr-4">
              <span
                class="rounded-full px-2 py-0.5 text-[11px]"
                :class="item.is_active ? 'bg-primary/10 text-primary' : 'bg-red-500/10 text-red-500'"
              >
                {{ item.is_active ? t('admin.users.active') : t('admin.users.disabled') }}
              </span>
            </td>
            <td class="py-3 pr-4">{{ item.is_admin ? t('admin.users.admin') : t('admin.users.operator') }}</td>
            <td class="py-3">
              <div class="flex flex-wrap gap-1.5">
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
                  @click="target = item"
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
      :message="t('admin.users.deleteConfirm', { name: target?.email ?? '' })"
      :busy="busy"
      @confirm="confirmDelete"
      @cancel="target = null"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { createUser, getDomainOptions, getUser, updateUser, type UserPayload } from '@/api/admin'
import type { DomainInfo } from '@/api/types'
import PageHeader from '@/components/common/PageHeader.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const isEdit = computed(() => route.name === 'admin-user-edit')
const userId = computed(() => Number(route.params.id))
const domains = ref<DomainInfo[]>([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')

const form = reactive({
  username: '',
  password: '',
  domainId: 0,
  quotaGb: 5,
  isAdmin: false,
  isActive: true,
  language: 'auto',
})

onMounted(async () => {
  loading.value = true
  try {
    const response = await getDomainOptions()
    domains.value = response.items
    if (!isEdit.value && domains.value.length) {
      form.domainId = domains.value[0]?.id ?? 0
    }
    if (isEdit.value) {
      const user = await getUser(userId.value)
      form.username = user.username
      form.domainId = user.domain.id
      form.quotaGb = Math.max(1, Math.round(user.quota_bytes / (1024 * 1024 * 1024)))
      form.isAdmin = user.is_admin
      form.isActive = user.is_active
      form.language = user.language || 'auto'
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.users.loadFailed')
  } finally {
    loading.value = false
  }
})

function payload(): UserPayload {
  return {
    username: form.username.trim(),
    password: form.password,
    domain_id: form.domainId,
    quota_gb: form.quotaGb,
    is_active: form.isActive,
    is_admin: form.isAdmin,
    language: form.language,
  }
}

async function submit() {
  error.value = ''
  if (!form.username.trim() || !form.domainId) {
    error.value = t('common.required')
    return
  }
  if (!isEdit.value && !form.password) {
    error.value = t('admin.users.passwordPlaceholder')
    return
  }
  if (!isEdit.value && form.password.length < 8) {
    error.value = t('mail.settings.passwordTooShort')
    return
  }
  saving.value = true
  try {
    if (isEdit.value) {
      await updateUser(userId.value, payload())
    } else {
      await createUser(payload())
    }
    await router.push({ name: 'admin-users' })
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.users.saveFailed')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader
      :title="isEdit ? t('admin.users.editTitle') : t('admin.users.newTitle')"
      :subtitle="t('admin.users.subtitle')"
    >
      <template #actions>
        <RouterLink
          :to="{ name: 'admin-users' }"
          class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
        >
          {{ t('common.back') }}
        </RouterLink>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>
    <p v-if="loading" class="mt-6 text-sm text-content-3">{{ t('common.loading') }}</p>

    <form v-else class="mt-6 max-w-xl space-y-4" @submit.prevent="submit">
      <div>
        <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.users.username') }}</label>
        <input
          v-model="form.username"
          type="text"
          placeholder="username"
          class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
        />
      </div>

      <div>
        <label class="mb-1.5 block text-sm text-content-2">
          {{ isEdit ? t('admin.users.passwordEditHint') : t('admin.users.password') }}
        </label>
        <input
          v-model="form.password"
          type="password"
          autocomplete="new-password"
          :placeholder="t('admin.users.passwordPlaceholder')"
          class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
        />
      </div>

      <div>
        <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.users.language') }}</label>
        <select
          v-model="form.language"
          class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
        >
          <option value="auto">{{ t('mail.settings.languageAuto') }}</option>
          <option value="zh">中文</option>
          <option value="ja">日本語</option>
          <option value="en">English</option>
        </select>
      </div>

      <div>
        <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.users.domain') }}</label>
        <select
          v-model.number="form.domainId"
          class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
        >
          <option :value="0" disabled>{{ t('admin.users.selectDomain') }}</option>
          <option v-for="domain in domains" :key="domain.id" :value="domain.id">{{ domain.name }}</option>
        </select>
      </div>

      <div>
        <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.users.quotaGb') }}</label>
        <input
          v-model.number="form.quotaGb"
          type="number"
          min="1"
          class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
        />
      </div>

      <div class="flex flex-wrap gap-5">
        <label class="flex items-center gap-2 text-sm text-content-2">
          <input v-model="form.isAdmin" type="checkbox" class="h-4 w-4 accent-[var(--app-primary)]" />
          {{ t('admin.users.isAdmin') }}
        </label>
        <label v-if="isEdit" class="flex items-center gap-2 text-sm text-content-2">
          <input v-model="form.isActive" type="checkbox" class="h-4 w-4 accent-[var(--app-primary)]" />
          {{ t('admin.users.isActive') }}
        </label>
      </div>

      <div class="flex flex-wrap gap-2 pt-2">
        <button
          type="submit"
          :disabled="saving"
          class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:opacity-60"
        >
          {{ saving ? t('common.saving') : isEdit ? t('admin.users.save') : t('admin.users.create') }}
        </button>
        <RouterLink
          :to="{ name: 'admin-users' }"
          class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
        >
          {{ t('admin.users.cancel') }}
        </RouterLink>
      </div>
    </form>
  </section>
</template>

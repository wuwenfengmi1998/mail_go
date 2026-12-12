<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, RouterLink } from 'vue-router'
import {
  createDomain,
  fetchCaddyCert,
  getDomain,
  updateDomain,
  type DomainPayload,
} from '@/api/admin'
import type { DomainInfo } from '@/api/types'
import PageHeader from '@/components/common/PageHeader.vue'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const isEdit = computed(() => route.name === 'admin-domain-edit')
const domainId = computed(() => Number(route.params.id))
const domain = ref<DomainInfo | null>(null)
const loading = ref(false)
const saving = ref(false)
const fetching = ref(false)
const error = ref('')
const notice = ref('')

const form = reactive({
  name: '',
  smtpPort: 25,
  imapPort: 143,
  pop3Port: 110,
  tlsEnabled: false,
  tlsPrivateKey: '',
  tlsPublicCert: '',
  regenerateDkim: false,
})

onMounted(async () => {
  if (!isEdit.value) return
  loading.value = true
  try {
    const data = await getDomain(domainId.value)
    domain.value = data
    form.name = data.name
    form.smtpPort = data.smtp_port
    form.imapPort = data.imap_port
    form.pop3Port = data.pop3_port
    form.tlsEnabled = data.tls_enabled
    form.tlsPublicCert = data.tls_public_cert ?? ''
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.domains.loadFailed')
  } finally {
    loading.value = false
  }
})

function toggleTls() {
  if (form.tlsEnabled) {
    form.smtpPort = 465
    form.imapPort = 993
    form.pop3Port = 995
  } else {
    form.smtpPort = 25
    form.imapPort = 143
    form.pop3Port = 110
  }
}

function payload(): DomainPayload {
  return {
    name: form.name.trim(),
    smtp_port: form.smtpPort,
    imap_port: form.imapPort,
    pop3_port: form.pop3Port,
    tls_enabled: form.tlsEnabled,
    tls_private_key: form.tlsPrivateKey,
    tls_public_cert: form.tlsPublicCert,
    regenerate_dkim: form.regenerateDkim,
  }
}

async function submit() {
  error.value = ''
  notice.value = ''
  if (!isEdit.value && !form.name.trim()) {
    error.value = t('admin.domains.namePlaceholder')
    return
  }
  saving.value = true
  try {
    if (isEdit.value) {
      const data = await updateDomain(domainId.value, payload())
      domain.value = data
      form.tlsPrivateKey = ''
      notice.value = t('admin.domains.saved')
    } else {
      await createDomain(payload())
      await router.push({ name: 'admin-domains' })
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.domains.saveFailed')
  } finally {
    saving.value = false
  }
}

async function fetchFromCaddy() {
  if (!isEdit.value) return
  fetching.value = true
  error.value = ''
  notice.value = ''
  try {
    const response = await fetchCaddyCert(domainId.value)
    notice.value = response.message
    const data = await getDomain(domainId.value)
    domain.value = data
    form.tlsEnabled = data.tls_enabled
    form.tlsPublicCert = data.tls_public_cert ?? ''
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.domains.caddyFetchFailed')
  } finally {
    fetching.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader
      :title="isEdit ? t('admin.domains.editTitle') : t('admin.domains.newTitle')"
      :subtitle="t('admin.domains.subtitle')"
    >
      <template #actions>
        <RouterLink
          :to="{ name: 'admin-domains' }"
          class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
        >
          {{ t('common.back') }}
        </RouterLink>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>
    <p v-if="notice" class="mt-4 rounded-lg bg-primary/10 px-3 py-2 text-xs text-primary">
      {{ notice }}
    </p>
    <p v-if="loading" class="mt-6 text-sm text-content-3">{{ t('common.loading') }}</p>

    <form v-else class="mt-6 max-w-2xl space-y-4" @submit.prevent="submit">
      <div>
        <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.domains.name') }}</label>
        <input
          v-model="form.name"
          type="text"
          :disabled="isEdit"
          :placeholder="t('admin.domains.namePlaceholder')"
          class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary disabled:opacity-70"
        />
      </div>

      <div class="grid gap-4 sm:grid-cols-3">
        <div>
          <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.domains.smtpPort') }}</label>
          <input v-model.number="form.smtpPort" type="number" class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary" />
        </div>
        <div>
          <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.domains.imapPort') }}</label>
          <input v-model.number="form.imapPort" type="number" class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary" />
        </div>
        <div>
          <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.domains.pop3Port') }}</label>
          <input v-model.number="form.pop3Port" type="number" class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary" />
        </div>
      </div>

      <label class="flex items-center gap-2 text-sm text-content-2">
        <input
          v-model="form.tlsEnabled"
          type="checkbox"
          class="h-4 w-4 accent-[var(--app-primary)]"
          @change="toggleTls"
        />
        {{ t('admin.domains.tlsEnabled') }}
      </label>
      <p class="-mt-2 text-xs text-content-3">{{ t('admin.domains.tlsHint') }}</p>

      <template v-if="isEdit && form.tlsEnabled">
        <div>
          <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.domains.tlsPrivateKey') }}</label>
          <textarea
            v-model="form.tlsPrivateKey"
            rows="6"
            :placeholder="t('admin.domains.tlsPrivateKeyPlaceholder')"
            class="w-full rounded-lg border border-line bg-page px-3 py-2 font-mono text-xs outline-none focus:border-primary"
          />
          <p class="mt-1 text-xs text-content-3">{{ t('admin.domains.tlsPrivateKeyHint') }}</p>
        </div>
        <div>
          <label class="mb-1.5 block text-sm text-content-2">{{ t('admin.domains.tlsPublicCert') }}</label>
          <textarea
            v-model="form.tlsPublicCert"
            rows="6"
            :placeholder="t('admin.domains.tlsPublicCertPlaceholder')"
            class="w-full rounded-lg border border-line bg-page px-3 py-2 font-mono text-xs outline-none focus:border-primary"
          />
          <p class="mt-1 text-xs" :class="domain?.tls_cert_configured ? 'text-primary' : 'text-amber-600'">
            {{ domain?.tls_cert_configured ? t('admin.domains.tlsConfigured') : t('admin.domains.tlsNotConfigured') }}
          </p>
        </div>

        <div class="rounded-xl border border-line bg-page/40 p-4">
          <p class="text-xs leading-relaxed text-content-3">{{ t('admin.domains.caddyHint') }}</p>
          <button
            type="button"
            :disabled="fetching"
            class="mt-3 h-9 rounded-full bg-content-1 px-4 text-sm text-surface transition-opacity hover:opacity-90 disabled:opacity-60"
            @click="fetchFromCaddy"
          >
            {{ fetching ? t('admin.domains.caddyFetching') : t('admin.domains.caddyFetch') }}
          </button>
        </div>

        <label class="flex items-center gap-2 text-sm text-content-2">
          <input v-model="form.regenerateDkim" type="checkbox" class="h-4 w-4 accent-[var(--app-primary)]" />
          {{ t('admin.domains.regenerateDkim') }}
        </label>
        <p class="text-xs" :class="domain?.dkim_configured ? 'text-primary' : 'text-amber-600'">
          {{ domain?.dkim_configured ? t('admin.domains.dkimConfigured') : t('admin.domains.dkimNotConfigured') }}
        </p>
      </template>

      <div class="flex flex-wrap gap-2 pt-2">
        <button
          type="submit"
          :disabled="saving"
          class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:opacity-60"
        >
          {{ saving ? t('common.saving') : isEdit ? t('admin.domains.save') : t('admin.domains.create') }}
        </button>
        <RouterLink
          :to="{ name: 'admin-domains' }"
          class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
        >
          {{ t('admin.domains.cancel') }}
        </RouterLink>
      </div>
    </form>
  </section>
</template>

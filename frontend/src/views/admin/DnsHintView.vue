<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import { getDnsHints } from '@/api/admin'
import type { DnsHints } from '@/api/types'
import PageHeader from '@/components/common/PageHeader.vue'

const { t } = useI18n()
const route = useRoute()

const hints = ref<DnsHints | null>(null)
const error = ref('')
const copied = ref('')

onMounted(async () => {
  try {
    hints.value = await getDnsHints(Number(route.params.id))
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  }
})

async function copy(label: string, value: string) {
  try {
    await navigator.clipboard.writeText(value)
    copied.value = label
    window.setTimeout(() => {
      copied.value = ''
    }, 1500)
  } catch {
    // 剪贴板不可用时静默忽略
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader
      :title="t('admin.domains.dnsTitle', { name: hints?.domain.name ?? '' })"
      :subtitle="t('admin.domains.dnsSubtitle')"
    >
      <template #actions>
        <RouterLink
          :to="{ name: 'admin-domains' }"
          class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
        >
          {{ t('admin.domains.backToDomains') }}
        </RouterLink>
      </template>
    </PageHeader>

    <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
      {{ error }}
    </p>

    <div v-if="hints" class="mt-6 space-y-5">
      <div>
        <div class="mb-1.5 flex items-center justify-between">
          <h3 class="text-sm font-medium">{{ t('admin.domains.mxRecord') }}</h3>
          <button type="button" class="text-xs text-accent hover:underline" @click="copy('mx', hints.mx)">
            {{ copied === 'mx' ? t('common.copied') : t('common.copy') }}
          </button>
        </div>
        <pre class="overflow-x-auto rounded-lg bg-page px-4 py-3 font-mono text-xs text-content-2">{{ hints.mx }}</pre>
      </div>

      <div>
        <div class="mb-1.5 flex items-center justify-between">
          <h3 class="text-sm font-medium">{{ t('admin.domains.spfRecord') }}</h3>
          <button type="button" class="text-xs text-accent hover:underline" @click="copy('spf', hints.spf)">
            {{ copied === 'spf' ? t('common.copied') : t('common.copy') }}
          </button>
        </div>
        <pre class="overflow-x-auto rounded-lg bg-page px-4 py-3 font-mono text-xs text-content-2">{{ hints.spf }}</pre>
      </div>

      <div>
        <div class="mb-1.5 flex items-center justify-between">
          <h3 class="text-sm font-medium">{{ t('admin.domains.dkimRecord') }}</h3>
          <button
            v-if="hints.dkim"
            type="button"
            class="text-xs text-accent hover:underline"
            @click="copy('dkim', hints.dkim)"
          >
            {{ copied === 'dkim' ? t('common.copied') : t('common.copy') }}
          </button>
        </div>
        <pre
          v-if="hints.dkim"
          class="overflow-x-auto rounded-lg bg-page px-4 py-3 font-mono text-xs break-all whitespace-pre-wrap text-content-2"
        >{{ hints.dkim }}</pre>
        <p v-else class="rounded-lg bg-amber-50 px-4 py-3 text-xs text-amber-700 dark:bg-amber-950/40 dark:text-amber-300">
          {{ t('admin.domains.dkimMissing') }}
        </p>
      </div>

      <div>
        <div class="mb-1.5 flex items-center justify-between">
          <h3 class="text-sm font-medium">{{ t('admin.domains.dmarcRecord') }}</h3>
          <button type="button" class="text-xs text-accent hover:underline" @click="copy('dmarc', hints.dmarc)">
            {{ copied === 'dmarc' ? t('common.copied') : t('common.copy') }}
          </button>
        </div>
        <pre class="overflow-x-auto rounded-lg bg-page px-4 py-3 font-mono text-xs break-all whitespace-pre-wrap text-content-2">{{ hints.dmarc }}</pre>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { authLabel } from '@/utils/format'
import type { MessageSummary } from '@/api/types'

const props = defineProps<{
  message: Pick<MessageSummary, 'auth_spf' | 'auth_dkim' | 'auth_dmarc' | 'auth_detail'>
}>()

const { t } = useI18n()

const badges = computed(() =>
  [
    { key: 'SPF', result: props.message.auth_spf },
    { key: 'DKIM', result: props.message.auth_dkim },
    { key: 'DMARC', result: props.message.auth_dmarc },
  ].filter((item) => Boolean(item.result)),
)

function tone(result: string): string {
  switch (result) {
    case 'pass':
      return 'border-emerald-300 bg-emerald-50 text-emerald-700 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-300'
    case 'fail':
    case 'permerror':
      return 'border-red-300 bg-red-50 text-red-700 dark:border-red-800 dark:bg-red-950/40 dark:text-red-300'
    case 'softfail':
    case 'neutral':
    case 'temperror':
      return 'border-amber-300 bg-amber-50 text-amber-700 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300'
    default:
      return 'border-line bg-page text-content-3'
  }
}
</script>

<template>
  <div v-if="badges.length" class="space-y-2">
    <div class="flex flex-wrap gap-1.5">
      <span
        v-for="badge in badges"
        :key="badge.key"
        class="inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-semibold"
        :class="tone(badge.result)"
        :title="message.auth_detail"
      >
        <b>{{ badge.key }}</b>
        {{ authLabel(t, badge.result) }}
      </span>
    </div>
    <p
      v-if="message.auth_dmarc === 'fail'"
      class="rounded-lg border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300"
    >
      {{ t('mail.view.authWarning') }}
    </p>
  </div>
</template>

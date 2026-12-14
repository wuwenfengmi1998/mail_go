<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getReplyChain } from '@/api/mail'
import type { MessageDetail } from '@/api/types'
import MailReplyChainEntry from './MailReplyChainEntry.vue'

const props = withDefaults(
  defineProps<{
    title: string
    messages: MessageDetail[]
    hasMore?: boolean
    nextOffset?: number
    ownerMessageId: number
  }>(),
  {
    hasMore: false,
    nextOffset: 0,
  },
)

const { t } = useI18n()
const open = ref(false)
const entries = ref<MessageDetail[]>([...props.messages])
const hasMoreState = ref(props.hasMore)
const nextOffsetState = ref(props.nextOffset)
const loadingMore = ref(false)
const loadError = ref('')

watch(
  () => props.messages,
  (messages) => {
    entries.value = [...messages]
    loadError.value = ''
  },
)
watch(
  () => [props.hasMore, props.nextOffset] as const,
  ([hasMore, nextOffset]) => {
    hasMoreState.value = hasMore
    nextOffsetState.value = nextOffset
  },
)

function toggle() {
  open.value = !open.value
}

async function loadMore() {
  if (loadingMore.value || !hasMoreState.value) {
    return
  }
  loadingMore.value = true
  loadError.value = ''
  try {
    const page = await getReplyChain(props.ownerMessageId, nextOffsetState.value)
    const existing = new Set(entries.value.map((message) => message.id))
    for (const message of page.items) {
      if (!existing.has(message.id)) {
        entries.value.push(message)
        existing.add(message.id)
      }
    }
    hasMoreState.value = page.has_more
    nextOffsetState.value = page.next_offset
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    loadingMore.value = false
  }
}
</script>

<template>
  <section class="rounded-xl border border-line bg-page/30">
    <button
      type="button"
      class="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-page/60"
      :aria-expanded="open"
      @click="toggle"
    >
      <span class="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-page text-content-3">
        <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
          <polyline points="3 3 3 8 8 8" />
          <path d="M12 7v5l3 2" />
        </svg>
      </span>
      <span class="min-w-0 flex-1">
        <span class="block truncate text-sm font-medium text-content-1">
          {{ title }}
        </span>
        <span class="mt-0.5 block text-xs text-content-3">
          {{ t('mail.view.historyCount', { count: entries.length }) }}
        </span>
      </span>
      <span class="shrink-0 text-xs text-content-3">
        {{ open ? t('mail.view.historyCollapse') : t('mail.view.historyExpand') }}
      </span>
      <svg
        class="h-4 w-4 shrink-0 text-content-3 transition-transform"
        :class="open ? 'rotate-180' : ''"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
      >
        <path d="m6 9 6 6 6-6" />
      </svg>
    </button>

    <div v-if="open" class="border-t border-line">
      <div class="divide-y divide-line/70">
        <MailReplyChainEntry
          v-for="entry in entries"
          :key="entry.id"
          :message="entry"
        />
      </div>
      <div v-if="hasMoreState || loadingMore || loadError" class="border-t border-line px-3 py-2.5">
        <p v-if="loadError" class="mb-2 text-xs text-red-500 dark:text-red-400">
          {{ loadError }}
        </p>
        <button
          v-if="hasMoreState"
          type="button"
          :disabled="loadingMore"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-60"
          @click="loadMore"
        >
          {{ loadingMore ? t('common.loading') : t('mail.view.historyLoadMore') }}
        </button>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import HighlightText from '@/components/common/HighlightText.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import type { MessageSummary } from '@/api/types'
import { formatShortDate } from '@/utils/format'
import { useSiteStore } from '@/stores/site'

const props = withDefaults(
  defineProps<{
    message: MessageSummary
    selected?: boolean
    restorable?: boolean
    trash?: boolean
    terms?: string[]
    nested?: boolean
  }>(),
  {
    selected: false,
    restorable: false,
    trash: false,
    terms: () => [],
    nested: false,
  },
)

const emit = defineEmits<{
  open: [message: MessageSummary]
  toggleSelect: [id: number]
  move: [message: MessageSummary]
  remove: [message: MessageSummary]
  restore: [message: MessageSummary]
}>()

const { t, locale } = useI18n()
const site = useSiteStore()

const sentLike = computed(() => {
  const name = props.message.folder.toLowerCase()
  return name === 'sent' || name === 'drafts'
})
const displayName = computed(() =>
  sentLike.value
    ? props.message.to_name || props.message.to_email
    : props.message.from_name || props.message.from_email,
)
const displayAddress = computed(() =>
  sentLike.value ? props.message.to_email : props.message.from_email,
)
const deleteTitle = computed(() =>
  props.trash ? t('mail.list.permanentDelete') : t('mail.list.delete'),
)
const restoreTitle = computed(() =>
  props.trash ? t('mail.list.restore') : t('mail.list.notSpam'),
)
</script>

<template>
  <li
    class="group flex cursor-pointer items-center gap-3 transition-colors hover:bg-page"
    :class="[
      nested ? 'py-2.5 pl-12 pr-4 sm:pl-16 sm:pr-5' : 'px-4 py-3 sm:px-5',
      selected ? 'bg-primary/5' : '',
    ]"
    @click="emit('open', message)"
  >
    <label class="flex items-center" @click.stop>
      <input
        type="checkbox"
        :checked="selected"
        class="h-4 w-4 accent-[var(--app-primary)]"
        @change="emit('toggleSelect', message.id)"
      />
    </label>
    <UserAvatar :name="displayAddress" size-class="h-9 w-9 text-xs" />
    <div class="min-w-0 flex-1">
      <div class="flex items-center gap-2">
        <span
          v-if="!message.is_read"
          class="h-1.5 w-1.5 shrink-0 rounded-full bg-primary"
        />
        <span
          class="truncate text-sm"
          :class="message.is_read ? 'text-content-2' : 'font-semibold text-content-1'"
        >
          <HighlightText :text="displayName" :terms="terms" />
        </span>
        <span
          class="hidden truncate text-sm sm:block"
          :class="message.is_read ? 'text-content-1' : 'font-medium text-content-1'"
        >
          <HighlightText
            :text="message.subject || t('mail.list.noSubject')"
            :terms="terms"
          />
        </span>
        <span
          v-if="message.has_html && !message.snippet"
          class="hidden shrink-0 rounded-full bg-page px-2 py-0.5 text-[10px] text-content-3 md:inline"
        >
          HTML
        </span>
        <span class="ml-auto shrink-0 text-[11px] text-content-3">
          {{ formatShortDate(message.date, locale, site.site.timezone) }}
        </span>
      </div>
      <div class="mt-0.5 flex items-center gap-2">
        <span class="truncate text-xs text-content-2 sm:hidden">
          <HighlightText
            :text="message.subject || t('mail.list.noSubject')"
            :terms="terms"
          />
        </span>
        <span class="hidden truncate text-xs text-content-3 sm:block">
          <HighlightText
            :text="message.snippet || (message.has_html ? t('mail.list.htmlMail') : '')"
            :terms="terms"
          />
        </span>
      </div>
    </div>
    <button
      v-if="restorable"
      type="button"
      class="hidden h-8 w-8 shrink-0 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary sm:grid"
      :title="restoreTitle"
      @click.stop="emit('restore', message)"
    >
      <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <polyline points="1 4 1 10 7 10" />
        <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10" />
      </svg>
    </button>
    <button
      type="button"
      class="hidden h-8 w-8 shrink-0 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary sm:grid"
      :title="t('mail.list.move')"
      @click.stop="emit('move', message)"
    >
      <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
        <polyline points="12 11 15 14 12 17" />
        <line x1="8" y1="14" x2="15" y2="14" />
      </svg>
    </button>
    <button
      type="button"
      class="hidden h-8 w-8 shrink-0 place-items-center rounded-full text-content-3 transition-colors hover:bg-red-500/10 hover:text-red-500 sm:grid"
      :title="deleteTitle"
      @click.stop="emit('remove', message)"
    >
      <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <polyline points="3 6 5 6 21 6" />
        <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
      </svg>
    </button>
  </li>
</template>

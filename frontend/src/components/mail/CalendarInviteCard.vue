<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { respondCalendarInvite, type CalendarInviteAction } from '@/api/mail'
import type { CalendarInvite } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { useSiteStore } from '@/stores/site'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{
  invite: CalendarInvite
  messageId: number
}>()

const emit = defineEmits<{
  responded: []
}>()

const { t, locale } = useI18n()
const site = useSiteStore()
const busy = ref<CalendarInviteAction | null>(null)
const error = ref('')
const removeTarget = ref<{ etag: string; title: string } | null>(null)

const timezone = computed(() => site.site.timezone || 'UTC')

const actions: Array<{
  action: CalendarInviteAction
  partstat: string
  labelKey: string
  activeClass: string
}> = [
  {
    action: 'accept',
    partstat: 'ACCEPTED',
    labelKey: 'mail.invite.accept',
    activeClass: 'border-emerald-500 bg-emerald-500 text-white',
  },
  {
    action: 'tentative',
    partstat: 'TENTATIVE',
    labelKey: 'mail.invite.tentative',
    activeClass: 'border-amber-500 bg-amber-500 text-white',
  },
  {
    action: 'decline',
    partstat: 'DECLINED',
    labelKey: 'mail.invite.decline',
    activeClass: 'border-red-500 bg-red-500 text-white',
  },
]

const responseLabel = computed(() => {
  switch (props.invite.response) {
    case 'ACCEPTED':
      return t('mail.invite.accepted')
    case 'TENTATIVE':
      return t('mail.invite.tentativeStatus')
    case 'DECLINED':
      return t('mail.invite.declined')
    default:
      return ''
  }
})

const organizer = computed(() => {
  const value = props.invite.organizer
  if (!value) return ''
  if (value.name && value.name !== value.email) {
    return `${value.name} <${value.email}>`
  }
  return value.email
})

function formatDateOnly(value: string): string {
  if (!value) return ''
  const normalized = /^\d{4}-\d{2}-\d{2}$/.test(value) ? `${value}T12:00:00Z` : value
  const date = new Date(normalized)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat(locale.value, {
    timeZone: timezone.value,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).format(date)
}

const timeRange = computed(() => {
  const invite = props.invite
  if (!invite.start) return ''
  if (invite.all_day) {
    const start = formatDateOnly(invite.start)
    const end = invite.end && invite.end !== invite.start ? formatDateOnly(invite.end) : ''
    return end ? `${start} – ${end}` : start
  }
  const start = formatDateTime(invite.start, locale.value, timezone.value, false)
  const end = invite.end
    ? formatDateTime(invite.end, locale.value, timezone.value, false)
    : ''
  return end ? `${start} – ${end}` : start
})

async function respond(action: CalendarInviteAction, eventETag?: string): Promise<void> {
  if (busy.value) return
  busy.value = action
  error.value = ''
  try {
    await respondCalendarInvite(props.messageId, action, eventETag)
    removeTarget.value = null
    emit('responded')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('mail.invite.responseFailed')
  } finally {
    busy.value = null
  }
}

function confirmRemoval() {
  if (removeTarget.value) void respond('remove', removeTarget.value.etag)
}

function openRemoval() {
  if (!props.invite.event_etag) return
  error.value = ''
  removeTarget.value = {
    etag: props.invite.event_etag,
    title: props.invite.event_title || t('mail.invite.noTitle'),
  }
}
</script>

<template>
  <section class="rounded-xl border border-line bg-page/40 p-4">
    <div class="flex items-start gap-3">
      <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-indigo-500/10 text-indigo-500">
        <svg
          class="h-5 w-5"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
        >
          <rect x="3" y="5" width="18" height="16" rx="2" />
          <path d="M16 3v4M8 3v4M3 11h18" />
        </svg>
      </div>
      <div class="min-w-0 flex-1">
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-xs font-medium uppercase tracking-wide text-content-3">
            {{ t('mail.invite.title') }}
          </span>
          <span
            v-if="invite.cancelled"
            class="rounded-full bg-red-500/10 px-2 py-0.5 text-xs font-medium text-red-600 dark:text-red-400"
          >
            {{ t('mail.invite.cancelled') }}
          </span>
          <span
            v-else-if="responseLabel"
            class="rounded-full bg-indigo-500/10 px-2 py-0.5 text-xs font-medium text-indigo-600 dark:text-indigo-300"
          >
            {{ t('mail.invite.status') }}: {{ responseLabel }}
          </span>
        </div>
        <h2 class="mt-1 break-words text-base font-semibold text-content-1">
          {{ invite.summary || t('mail.invite.noTitle') }}
        </h2>
        <p v-if="timeRange" class="mt-1 text-sm text-content-2">{{ timeRange }}</p>
        <p v-if="invite.location" class="mt-1 text-sm text-content-2">
          {{ invite.location }}
        </p>
        <p v-if="organizer" class="mt-1 text-xs text-content-3">
          {{ t('mail.invite.organizer') }}: {{ organizer }}
        </p>
      </div>
    </div>

    <div v-if="!invite.cancelled && invite.can_respond" class="mt-4 flex flex-wrap gap-2">
      <button
        v-for="item in actions"
        :key="item.action"
        type="button"
        class="rounded-full border px-3 py-1.5 text-xs font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-60"
        :class="
          invite.response === item.partstat
            ? item.activeClass
            : 'border-line text-content-2 hover:bg-page'
        "
        :disabled="busy !== null"
        :aria-busy="busy === item.action"
        @click="respond(item.action)"
      >
        {{
          busy === item.action
            ? t('mail.invite.submitting')
            : t(item.labelKey)
        }}
      </button>
    </div>

    <button
      v-if="invite.can_remove"
      type="button"
      class="mt-4 rounded-full border border-red-500/40 px-3 py-1.5 text-xs font-medium text-red-600 transition-colors hover:bg-red-500/10 disabled:opacity-60 dark:text-red-400"
      :disabled="busy !== null"
      @click="openRemoval"
    >
      {{ t('mail.invite.removeEvent') }}
    </button>
    <ConfirmDialog
      :open="removeTarget !== null"
      :title="t('mail.invite.removeEvent')"
      :message="t('mail.invite.confirmRemove', { title: removeTarget?.title })"
      :confirm-label="t('common.delete')"
      :busy="busy === 'remove'"
      :error="error"
      @confirm="confirmRemoval"
      @cancel="removeTarget = null; error = ''"
    />
    <p v-if="error && !removeTarget" class="mt-3 text-xs text-red-600 dark:text-red-400">{{ error }}</p>
  </section>
</template>

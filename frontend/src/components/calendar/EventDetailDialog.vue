<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CalendarEvent } from '@/api/types'
import {
  addDaysToDateString,
  toDateInput,
  toTimeInput,
} from '@/utils/fullcalendar'

const props = defineProps<{
  open: boolean
  event: CalendarEvent | null
  rangeStart?: Date | null
  rangeEnd?: Date | null
  rangeAllDay?: boolean
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'edit', target: CalendarEvent): void
}>()

const { t } = useI18n()

const displayAllDay = computed(() => props.rangeAllDay ?? props.event?.all_day ?? false)
const displayStart = computed(() => props.rangeStart ?? props.event?.start ?? null)
const displayEnd = computed(() => props.rangeEnd ?? props.event?.end ?? null)

const timeText = computed(() => {
  if (!props.event) {
    return ''
  }
  const start = displayStart.value
  if (!start) {
    return ''
  }
  const end = displayEnd.value
  if (displayAllDay.value) {
    const startDate = toDateInput(start)
    const endRaw = toDateInput(end)
    const endInclusive = endRaw && endRaw > startDate ? addDaysToDateString(endRaw, -1) : startDate
    if (!endInclusive || endInclusive <= startDate) {
      return startDate
    }
    return `${startDate} ~ ${endInclusive}`
  }
  const startDate = toDateInput(start)
  const startTime = toTimeInput(start)
  if (!end) {
    return `${startDate} ${startTime}`.trim()
  }
  const endDate = toDateInput(end)
  const endTime = toTimeInput(end)
  if (startDate === endDate) {
    return `${startDate} ${startTime} - ${endTime}`
  }
  return `${startDate} ${startTime} - ${endDate} ${endTime}`
})

const repeatText = computed(() => {
  const raw = (props.event?.rrule ?? '').trim()
  if (!raw) {
    return ''
  }
  const match = raw.match(/^FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)(?:;UNTIL=(\d{8})(?:T\d{6}Z?)?)?$/i)
  if (!match) {
    return raw
  }
  const freq = (match[1] ?? '').toUpperCase()
  const modeKeys: Record<string, string> = {
    DAILY: 'calendar.repeatDaily',
    WEEKLY: 'calendar.repeatWeekly',
    MONTHLY: 'calendar.repeatMonthly',
    YEARLY: 'calendar.repeatYearly',
  }
  let label = t(modeKeys[freq] ?? 'calendar.repeatCustom')
  const untilRaw = match[2] ?? ''
  if (untilRaw.length === 8) {
    const until = `${untilRaw.slice(0, 4)}-${untilRaw.slice(4, 6)}-${untilRaw.slice(6, 8)}`
    label = `${label} (${t('calendar.repeatUntilValue', { date: until })})`
  }
  return label
})

function close() {
  emit('close')
}

function handleKeyDown(event: KeyboardEvent) {
  if (!props.open) {
    return
  }
  if (event.key === 'Escape') {
    event.preventDefault()
    close()
  }
}

onMounted(() => {
  document.addEventListener('keydown', handleKeyDown)
})

onBeforeUnmount(() => {
  document.removeEventListener('keydown', handleKeyDown)
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open && event"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="close"
    >
      <div
        role="dialog"
        aria-modal="true"
        :aria-label="t('calendar.detailTitle')"
        class="flex max-h-[90vh] w-full max-w-lg flex-col overflow-hidden rounded-2xl bg-surface shadow-xl"
      >
        <div class="flex items-center justify-between border-b border-line px-5 py-4">
          <h2 class="text-base font-semibold">{{ t('calendar.detailTitle') }}</h2>
          <button
            type="button"
            class="grid h-8 w-8 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-content-1"
            :aria-label="t('common.close')"
            @click="close"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>

        <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-5 text-sm">
          <h3 class="break-words text-lg font-semibold text-content-1">{{ event.title }}</h3>

          <div v-if="timeText">
            <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
              {{ t('calendar.detailTime') }}
            </p>
            <p class="text-content-1">{{ timeText }}</p>
          </div>

          <div v-if="repeatText">
            <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
              {{ t('calendar.repeat') }}
            </p>
            <p class="text-content-1">{{ repeatText }}</p>
          </div>

          <div v-if="event.attendees && event.attendees.length">
            <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
              {{ t('calendar.detailInvitees') }}
            </p>
            <ul class="space-y-1">
              <li
                v-for="email in event.attendees"
                :key="email"
                class="break-all text-content-1"
              >
                {{ email }}
              </li>
            </ul>
          </div>

          <div v-if="event.location">
            <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
              {{ t('calendar.location') }}
            </p>
            <p class="whitespace-pre-wrap break-words text-content-1">{{ event.location }}</p>
          </div>

          <div v-if="event.description">
            <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
              {{ t('calendar.description') }}
            </p>
            <p class="whitespace-pre-wrap break-words text-content-2">{{ event.description }}</p>
          </div>
        </div>

        <div class="flex flex-wrap justify-end gap-2 border-t border-line px-5 py-3">
          <button
            type="button"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
            @click="close"
          >
            {{ t('common.close') }}
          </button>
          <button
            type="button"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
            @click="emit('edit', event)"
          >
            {{ t('common.edit') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

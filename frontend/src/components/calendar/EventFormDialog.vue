<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { createEvent, deleteEvent, updateEvent } from '@/api/calendar'
import type { CalendarEvent, CalendarEventInput, CalendarEventMutation } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DateRangePicker from '@/components/calendar/DateRangePicker.vue'
import RecipientInput from '@/components/mail/RecipientInput.vue'
import {
  addDaysToDateString,
  combineLocalDate,
  toDateInput,
  toTimeInput,
} from '@/utils/fullcalendar'

export interface EventPreset {
  start: Date
  end: Date
  allDay: boolean
}

export interface EventSavedPayload {
  event: CalendarEventMutation
  previous: CalendarEvent | null
}

const props = defineProps<{
  open: boolean
  event: CalendarEvent | null
  preset?: EventPreset | null
}>()

const emit = defineEmits<{
  (event: 'saved', payload: EventSavedPayload): void
  (event: 'deleted', deleted: CalendarEvent, inviteFailed: string[]): void
  (event: 'close'): void
}>()

const { t } = useI18n()
const saving = ref(false)
const error = ref('')
const deleteConfirmOpen = ref(false)
const deleting = ref(false)
const deleteError = ref('')

type RepeatMode = 'none' | 'daily' | 'weekly' | 'monthly' | 'yearly' | 'custom'

const form = reactive({
  title: '',
  description: '',
  location: '',
  invitees: '',
  allDay: false,
  startDate: '',
  endDate: '',
  startTime: '',
  endTime: '',
  repeatMode: 'none' as RepeatMode,
  repeatUntil: '',
  customRRule: '',
  etag: '',
})

const repeatModeLabels = computed<Record<RepeatMode, string>>(() => ({
  none: t('calendar.repeatNone'),
  daily: t('calendar.repeatDaily'),
  weekly: t('calendar.repeatWeekly'),
  monthly: t('calendar.repeatMonthly'),
  yearly: t('calendar.repeatYearly'),
  custom: t('calendar.repeatCustom'),
}))

function parseRRule(raw: string) {
  const value = (raw || '').trim()
  if (!value) {
    return { mode: 'none' as RepeatMode, until: '', custom: '' }
  }
  const match = value.match(/^FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)(?:;UNTIL=(\d{8})(?:T\d{6}Z?)?)?$/i)
  if (!match) {
    return { mode: 'custom' as RepeatMode, until: '', custom: value }
  }
  const freq = (match[1] ?? '').toUpperCase()
  const modeMap: Record<string, RepeatMode> = {
    DAILY: 'daily',
    WEEKLY: 'weekly',
    MONTHLY: 'monthly',
    YEARLY: 'yearly',
  }
  const untilRaw = match[2] ?? ''
  const until =
    untilRaw.length === 8
      ? `${untilRaw.slice(0, 4)}-${untilRaw.slice(4, 6)}-${untilRaw.slice(6, 8)}`
      : ''
  return { mode: modeMap[freq] ?? 'custom', until, custom: '' }
}

function defaultRange() {
  const start = new Date()
  start.setMinutes(0, 0, 0)
  start.setHours(start.getHours() + 1)
  const end = new Date(start.getTime() + 60 * 60 * 1000)
  return { start, end }
}

function resetForm() {
  error.value = ''
  deleteConfirmOpen.value = false
  if (props.event) {
    const ev = props.event
    const rr = parseRRule(ev.rrule)
    const startDate = toDateInput(ev.start)
    let endDate = ev.all_day
      ? ev.end
        ? addDaysToDateString(toDateInput(ev.end), -1)
        : startDate
      : toDateInput(ev.end)
    if (!endDate || endDate < startDate) {
      endDate = startDate
    }
    Object.assign(form, {
      title: ev.title || '',
      description: ev.description || '',
      location: ev.location || '',
      invitees: (ev.attendees ?? []).join(', '),
      allDay: ev.all_day,
      startDate,
      endDate,
      startTime: ev.all_day ? '' : toTimeInput(ev.start),
      endTime: ev.all_day ? '' : toTimeInput(ev.end),
      repeatMode: rr.mode,
      repeatUntil: rr.until,
      customRRule: rr.custom,
      etag: ev.etag || '',
    })
    return
  }
  const fallback = defaultRange()
  let start = fallback.start
  let end = fallback.end
  let allDay = false
  if (props.preset) {
    start = props.preset.start
    end = props.preset.end
    allDay = props.preset.allDay
    if (!allDay && end.getTime() <= start.getTime()) {
      end = new Date(start.getTime() + 60 * 60 * 1000)
    }
  }
  const startDate = toDateInput(start)
  let endDate = toDateInput(end)
  if (allDay && props.preset) {
    // FullCalendar 全天选择的 end 是排他日期
    const inclusive = addDaysToDateString(endDate, -1)
    endDate = inclusive < startDate ? startDate : inclusive
  }
  Object.assign(form, {
    title: '',
    description: '',
    location: '',
    invitees: '',
    allDay,
    startDate,
    endDate: endDate < startDate ? startDate : endDate,
    startTime: allDay ? '' : toTimeInput(start),
    endTime: allDay ? '' : toTimeInput(end),
    repeatMode: 'none',
    repeatUntil: '',
    customRRule: '',
    etag: '',
  })
}

watch(
  () => form.allDay,
  (allDay) => {
    if (!allDay) {
      if (!form.startTime) {
        form.startTime = '09:00'
      }
      if (!form.endTime) {
        form.endTime = '10:00'
      }
    }
  },
)

watch(
  () => [props.open, props.event, props.preset] as const,
  ([open]) => {
    if (open) {
      resetForm()
    }
  },
  { immediate: true },
)

function close() {
  if (saving.value) {
    return
  }
  emit('close')
}

function parseInvitees(raw: string): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const part of raw.split(/[,;\n]+/)) {
    const email = part.trim()
    if (!email) {
      continue
    }
    const key = email.toLowerCase()
    if (seen.has(key)) {
      continue
    }
    seen.add(key)
    result.push(email)
  }
  return result
}

function buildRRule(): string {
  if (form.repeatMode === 'none') {
    return ''
  }
  if (form.repeatMode === 'custom') {
    return form.customRRule.trim()
  }
  const freq = form.repeatMode.toUpperCase()
  let rule = `FREQ=${freq}`
  if (form.repeatUntil) {
    rule += `;UNTIL=${form.repeatUntil.replace(/-/g, '')}T235959Z`
  }
  return rule
}

async function submit() {
  error.value = ''
  if (!form.title.trim()) {
    error.value = t('calendar.errors.titleRequired')
    return
  }
  const input: CalendarEventInput = {
    title: form.title.trim(),
    description: form.description.trim(),
    location: form.location.trim(),
    start: '',
    end: '',
    all_day: form.allDay,
    rrule: buildRRule(),
    attendees: parseInvitees(form.invitees),
  }
  if (form.allDay) {
    if (!form.startDate) {
      error.value = t('calendar.errors.startRequired')
      return
    }
    const endDate = form.endDate || form.startDate
    if (endDate < form.startDate) {
      error.value = t('calendar.errors.invalidRange')
      return
    }
    input.start = form.startDate
    input.end = addDaysToDateString(endDate, 1)
  } else {
    if (!form.startDate || !form.endDate || !form.startTime || !form.endTime) {
      error.value = t('calendar.errors.startRequired')
      return
    }
    const start = combineLocalDate(form.startDate, form.startTime)
    const end = combineLocalDate(form.endDate, form.endTime)
    if (!start || !end || Number.isNaN(start.getTime()) || Number.isNaN(end.getTime())) {
      error.value = t('calendar.errors.invalidRange')
      return
    }
    if (end.getTime() <= start.getTime()) {
      error.value = t('calendar.errors.invalidRange')
      return
    }
    input.start = start.toISOString()
    input.end = end.toISOString()
  }
  if (props.event) {
    input.etag = form.etag
  }
  saving.value = true
  try {
    const saved = props.event
      ? await updateEvent(props.event.id, input)
      : await createEvent(input)
    emit('saved', { event: saved, previous: props.event })
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    saving.value = false
  }
}

async function confirmDelete() {
  if (!props.event) {
    return
  }
  deleting.value = true
  deleteError.value = ''
  try {
    const deleted = props.event
    const result = await deleteEvent(props.event.id)
    deleteConfirmOpen.value = false
    emit('deleted', deleted, result?.invite_failed ?? [])
  } catch (err) {
    deleteError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    deleting.value = false
  }
}

</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="close"
    >
      <div
        role="dialog"
        aria-modal="true"
        :aria-label="event ? t('calendar.editTitle') : t('calendar.newTitle')"
        class="flex max-h-[92vh] w-full max-w-lg flex-col overflow-hidden rounded-2xl bg-surface shadow-xl"
      >
        <div class="flex items-center justify-between border-b border-line px-5 py-4">
          <h2 class="text-base font-semibold">
            {{ event ? t('calendar.editTitle') : t('calendar.newTitle') }}
          </h2>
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

        <form class="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4" @submit.prevent="submit">
          <p v-if="error" class="rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
            {{ error }}
          </p>
          <p
            v-if="event?.recurring"
            class="rounded-lg bg-amber-500/10 px-3 py-2 text-xs text-amber-600 dark:text-amber-400"
          >
            {{ t('calendar.recurringHint') }}
          </p>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.titleField') }} *</label>
            <input
              v-model="form.title"
              type="text"
              :placeholder="t('calendar.placeholders.title')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
            />
          </div>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.invite') }}</label>
            <RecipientInput
              v-model="form.invitees"
              :placeholder="t('calendar.invitePlaceholder')"
              :aria-label="t('calendar.invite')"
              input-class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none placeholder:text-content-3 focus:border-primary"
              teleport-dropdown
            />
          </div>

          <label class="flex items-center gap-2 text-sm text-content-2">
            <input v-model="form.allDay" type="checkbox" class="h-4 w-4 accent-[var(--app-primary)]" />
            {{ t('calendar.allDay') }}
          </label>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.dateRange') }}</label>
            <DateRangePicker
              :start-date="form.startDate"
              :end-date="form.endDate"
              :title="form.title || t('calendar.newTitle')"
              @update:start-date="form.startDate = $event"
              @update:end-date="form.endDate = $event"
            />
          </div>
          <div v-if="!form.allDay" class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.start') }}</label>
              <input
                v-model="form.startTime"
                type="time"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.end') }}</label>
              <input
                v-model="form.endTime"
                type="time"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
          </div>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.location') }}</label>
            <input
              v-model="form.location"
              type="text"
              :placeholder="t('calendar.placeholders.location')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
            />
          </div>

          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.repeat') }}</label>
              <select
                v-model="form.repeatMode"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              >
                <option v-for="(label, mode) in repeatModeLabels" :key="mode" :value="mode">
                  {{ label }}
                </option>
              </select>
            </div>
            <div v-if="form.repeatMode !== 'none' && form.repeatMode !== 'custom'">
              <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.repeatUntil') }}</label>
              <input
                v-model="form.repeatUntil"
                type="date"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
          </div>
          <div v-if="form.repeatMode === 'custom'">
            <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.customRule') }}</label>
            <input
              v-model="form.customRRule"
              type="text"
              placeholder="FREQ=WEEKLY;BYDAY=MO,WE"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 font-mono text-sm outline-none focus:border-primary"
            />
          </div>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('calendar.description') }}</label>
            <textarea
              v-model="form.description"
              rows="3"
              class="w-full resize-y rounded-lg border border-line bg-page px-3 py-2 text-sm outline-none focus:border-primary"
            />
          </div>
        </form>

        <div class="flex flex-wrap items-center justify-between gap-2 border-t border-line px-5 py-3">
          <div>
            <button
              v-if="event"
              type="button"
              :disabled="saving"
              class="h-9 rounded-full border border-line px-4 text-sm text-red-500 transition-colors hover:border-red-400 hover:bg-red-500/10 disabled:opacity-60"
              @click="deleteConfirmOpen = true"
            >
              {{ t('common.delete') }}
            </button>
          </div>
          <div class="flex gap-2">
            <button
              type="button"
              :disabled="saving"
              class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary disabled:opacity-60"
              @click="close"
            >
              {{ t('common.cancel') }}
            </button>
            <button
              type="button"
              :disabled="saving"
              class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:opacity-60"
              @click="submit"
            >
              {{ saving ? t('common.saving') : t('common.save') }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </Teleport>

  <ConfirmDialog
    :open="deleteConfirmOpen"
    :title="t('common.delete')"
    :message="t('calendar.deleteConfirm', { title: event?.title ?? '' })"
    :busy="deleting"
    :error="deleteError"
    @confirm="confirmDelete"
    @cancel="deleteConfirmOpen = false"
  />
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import FullCalendar from '@fullcalendar/vue3'
import type {
  CalendarOptions,
  DateClickInfo,
  DateSelectInfo,
  EventDropInfo,
  EventInput,
  EventResizeDoneInfo,
} from '@fullcalendar/vue3'
import {
  addDaysToDateString,
  fullCalendarLocale,
  fullCalendarLocales,
  fullCalendarPlugins,
  isDateOnlyString,
  parseLocalDate,
  toDateInput,
  todayDateString,
} from '@/utils/fullcalendar'
import { useThemeStore } from '@/stores/theme'

const props = withDefaults(
  defineProps<{
    startDate: string
    endDate: string
    title?: string
    color?: string
    editable?: boolean
    clearable?: boolean
  }>(),
  {
    title: '',
    color: '',
    editable: true,
    clearable: false,
  },
)

const emit = defineEmits<{
  (event: 'update:startDate', value: string): void
  (event: 'update:endDate', value: string): void
  (event: 'clear'): void
}>()

const { t, locale } = useI18n()
const theme = useThemeStore()
const rootRef = ref<HTMLElement | null>(null)
const calendarRef = ref<{
  getApi: () => {
    refetchEvents: () => void
    gotoDate: (date: Date | string) => void
    unselect: () => void
  }
} | null>(null)
const expanded = ref(false)
const pendingStart = ref<string | null>(null)

const hasRange = computed(() => isDateOnlyString(props.startDate))
const rangeLabel = computed(() => {
  const start = formatRangeDate(props.startDate)
  if (!start) {
    return t('calendar.selectDates')
  }
  const end = formatRangeDate(props.endDate || props.startDate)
  return !end || end === start ? start : `${start} – ${end}`
})

function formatRangeDate(value: string): string {
  if (!isDateOnlyString(value)) {
    return ''
  }
  const date = parseLocalDate(value)
  if (!date) {
    return ''
  }
  return new Intl.DateTimeFormat(locale.value, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    weekday: 'short',
  }).format(date)
}

function api() {
  return calendarRef.value?.getApi() ?? null
}

function emitRange(start: string, end: string): void {
  if (!isDateOnlyString(start)) {
    return
  }
  const normalizedEnd = isDateOnlyString(end) && end >= start ? end : start
  emit('update:startDate', start)
  emit('update:endDate', normalizedEnd)
}

function toggle(): void {
  if (!props.editable) {
    return
  }
  expanded.value = !expanded.value
  if (!expanded.value) {
    pendingStart.value = null
  }
  if (expanded.value && hasRange.value) {
    void nextTick(() => api()?.gotoDate(props.startDate))
  }
}

function clearRange(): void {
  pendingStart.value = null
  emit('update:startDate', '')
  emit('update:endDate', '')
  emit('clear')
}

function buildSelectionEvent(): EventInput[] {
  if (!hasRange.value) {
    return []
  }
  const start = props.startDate
  const end = isDateOnlyString(props.endDate) && props.endDate >= start ? props.endDate : start
  const color = props.color || 'var(--app-primary)'
  return [
    {
      id: 'pim-range-selection',
      title: props.title || t('calendar.selectionPreview'),
      start,
      end: addDaysToDateString(end, 1),
      allDay: true,
      backgroundColor: color,
      borderColor: color,
      textColor: 'var(--app-on-primary)',
      editable: props.editable,
      startEditable: props.editable,
      durationEditable: props.editable,
    },
  ]
}

const fetchSelectionEvents = async (): Promise<EventInput[]> => buildSelectionEvent()

function handleDateClick(info: DateClickInfo): void {
  if (!props.editable) {
    return
  }
  const clicked = info.dateStr.slice(0, 10)
  if (!isDateOnlyString(clicked)) {
    return
  }
  const pending = pendingStart.value
  pendingStart.value = null
  if (pending) {
    const start = pending <= clicked ? pending : clicked
    const end = pending <= clicked ? clicked : pending
    emitRange(start, end)
    return
  }
  pendingStart.value = clicked
  emitRange(clicked, clicked)
}

function handleSelect(info: DateSelectInfo): void {
  if (!props.editable) {
    return
  }
  const start = info.startStr.slice(0, 10)
  const endExclusive = info.endStr.slice(0, 10)
  const end = addDaysToDateString(endExclusive, -1)
  if (end <= start) {
    api()?.unselect()
    return
  }
  pendingStart.value = null
  emitRange(start, end)
}

function applyDraggedRange(info: EventDropInfo | EventResizeDoneInfo): void {
  if (!props.editable) {
    info.revert()
    return
  }
  if (!info.event.start) {
    info.revert()
    return
  }
  const start = toDateInput(info.event.start)
  const endExclusive = info.event.end ? toDateInput(info.event.end) : addDaysToDateString(start, 1)
  pendingStart.value = null
  emitRange(start, addDaysToDateString(endExclusive, -1))
}

function handleDatesSet(): void {
  void nextTick(() => {
    rootRef.value?.querySelectorAll<HTMLButtonElement>('.fc button').forEach((button) => {
      button.type = 'button'
    })
  })
}

const calendarOptions = computed<CalendarOptions>(() => ({
  plugins: fullCalendarPlugins,
  locale: fullCalendarLocale(locale.value),
  locales: fullCalendarLocales,
  colorScheme: theme.effectiveMode,
  initialView: 'dayGridMonth',
  initialDate: hasRange.value ? props.startDate : todayDateString(),
  headerToolbar: { left: 'prev,today,next', center: 'title', right: '' },
  firstDay: 1,
  height: 'auto',
  selectable: true,
  editable: props.editable,
  eventStartEditable: props.editable,
  eventDurationEditable: props.editable,
  dayMaxEvents: 1,
  events: fetchSelectionEvents,
  dateClick: handleDateClick,
  select: handleSelect,
  eventDrop: applyDraggedRange,
  eventResize: applyDraggedRange,
  datesSet: handleDatesSet,
  longPressDelay: 300,
  selectLongPressDelay: 300,
}))

watch(
  [
    () => props.startDate,
    () => props.endDate,
    () => props.title,
    () => props.color,
    () => props.editable,
  ],
  () => {
    if (hasRange.value) {
      api()?.gotoDate(props.startDate)
    }
    api()?.refetchEvents()
  },
)

watch(
  () => props.editable,
  (value) => {
    if (!value) {
      expanded.value = false
      pendingStart.value = null
    }
  },
)
</script>

<template>
  <div ref="rootRef" class="pim-date-range-picker">
    <div
      class="flex w-full items-center gap-2 rounded-xl border border-line bg-page px-3 py-2 transition-colors"
      :class="expanded ? 'border-primary' : ''"
    >
      <button
        type="button"
        class="flex min-w-0 flex-1 items-center gap-2 text-left disabled:cursor-not-allowed disabled:opacity-60"
        :aria-expanded="expanded"
        :aria-label="t('calendar.selectDates')"
        :disabled="!editable"
        @click="toggle"
      >
        <svg
          class="h-4 w-4 shrink-0 text-content-3"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
        >
          <rect x="3" y="5" width="18" height="16" rx="2" />
          <path d="M8 3v4M16 3v4M3 10h18" />
        </svg>
        <span
          class="min-w-0 flex-1 truncate text-sm"
          :class="hasRange ? 'text-content-1' : 'text-content-3'"
        >
          {{ rangeLabel }}
        </span>
        <svg
          class="h-4 w-4 shrink-0 text-content-3 transition-transform"
          :class="expanded ? 'rotate-180' : ''"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
        >
          <path d="m6 9 6 6 6-6" />
        </svg>
      </button>
      <button
        v-if="clearable && hasRange && editable"
        type="button"
        class="shrink-0 rounded-full border border-line px-2 py-0.5 text-[11px] text-content-3 transition-colors hover:border-red-400 hover:text-red-500"
        @click="clearRange"
      >
        {{ t('calendar.clearDates') }}
      </button>
    </div>

    <div v-if="expanded" class="mt-2 rounded-xl border border-line bg-page/40 p-2">
      <FullCalendar ref="calendarRef" class="pim-calendar pim-mini-calendar" :options="calendarOptions" />
      <p class="mt-2 px-1 text-xs text-content-3">{{ t('calendar.dateRangeHint') }}</p>
    </div>
  </div>
</template>

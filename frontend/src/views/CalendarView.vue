<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import FullCalendar from '@fullcalendar/vue3'
import type {
  CalendarOptions,
  DateSelectInfo,
  EventClickInfo,
  EventDropInfo,
  EventInput,
  EventResizeDoneInfo,
} from '@fullcalendar/vue3'
import { getEvent, getEventOccurrences, updateEvent } from '@/api/calendar'
import type { CalendarEvent } from '@/api/types'
import PageHeader from '@/components/common/PageHeader.vue'
import EventFormDialog, { type EventPreset } from '@/components/calendar/EventFormDialog.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import { useThemeStore } from '@/stores/theme'
import {
  addDaysToDateString,
  fullCalendarLocale,
  fullCalendarLocales,
  fullCalendarPlugins,
  toDateInput,
} from '@/utils/fullcalendar'

const { t, locale } = useI18n()
const theme = useThemeStore()

const calendarRef = ref<{ getApi: () => { refetchEvents: () => void } } | null>(null)
const loadingEvents = ref(false)
const error = ref('')
const dialogOpen = ref(false)
const editingEvent = ref<CalendarEvent | null>(null)
const preset = ref<EventPreset | null>(null)

async function fetchCalendarEvents(info: { start: Date; end: Date }): Promise<EventInput[]> {
  loadingEvents.value = true
  error.value = ''
  try {
    const response = await getEventOccurrences(info.start.toISOString(), info.end.toISOString())
    return response.items.map((occ) => ({
      id: occ.id,
      title: occ.title,
      start: occ.start,
      end: occ.end,
      allDay: occ.all_day,
      editable: !occ.recurring,
      startEditable: !occ.recurring,
      durationEditable: !occ.recurring,
      extendedProps: {
        resourceId: occ.resource_id,
        recurring: occ.recurring,
      },
    }))
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.loadFailed')
    return []
  } finally {
    loadingEvents.value = false
  }
}

function refreshEvents() {
  calendarRef.value?.getApi().refetchEvents()
}

function openCreate(presetValue: EventPreset | null = null) {
  editingEvent.value = null
  preset.value = presetValue
  dialogOpen.value = true
}

function handleSelect(info: DateSelectInfo) {
  openCreate({ start: info.start, end: info.end, allDay: info.allDay })
}

async function handleEventClick(info: EventClickInfo) {
  const resourceId = Number(info.event.extendedProps.resourceId)
  if (!resourceId) {
    return
  }
  error.value = ''
  try {
    editingEvent.value = await getEvent(resourceId)
    preset.value = null
    dialogOpen.value = true
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.loadFailed')
  }
}

async function handleEventChange(info: EventDropInfo | EventResizeDoneInfo) {
  const resourceId = Number(info.event.extendedProps.resourceId)
  if (!resourceId) {
    info.revert()
    return
  }
  if (info.event.extendedProps.recurring) {
    info.revert()
    error.value = t('calendar.recurringDragDisabled')
    return
  }
  error.value = ''
  try {
    const detail = await getEvent(resourceId)
    const allDay = info.event.allDay
    let start = ''
    let end = ''
    if (allDay) {
      start = toDateInput(info.event.start)
      const rawEnd = info.event.end ? toDateInput(info.event.end) : ''
      end = rawEnd && rawEnd > start ? rawEnd : addDaysToDateString(start, 1)
    } else {
      const startDate = info.event.start ?? new Date()
      const endDate = info.event.end ?? new Date(startDate.getTime() + 60 * 60 * 1000)
      start = startDate.toISOString()
      end = endDate.toISOString()
    }
    await updateEvent(resourceId, {
      title: detail.title,
      description: detail.description,
      location: detail.location,
      start,
      end,
      all_day: allDay,
      rrule: detail.rrule,
      etag: detail.etag,
    })
    refreshEvents()
  } catch (err) {
    info.revert()
    error.value = err instanceof Error ? err.message : t('calendar.saveFailed')
  }
}

function handleSaved() {
  dialogOpen.value = false
  editingEvent.value = null
  refreshEvents()
}

function handleDeleted() {
  dialogOpen.value = false
  editingEvent.value = null
  refreshEvents()
}

const calendarOptions = computed<CalendarOptions>(() => ({
  plugins: fullCalendarPlugins,
  locale: fullCalendarLocale(locale.value),
  locales: fullCalendarLocales,
  colorScheme: theme.effectiveMode,
  timeZone: 'local',
  initialView: 'dayGridMonth',
  headerToolbar: {
    left: 'prev,next today',
    center: 'title',
    right: 'dayGridMonth,timeGridWeek,timeGridDay,listMonth',
  },
  buttons: {
    dayGridMonth: { text: t('calendar.views.month') },
    timeGridWeek: { text: t('calendar.views.week') },
    timeGridDay: { text: t('calendar.views.day') },
    listMonth: { text: t('calendar.views.list') },
  },
  height: 'auto',
  editable: true,
  selectable: true,
  selectMirror: true,
  dayMaxEvents: true,
  nowIndicator: true,
  firstDay: 1,
  events: fetchCalendarEvents,
  select: handleSelect,
  eventClick: handleEventClick,
  eventDrop: handleEventChange,
  eventResize: handleEventChange,
}))
</script>

<template>
  <MailLayout>
    <section class="rounded-2xl bg-surface p-5 shadow-sm ring-1 ring-line sm:p-7">
      <PageHeader :title="t('calendar.title')" :subtitle="t('calendar.subtitle')">
        <template #actions>
          <span v-if="loadingEvents" class="text-xs text-content-3">{{ t('common.loading') }}</span>
          <button
            type="button"
            class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
            @click="openCreate()"
          >
            + {{ t('calendar.add') }}
          </button>
        </template>
      </PageHeader>

      <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
        {{ error }}
      </p>

      <div class="mt-5">
        <FullCalendar ref="calendarRef" class="pim-calendar" :options="calendarOptions" />
      </div>
    </section>

    <EventFormDialog
      :open="dialogOpen"
      :event="editingEvent"
      :preset="preset"
      @saved="handleSaved"
      @deleted="handleDeleted"
      @close="dialogOpen = false"
    />
  </MailLayout>
</template>

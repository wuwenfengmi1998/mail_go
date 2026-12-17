<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import FullCalendar from '@fullcalendar/vue3'
import type {
  CalendarOptions,
  DateClickInfo,
  DateSelectInfo,
  DayCellInfo,
  EventClickInfo,
  EventDisplayInfo,
  EventDropInfo,
  EventInput,
  EventResizeDoneInfo,
} from '@fullcalendar/vue3'
import {
  createEvent,
  deleteEvent,
  getEvent,
  getEventOccurrences,
  updateEvent,
} from '@/api/calendar'
import type { CalendarEvent, CalendarEventInput } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import ContextMenu, { type MenuItem } from '@/components/common/ContextMenu.vue'
import PageHeader from '@/components/common/PageHeader.vue'
import EventDetailDialog from '@/components/calendar/EventDetailDialog.vue'
import EventFormDialog, {
  type EventPreset,
  type EventSavedPayload,
} from '@/components/calendar/EventFormDialog.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import { useEventHistory } from '@/composables/useEventHistory'
import { useThemeStore } from '@/stores/theme'
import {
  addDaysToDateString,
  diffDateStrings,
  fullCalendarLocale,
  fullCalendarLocales,
  fullCalendarPlugins,
  parseLocalDate,
  toDateInput,
  todayDateString,
} from '@/utils/fullcalendar'

interface ContextTarget {
  kind: 'day' | 'event'
  date: string
  resourceId: number
}

interface ClipboardEvent {
  title: string
  description: string
  location: string
  start: string
  end: string
  all_day: boolean
  rrule: string
}

const { t, locale } = useI18n()
const theme = useThemeStore()

const calendarRef = ref<{
  getApi: () => {
    refetchEvents: () => void
    unselect: () => void
  }
} | null>(null)
const loadingEvents = ref(false)
const error = ref('')
const notice = ref('')
const dialogOpen = ref(false)
const editingEvent = ref<CalendarEvent | null>(null)
const preset = ref<EventPreset | null>(null)
const detailOpen = ref(false)
const detailEvent = ref<CalendarEvent | null>(null)
const detailRange = ref<{
  start: Date | null
  end: Date | null
  allDay: boolean
} | null>(null)
const selectedDate = ref(todayDateString())
const selectedEventId = ref(0)
const clipboard = ref<ClipboardEvent | null>(null)
const contextMenu = ref<{
  open: boolean
  x: number
  y: number
  target: ContextTarget
}>({
  open: false,
  x: 0,
  y: 0,
  target: { kind: 'day', date: todayDateString(), resourceId: 0 },
})
const deletingEvent = ref<CalendarEvent | null>(null)
const deleteConfirmOpen = ref(false)
const deleteBusy = ref(false)
const deleteError = ref('')

let selectedDayEl: HTMLElement | null = null
let selectedEventEl: HTMLElement | null = null
let lastDateClickTime = 0
let lastDateClickValue = ''
let lastEventClickTime = 0
let lastEventClickId = 0
let noticeTimer: ReturnType<typeof setTimeout> | undefined

const {
  canUndo,
  canRedo,
  busy: historyBusy,
  recordCreate,
  recordUpdate,
  recordDelete,
  undo,
  redo,
} = useEventHistory(() => {
  refreshEvents()
})

function showNotice(message: string): void {
  notice.value = message
  if (noticeTimer) {
    clearTimeout(noticeTimer)
  }
  noticeTimer = setTimeout(() => {
    noticeTimer = undefined
    notice.value = ''
  }, 2500)
}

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

function unselectDates() {
  calendarRef.value?.getApi().unselect()
}

function clearDayHighlight() {
  if (selectedDayEl) {
    selectedDayEl.classList.remove('pim-selected-day')
    selectedDayEl = null
  }
}

function setDayHighlight(el: HTMLElement | null, dateStr: string) {
  clearDayHighlight()
  selectedDate.value = dateStr
  if (el) {
    selectedDayEl = el
    el.classList.add('pim-selected-day')
  }
}

function clearEventHighlight() {
  if (selectedEventEl) {
    selectedEventEl.classList.remove('pim-event-selected')
    selectedEventEl = null
  }
  selectedEventId.value = 0
}

function setEventHighlight(el: HTMLElement | null, resourceId: number) {
  clearEventHighlight()
  selectedEventId.value = resourceId
  if (el) {
    selectedEventEl = el
    el.classList.add('pim-event-selected')
  }
}

function openCreate(presetValue: EventPreset | null = null) {
  editingEvent.value = null
  preset.value = presetValue
  dialogOpen.value = true
}

function singleDayPreset(dateStr: string): EventPreset | null {
  const base = parseLocalDate(dateStr)
  if (!base) {
    return null
  }
  const end = new Date(base)
  end.setDate(end.getDate() + 1)
  return { start: base, end, allDay: true }
}

function handleDateClick(info: DateClickInfo) {
  const dateStr = info.dateStr.slice(0, 10)
  clearEventHighlight()
  setDayHighlight(info.dayEl, dateStr)
  const now = Date.now()
  if (dateStr === lastDateClickValue && now - lastDateClickTime < 400) {
    lastDateClickValue = ''
    lastDateClickTime = 0
    if (info.allDay) {
      const next = singleDayPreset(dateStr)
      if (next) {
        openCreate(next)
      }
    } else {
      openCreate({
        start: info.date,
        end: new Date(info.date.getTime() + 60 * 60 * 1000),
        allDay: false,
      })
    }
    return
  }
  lastDateClickValue = dateStr
  lastDateClickTime = now
}

function handleSelect(info: DateSelectInfo) {
  if (info.allDay) {
    const start = info.startStr.slice(0, 10)
    const endExclusive = info.endStr.slice(0, 10)
    const end = addDaysToDateString(endExclusive, -1)
    if (end <= start) {
      unselectDates()
      return
    }
    const startDate = parseLocalDate(start)
    const endDate = parseLocalDate(addDaysToDateString(end, 1))
    if (!startDate || !endDate) {
      unselectDates()
      return
    }
    selectedDate.value = start
    openCreate({ start: startDate, end: endDate, allDay: true })
    return
  }
  if (info.end.getTime() <= info.start.getTime()) {
    unselectDates()
    return
  }
  selectedDate.value = toDateInput(info.start)
  openCreate({ start: info.start, end: info.end, allDay: false })
}

async function openEdit(resourceId: number) {
  error.value = ''
  try {
    editingEvent.value = await getEvent(resourceId)
    preset.value = null
    dialogOpen.value = true
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.loadFailed')
  }
}

async function openDetail(
  resourceId: number,
  range: { start: Date | null; end: Date | null; allDay: boolean } | null = null,
) {
  error.value = ''
  try {
    detailEvent.value = await getEvent(resourceId)
    detailRange.value = range
    detailOpen.value = true
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.loadFailed')
  }
}

function handleDetailEdit(event: CalendarEvent) {
  detailOpen.value = false
  void openEdit(event.id)
}

async function handleEventClick(info: EventClickInfo) {
  const resourceId = Number(info.event.extendedProps.resourceId)
  if (!resourceId) {
    return
  }
  clearDayHighlight()
  setEventHighlight(info.el, resourceId)
  selectedDate.value = info.event.start ? toDateInput(info.event.start) : selectedDate.value
  const now = Date.now()
  if (resourceId === lastEventClickId && now - lastEventClickTime < 400) {
    lastEventClickId = 0
    lastEventClickTime = 0
    await openDetail(resourceId, {
      start: info.event.start,
      end: info.event.end,
      allDay: info.event.allDay,
    })
    return
  }
  lastEventClickId = resourceId
  lastEventClickTime = now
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
    const updated = await updateEvent(resourceId, {
      title: detail.title,
      description: detail.description,
      location: detail.location,
      start,
      end,
      all_day: allDay,
      rrule: detail.rrule,
      etag: detail.etag,
    })
    recordUpdate(detail, updated)
    if (updated.invite_failed?.length) {
      error.value = t('calendar.inviteFailed', { emails: updated.invite_failed.join(', ') })
    }
    refreshEvents()
  } catch (err) {
    info.revert()
    error.value = err instanceof Error ? err.message : t('calendar.saveFailed')
  }
}

function showInviteFailures(emails: string[] | undefined) {
  if (emails && emails.length) {
    error.value = t('calendar.inviteFailed', { emails: emails.join(', ') })
  }
}

function handleSaved(payload: EventSavedPayload) {
  if (payload.previous) {
    recordUpdate(payload.previous, payload.event)
    showNotice(t('calendar.saved'))
  } else {
    recordCreate(payload.event)
    showNotice(t('calendar.created'))
  }
  dialogOpen.value = false
  editingEvent.value = payload.event
  showInviteFailures(payload.event.invite_failed)
  refreshEvents()
}

function handleDeleted(deleted: CalendarEvent, inviteFailed: string[] = []) {
  recordDelete(deleted)
  dialogOpen.value = false
  editingEvent.value = null
  showNotice(t('calendar.deleted'))
  showInviteFailures(inviteFailed)
  refreshEvents()
}

function openContextMenu(event: MouseEvent, target: ContextTarget) {
  contextMenu.value = {
    open: true,
    x: event.clientX,
    y: event.clientY,
    target,
  }
}

function handleDayCellDidMount(info: DayCellInfo & { el: HTMLElement }) {
  if (info.el.dataset.pimCtxBound === '1') {
    return
  }
  info.el.dataset.pimCtxBound = '1'
  info.el.addEventListener('contextmenu', (event) => {
    event.preventDefault()
    event.stopPropagation()
    const rawDate = info.el.dataset.date ?? ''
    const dateStr = parseLocalDate(rawDate.slice(0, 10)) ? rawDate.slice(0, 10) : toDateInput(info.date)
    clearEventHighlight()
    setDayHighlight(info.el, dateStr)
    openContextMenu(event, { kind: 'day', date: dateStr, resourceId: 0 })
  })
}

function handleEventDidMount(info: EventDisplayInfo & { el: HTMLElement }) {
  if (info.el.dataset.pimCtxBound === '1') {
    return
  }
  info.el.dataset.pimCtxBound = '1'
  info.el.addEventListener('contextmenu', (event) => {
    event.preventDefault()
    event.stopPropagation()
    const resourceId = Number(info.event.extendedProps.resourceId)
    if (!resourceId) {
      return
    }
    const dateStr = info.event.start ? toDateInput(info.event.start) : selectedDate.value || todayDateString()
    clearDayHighlight()
    setEventHighlight(info.el, resourceId)
    selectedDate.value = dateStr
    openContextMenu(event, { kind: 'event', date: dateStr, resourceId })
  })
}

function handleCalendarContextMenu(event: MouseEvent) {
  if (event.defaultPrevented) {
    return
  }
  const target = event.target as HTMLElement | null
  if (target?.closest('.fc-event')) {
    return
  }
  event.preventDefault()
  const dateEl = target?.closest<HTMLElement>('[data-date]')
  const rawDate = dateEl?.dataset.date ?? ''
  const dateStr = parseLocalDate(rawDate.slice(0, 10)) ? rawDate.slice(0, 10) : selectedDate.value || todayDateString()
  clearEventHighlight()
  if (dateEl) {
    setDayHighlight(dateEl, dateStr)
  } else {
    selectedDate.value = dateStr
  }
  openContextMenu(event, { kind: 'day', date: dateStr, resourceId: 0 })
}

const contextItems = computed<MenuItem[]>(() => {
  const target = contextMenu.value.target
  const items: MenuItem[] = []
  if (target.kind === 'event' && target.resourceId) {
    items.push({ key: 'edit', label: t('calendar.contextEdit') })
    items.push({ key: 'copy', label: t('calendar.contextCopy') })
  } else {
    items.push({ key: 'add', label: t('calendar.contextAdd') })
  }
  if (clipboard.value) {
    items.push({ key: 'paste', label: t('calendar.contextPaste') })
  }
  if (target.kind === 'event' && target.resourceId) {
    items.push({ key: 'delete', label: t('calendar.contextDelete'), danger: true })
  }
  return items
})

async function copyEventById(resourceId: number) {
  try {
    const detail = await getEvent(resourceId)
    clipboard.value = {
      title: detail.title,
      description: detail.description,
      location: detail.location,
      start: detail.start,
      end: detail.end,
      all_day: detail.all_day,
      rrule: detail.rrule,
    }
    showNotice(t('calendar.copied'))
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.loadFailed')
  }
}

async function pasteToDate(targetDate: string) {
  const source = clipboard.value
  if (!source) {
    showNotice(t('calendar.noEventToPaste'))
    return
  }
  if (!parseLocalDate(targetDate)) {
    return
  }
  error.value = ''
  try {
    let input: CalendarEventInput
    if (source.all_day) {
      const srcStart = source.start.slice(0, 10)
      const srcEnd = source.end ? source.end.slice(0, 10) : addDaysToDateString(srcStart, 1)
      const durationDays = Math.max(1, diffDateStrings(srcStart, srcEnd))
      input = {
        title: source.title,
        description: source.description,
        location: source.location,
        start: targetDate,
        end: addDaysToDateString(targetDate, durationDays),
        all_day: true,
        rrule: source.rrule,
      }
    } else {
      const srcStart = new Date(source.start)
      const srcEnd = new Date(source.end)
      if (Number.isNaN(srcStart.getTime()) || Number.isNaN(srcEnd.getTime())) {
        return
      }
      const duration = Math.max(0, srcEnd.getTime() - srcStart.getTime())
      const srcDateStr = toDateInput(srcStart)
      const shift = diffDateStrings(srcDateStr, targetDate)
      const newStart = new Date(srcStart)
      newStart.setDate(newStart.getDate() + shift)
      const newEnd = new Date(newStart.getTime() + duration)
      input = {
        title: source.title,
        description: source.description,
        location: source.location,
        start: newStart.toISOString(),
        end: newEnd.toISOString(),
        all_day: false,
        rrule: source.rrule,
      }
    }
    const created = await createEvent(input)
    recordCreate(created)
    showNotice(t('calendar.pasted'))
    refreshEvents()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.saveFailed')
  }
}

async function askDeleteEvent(resourceId: number) {
  error.value = ''
  try {
    deletingEvent.value = await getEvent(resourceId)
    deleteError.value = ''
    deleteConfirmOpen.value = true
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.loadFailed')
  }
}

async function confirmDeleteEvent() {
  const target = deletingEvent.value
  if (!target) {
    return
  }
  deleteBusy.value = true
  deleteError.value = ''
  try {
    const result = await deleteEvent(target.id)
    recordDelete(target)
    deleteConfirmOpen.value = false
    deletingEvent.value = null
    clearEventHighlight()
    showNotice(t('calendar.deleted'))
    showInviteFailures(result?.invite_failed)
    refreshEvents()
  } catch (err) {
    deleteError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    deleteBusy.value = false
  }
}

async function handleContextSelect(key: string) {
  const target = contextMenu.value.target
  if (key === 'add') {
    const next = singleDayPreset(target.date)
    if (next) {
      openCreate(next)
    }
    return
  }
  if (key === 'edit' && target.resourceId) {
    await openEdit(target.resourceId)
    return
  }
  if (key === 'copy' && target.resourceId) {
    await copyEventById(target.resourceId)
    return
  }
  if (key === 'paste') {
    await pasteToDate(target.date)
    return
  }
  if (key === 'delete' && target.resourceId) {
    await askDeleteEvent(target.resourceId)
  }
}

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false
  }
  const tag = target.tagName.toLowerCase()
  return tag === 'input' || tag === 'textarea' || tag === 'select' || target.isContentEditable
}

function historyBlocked(): boolean {
  return dialogOpen.value || detailOpen.value || deleteConfirmOpen.value || contextMenu.value.open
}

async function runUndo() {
  if (!canUndo.value) {
    return
  }
  try {
    const applied = await undo()
    if (applied) {
      showNotice(t('calendar.undone'))
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.saveFailed')
  }
}

async function runRedo() {
  if (!canRedo.value) {
    return
  }
  try {
    const applied = await redo()
    if (applied) {
      showNotice(t('calendar.redone'))
    }
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('calendar.saveFailed')
  }
}

function handleKeyDown(event: KeyboardEvent) {
  if (!(event.ctrlKey || event.metaKey) || isTypingTarget(event.target)) {
    return
  }
  const key = event.key.toLowerCase()
  if (!event.shiftKey && key === 'z') {
    if (historyBlocked()) {
      return
    }
    event.preventDefault()
    void runUndo()
    return
  }
  if ((!event.shiftKey && key === 'y') || (event.shiftKey && key === 'z')) {
    if (historyBlocked()) {
      return
    }
    event.preventDefault()
    void runRedo()
    return
  }
  if (!event.shiftKey && key === 'c' && selectedEventId.value) {
    void copyEventById(selectedEventId.value)
    return
  }
  if (!event.shiftKey && key === 'v' && clipboard.value) {
    event.preventDefault()
    void pasteToDate(selectedDate.value || todayDateString())
  }
}

onMounted(() => {
  document.addEventListener('keydown', handleKeyDown)
})

onBeforeUnmount(() => {
  document.removeEventListener('keydown', handleKeyDown)
  if (noticeTimer) {
    clearTimeout(noticeTimer)
  }
})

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
  selectLongPressDelay: 300,
  longPressDelay: 300,
  dayMaxEvents: true,
  nowIndicator: true,
  firstDay: 1,
  events: fetchCalendarEvents,
  dateClick: handleDateClick,
  select: handleSelect,
  eventClick: handleEventClick,
  eventDrop: handleEventChange,
  eventResize: handleEventChange,
  dayCellDidMount: handleDayCellDidMount,
  eventDidMount: handleEventDidMount,
}))
</script>

<template>
  <MailLayout>
    <section class="rounded-2xl bg-surface p-5 shadow-sm ring-1 ring-line sm:p-7">
      <PageHeader :title="t('calendar.title')" :subtitle="t('calendar.subtitle')">
        <template #actions>
          <span v-if="loadingEvents" class="text-xs text-content-3">{{ t('common.loading') }}</span>
          <div class="flex items-center gap-1">
            <button
              type="button"
              class="grid h-9 w-9 place-items-center rounded-full border border-line text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:border-line disabled:hover:text-content-2"
              :disabled="!canUndo || historyBusy"
              :title="`${t('calendar.undo')} (Ctrl+Z)`"
              :aria-label="t('calendar.undo')"
              @click="runUndo"
            >
              <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M9 14 4 9l5-5" />
                <path d="M4 9h10.5a5.5 5.5 0 0 1 0 11H11" />
              </svg>
            </button>
            <button
              type="button"
              class="grid h-9 w-9 place-items-center rounded-full border border-line text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:border-line disabled:hover:text-content-2"
              :disabled="!canRedo || historyBusy"
              :title="`${t('calendar.redo')} (Ctrl+Y)`"
              :aria-label="t('calendar.redo')"
              @click="runRedo"
            >
              <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m15 14 5-5-5-5" />
                <path d="M20 9H9.5a5.5 5.5 0 0 0 0 11H13" />
              </svg>
            </button>
          </div>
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
      <p v-if="notice" class="mt-4 rounded-lg bg-primary/10 px-3 py-2 text-xs text-primary">
        {{ notice }}
      </p>

      <div class="mt-5" @contextmenu="handleCalendarContextMenu">
        <FullCalendar ref="calendarRef" class="pim-calendar" :options="calendarOptions" />
      </div>
    </section>

    <ContextMenu
      :open="contextMenu.open"
      :x="contextMenu.x"
      :y="contextMenu.y"
      :items="contextItems"
      @select="handleContextSelect"
      @close="contextMenu.open = false"
    />

    <EventDetailDialog
      :open="detailOpen"
      :event="detailEvent"
      :range-start="detailRange?.start ?? null"
      :range-end="detailRange?.end ?? null"
      :range-all-day="detailRange?.allDay"
      @close="detailOpen = false"
      @edit="handleDetailEdit"
    />

    <EventFormDialog
      :open="dialogOpen"
      :event="editingEvent"
      :preset="preset"
      @saved="handleSaved"
      @deleted="handleDeleted"
      @close="dialogOpen = false"
    />

    <ConfirmDialog
      :open="deleteConfirmOpen"
      :title="t('common.delete')"
      :message="t('calendar.deleteConfirm', { title: deletingEvent?.title ?? '' })"
      :busy="deleteBusy"
      :error="deleteError"
      @confirm="confirmDeleteEvent"
      @cancel="deleteConfirmOpen = false"
    />
  </MailLayout>
</template>

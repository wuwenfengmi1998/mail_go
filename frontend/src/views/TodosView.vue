<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import FullCalendar from '@fullcalendar/vue3'
import type { CalendarOptions, EventClickInfo, EventInput } from '@fullcalendar/vue3'
import { getTodo, getTodos, updateTodo } from '@/api/calendar'
import type { TodoItem, TodoInput } from '@/api/types'
import PageHeader from '@/components/common/PageHeader.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import TodoFormDialog from '@/components/todos/TodoFormDialog.vue'
import { useThemeStore } from '@/stores/theme'
import {
  addDaysToDateString,
  fullCalendarLocale,
  fullCalendarLocales,
  fullCalendarPlugins,
  isDateOnlyString,
  parseLocalDate,
} from '@/utils/fullcalendar'

const { t, locale } = useI18n()
const theme = useThemeStore()

const calendarRef = ref<{ getApi: () => { refetchEvents: () => void } } | null>(null)
const allTodos = ref<TodoItem[]>([])
const showCompleted = ref(false)
const loadingTodos = ref(false)
const error = ref('')
const dialogOpen = ref(false)
const editingTodo = ref<TodoItem | null>(null)

const undatedTodos = computed(() =>
  allTodos.value
    .filter((todo) => !todo.due && !todo.start)
    .filter((todo) => showCompleted.value || !todo.completed),
)

function todoPayload(todo: TodoItem, completedOverride?: boolean): TodoInput {
  return {
    title: todo.title,
    description: todo.description,
    start: todo.start,
    due: todo.due,
    priority: todo.priority,
    completed: completedOverride ?? todo.completed,
    etag: todo.etag,
  }
}

function todoToEvent(todo: TodoItem): EventInput | null {
  if (todo.completed && !showCompleted.value) {
    return null
  }
  const startRaw = todo.start
  const dueRaw = todo.due
  if (!startRaw && !dueRaw) {
    return null
  }
  const startIsDate = Boolean(startRaw && isDateOnlyString(startRaw))
  const dueIsDate = Boolean(dueRaw && isDateOnlyString(dueRaw))
  let allDay = false
  let start: Date | string
  let end: Date | string

  if (startRaw && dueRaw && startIsDate && dueIsDate) {
    allDay = true
    const first = startRaw <= dueRaw ? startRaw : dueRaw
    const last = startRaw <= dueRaw ? dueRaw : startRaw
    start = first
    end = addDaysToDateString(last, 1)
  } else if ((!startRaw || !dueRaw) && (startIsDate || dueIsDate)) {
    const raw = (startRaw || dueRaw) as string
    allDay = true
    start = raw
    end = addDaysToDateString(raw, 1)
  } else {
    const parse = (raw: string): Date | null => {
      if (isDateOnlyString(raw)) {
        return parseLocalDate(raw)
      }
      const parsed = new Date(raw)
      return Number.isNaN(parsed.getTime()) ? null : parsed
    }
    const startDate = parse((startRaw || dueRaw) as string)
    const dueDate = parse((dueRaw || startRaw) as string)
    if (!startDate || !dueDate) {
      return null
    }
    let endDate = dueDate
    if (endDate.getTime() <= startDate.getTime()) {
      endDate = new Date(startDate.getTime() + 30 * 60 * 1000)
    }
    allDay = false
    start = startDate
    end = endDate
  }

  return {
    id: `todo-${todo.id}`,
    title: todo.title,
    start,
    end,
    allDay,
    editable: false,
    extendedProps: {
      todoId: todo.id,
      completed: todo.completed,
      priority: todo.priority,
    },
  }
}

async function fetchTodoEvents(): Promise<EventInput[]> {
  loadingTodos.value = true
  error.value = ''
  try {
    const response = await getTodos(true)
    allTodos.value = response.items
    const events: EventInput[] = []
    for (const todo of response.items) {
      const event = todoToEvent(todo)
      if (event) {
        events.push(event)
      }
    }
    return events
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('todos.loadFailed')
    return []
  } finally {
    loadingTodos.value = false
  }
}

function refreshTodos() {
  calendarRef.value?.getApi().refetchEvents()
}

watch(showCompleted, () => {
  refreshTodos()
})

function openCreate() {
  editingTodo.value = null
  dialogOpen.value = true
}

async function openEdit(todo: TodoItem) {
  error.value = ''
  try {
    editingTodo.value = await getTodo(todo.id)
    dialogOpen.value = true
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('todos.loadFailed')
  }
}

async function handleEventClick(info: EventClickInfo) {
  const todoId = Number(info.event.extendedProps.todoId)
  const todo = allTodos.value.find((item) => item.id === todoId)
  if (todo) {
    await openEdit(todo)
  }
}

async function toggleTodoById(todoId: number) {
  const todo = allTodos.value.find((item) => item.id === todoId)
  if (!todo) {
    return
  }
  error.value = ''
  try {
    await updateTodo(todo.id, todoPayload(todo, !todo.completed))
    refreshTodos()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('todos.toggleFailed')
  }
}

function handleSaved() {
  dialogOpen.value = false
  editingTodo.value = null
  refreshTodos()
}

function handleDeleted() {
  dialogOpen.value = false
  editingTodo.value = null
  refreshTodos()
}

function priorityLabel(priority: number): string {
  if (priority === 1) return t('todos.priorityHigh')
  if (priority === 5) return t('todos.priorityMedium')
  if (priority === 9) return t('todos.priorityLow')
  return ''
}

const calendarOptions = computed<CalendarOptions>(() => ({
  plugins: fullCalendarPlugins,
  locale: fullCalendarLocale(locale.value),
  locales: fullCalendarLocales,
  colorScheme: theme.effectiveMode,
  timeZone: 'local',
  initialView: 'listMonth',
  headerToolbar: {
    left: 'prev,next today',
    center: 'title',
    right: 'listWeek,listMonth,listYear,dayGridMonth',
  },
  buttons: {
    listWeek: { text: t('todos.views.week') },
    listMonth: { text: t('todos.views.month') },
    listYear: { text: t('todos.views.year') },
    dayGridMonth: { text: t('todos.views.grid') },
  },
  height: 'auto',
  editable: false,
  selectable: false,
  events: fetchTodoEvents,
  eventClick: handleEventClick,
}))
</script>

<template>
  <MailLayout>
    <section class="rounded-2xl bg-surface p-5 shadow-sm ring-1 ring-line sm:p-7">
      <PageHeader :title="t('todos.title')" :subtitle="t('todos.subtitle')">
        <template #actions>
          <span v-if="loadingTodos" class="text-xs text-content-3">{{ t('common.loading') }}</span>
          <label class="flex h-9 items-center gap-2 rounded-full border border-line px-3 text-sm text-content-2">
            <input v-model="showCompleted" type="checkbox" class="h-4 w-4 accent-[var(--app-primary)]" />
            {{ t('todos.showCompleted') }}
          </label>
          <button
            type="button"
            class="flex h-9 items-center rounded-full bg-primary px-4 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
            @click="openCreate"
          >
            + {{ t('todos.add') }}
          </button>
        </template>
      </PageHeader>

      <p v-if="error" class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
        {{ error }}
      </p>

      <div class="mt-5">
        <FullCalendar ref="calendarRef" class="pim-calendar" :options="calendarOptions">
          <template #eventContent="arg">
            <div class="flex min-w-0 items-center gap-2 py-0.5">
              <input
                type="checkbox"
                class="h-4 w-4 shrink-0 accent-[var(--app-primary)]"
                :checked="Boolean(arg.event.extendedProps.completed)"
                :aria-label="t('todos.toggleComplete')"
                @click.stop="toggleTodoById(Number(arg.event.extendedProps.todoId))"
              />
              <span
                class="truncate text-sm"
                :class="arg.event.extendedProps.completed ? 'text-content-3 line-through' : 'text-content-1'"
              >
                {{ arg.event.title }}
              </span>
              <span
                v-if="arg.event.extendedProps.priority === 1"
                class="shrink-0 rounded-full bg-red-500/10 px-1.5 py-0.5 text-[10px] text-red-500"
              >
                {{ t('todos.priorityHigh') }}
              </span>
            </div>
          </template>
        </FullCalendar>
      </div>

      <div v-if="undatedTodos.length" class="mt-6 border-t border-line pt-5">
        <h3 class="mb-3 text-sm font-semibold">{{ t('todos.undated') }}</h3>
        <ul class="space-y-1.5">
          <li
            v-for="todo in undatedTodos"
            :key="todo.id"
            class="flex items-center gap-2 rounded-lg px-2 py-2 transition-colors hover:bg-page"
          >
            <input
              type="checkbox"
              class="h-4 w-4 shrink-0 accent-[var(--app-primary)]"
              :checked="todo.completed"
              :aria-label="t('todos.toggleComplete')"
              @change="toggleTodoById(todo.id)"
            />
            <button
              type="button"
              class="min-w-0 flex-1 truncate text-left text-sm"
              :class="todo.completed ? 'text-content-3 line-through' : 'text-content-1'"
              @click="openEdit(todo)"
            >
              {{ todo.title }}
            </button>
            <span
              v-if="priorityLabel(todo.priority)"
              class="shrink-0 rounded-full bg-page px-2 py-0.5 text-[11px] text-content-3"
            >
              {{ priorityLabel(todo.priority) }}
            </span>
            <button
              type="button"
              class="shrink-0 rounded-full border border-line px-2.5 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
              @click="openEdit(todo)"
            >
              {{ t('common.edit') }}
            </button>
          </li>
        </ul>
      </div>
    </section>

    <TodoFormDialog
      :open="dialogOpen"
      :todo="editingTodo"
      @saved="handleSaved"
      @deleted="handleDeleted"
      @close="dialogOpen = false"
    />
  </MailLayout>
</template>

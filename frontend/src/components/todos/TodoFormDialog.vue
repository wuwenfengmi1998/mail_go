<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { createTodo, deleteTodo, updateTodo } from '@/api/calendar'
import type { TodoInput, TodoItem } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DateRangePicker from '@/components/calendar/DateRangePicker.vue'
import {
  combineLocalDate,
  isDateOnlyString,
  toDateInput,
  toTimeInput,
} from '@/utils/fullcalendar'

const props = defineProps<{
  open: boolean
  todo: TodoItem | null
}>()

const emit = defineEmits<{
  (event: 'saved'): void
  (event: 'deleted'): void
  (event: 'close'): void
}>()

const { t } = useI18n()
const saving = ref(false)
const error = ref('')
const deleteConfirmOpen = ref(false)
const deleting = ref(false)
const deleteError = ref('')

const form = reactive({
  title: '',
  description: '',
  startDate: '',
  endDate: '',
  startTime: '',
  endTime: '',
  priority: 0,
  completed: false,
  etag: '',
})

const priorityOptions = computed(() => {
  const options = [
    { value: 0, label: t('todos.priorityNone') },
    { value: 1, label: t('todos.priorityHigh') },
    { value: 5, label: t('todos.priorityMedium') },
    { value: 9, label: t('todos.priorityLow') },
  ]
  if (!options.some((item) => item.value === form.priority)) {
    options.push({ value: form.priority, label: `P${form.priority}` })
  }
  return options.sort((a, b) => a.value - b.value)
})

function splitTodoValue(raw: string): { date: string; time: string } {
  if (!raw) {
    return { date: '', time: '' }
  }
  if (isDateOnlyString(raw)) {
    return { date: raw, time: '' }
  }
  const date = new Date(raw)
  if (Number.isNaN(date.getTime())) {
    return { date: '', time: '' }
  }
  return { date: toDateInput(date), time: toTimeInput(date) }
}

function combineForSubmit(dateStr: string, timeStr: string): string {
  if (!dateStr) {
    return ''
  }
  if (!timeStr) {
    return dateStr
  }
  const value = combineLocalDate(dateStr, timeStr)
  return value ? value.toISOString() : ''
}

function resetForm(todo: TodoItem | null) {
  error.value = ''
  deleteConfirmOpen.value = false
  if (!todo) {
    Object.assign(form, {
      title: '',
      description: '',
      startDate: '',
      endDate: '',
      startTime: '',
      endTime: '',
      priority: 0,
      completed: false,
      etag: '',
    })
    return
  }
  const start = splitTodoValue(todo.start)
  const due = splitTodoValue(todo.due)
  let startDate = start.date || due.date
  let endDate = due.date || start.date
  if (startDate && endDate && endDate < startDate) {
    const tmp = startDate
    startDate = endDate
    endDate = tmp
  }
  Object.assign(form, {
    title: todo.title || '',
    description: todo.description || '',
    startDate,
    endDate,
    startTime: start.time,
    endTime: due.time,
    priority: todo.priority || 0,
    completed: Boolean(todo.completed),
    etag: todo.etag || '',
  })
}

watch(
  () => [props.open, props.todo] as const,
  ([open, todo]) => {
    if (open) {
      resetForm(todo)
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

function validateAndBuildDates(): { start: string; due: string } | null {
  if (!form.startDate) {
    return { start: '', due: '' }
  }
  const dateStart = form.startDate
  const dateEnd = form.endDate || form.startDate
  if (dateEnd < dateStart) {
    error.value = t('todos.errors.invalidRange')
    return null
  }
  const checkStart = combineLocalDate(dateStart, form.startTime || '00:00')
  const checkEnd = combineLocalDate(dateEnd, form.endTime || '23:59')
  if (!checkStart || !checkEnd) {
    error.value = t('todos.errors.invalidRange')
    return null
  }
  if (dateStart === dateEnd && form.startTime && form.endTime && form.endTime < form.startTime) {
    error.value = t('todos.errors.invalidRange')
    return null
  }
  if (checkEnd.getTime() < checkStart.getTime()) {
    error.value = t('todos.errors.invalidRange')
    return null
  }
  // 单日且未填写开始时间时，仅设置截止日期，符合待办常见用法
  const start =
    dateStart === dateEnd && !form.startTime ? '' : combineForSubmit(dateStart, form.startTime)
  const due = combineForSubmit(dateEnd, form.endTime)
  return { start, due }
}

async function submit() {
  error.value = ''
  if (!form.title.trim()) {
    error.value = t('todos.errors.titleRequired')
    return
  }
  const dates = validateAndBuildDates()
  if (!dates) {
    return
  }
  const payload: TodoInput = {
    title: form.title.trim(),
    description: form.description.trim(),
    start: dates.start,
    due: dates.due,
    priority: form.priority,
    completed: form.completed,
  }
  if (props.todo) {
    payload.etag = form.etag
  }
  saving.value = true
  try {
    if (props.todo) {
      await updateTodo(props.todo.id, payload)
    } else {
      await createTodo(payload)
    }
    emit('saved')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    saving.value = false
  }
}

async function confirmDelete() {
  if (!props.todo) {
    return
  }
  deleting.value = true
  deleteError.value = ''
  try {
    await deleteTodo(props.todo.id)
    deleteConfirmOpen.value = false
    emit('deleted')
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
        :aria-label="todo ? t('todos.editTitle') : t('todos.newTitle')"
        class="flex max-h-[92vh] w-full max-w-lg flex-col overflow-hidden rounded-2xl bg-surface shadow-xl"
      >
        <div class="flex items-center justify-between border-b border-line px-5 py-4">
          <h2 class="text-base font-semibold">
            {{ todo ? t('todos.editTitle') : t('todos.newTitle') }}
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

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.titleField') }} *</label>
            <input
              v-model="form.title"
              type="text"
              :placeholder="t('todos.placeholders.title')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
            />
          </div>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.dateRange') }}</label>
            <DateRangePicker
              :start-date="form.startDate"
              :end-date="form.endDate"
              :title="form.title || t('todos.newTitle')"
              clearable
              @update:start-date="form.startDate = $event"
              @update:end-date="form.endDate = $event"
              @clear="
                form.startTime = '';
                form.endTime = '';
              "
            />
            <p class="mt-1.5 text-xs text-content-3">{{ t('todos.dateHint') }}</p>
          </div>
          <div v-if="form.startDate" class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.startTime') }}</label>
              <input
                v-model="form.startTime"
                type="time"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.dueTime') }}</label>
              <input
                v-model="form.endTime"
                type="time"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
          </div>

          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.priority') }}</label>
              <select
                v-model.number="form.priority"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              >
                <option v-for="option in priorityOptions" :key="option.value" :value="option.value">
                  {{ option.label }}
                </option>
              </select>
            </div>
            <label class="flex items-end gap-2 pb-2.5 text-sm text-content-2">
              <input v-model="form.completed" type="checkbox" class="h-4 w-4 accent-[var(--app-primary)]" />
              {{ t('todos.completed') }}
            </label>
          </div>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.description') }}</label>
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
              v-if="todo"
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
    :message="t('todos.deleteConfirm', { title: todo?.title ?? '' })"
    :busy="deleting"
    :error="deleteError"
    @confirm="confirmDelete"
    @cancel="deleteConfirmOpen = false"
  />
</template>

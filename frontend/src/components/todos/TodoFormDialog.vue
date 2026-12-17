<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { createTodo, deleteTodo, updateTodo } from '@/api/calendar'
import type { TodoInput, TodoItem } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { isDateOnlyString, toDateTimeLocal } from '@/utils/fullcalendar'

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
  due: '',
  start: '',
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

function toInputValue(raw: string): string {
  if (!raw) {
    return ''
  }
  if (isDateOnlyString(raw)) {
    return `${raw}T00:00`
  }
  return toDateTimeLocal(raw)
}

function resetForm(todo: TodoItem | null) {
  error.value = ''
  deleteConfirmOpen.value = false
  if (!todo) {
    Object.assign(form, {
      title: '',
      description: '',
      due: '',
      start: '',
      priority: 0,
      completed: false,
      etag: '',
    })
    return
  }
  Object.assign(form, {
    title: todo.title || '',
    description: todo.description || '',
    due: toInputValue(todo.due),
    start: toInputValue(todo.start),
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

function inputDateTime(value: string): string {
  if (!value) {
    return ''
  }
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) {
    return ''
  }
  return date.toISOString()
}

async function submit() {
  error.value = ''
  if (!form.title.trim()) {
    error.value = t('todos.errors.titleRequired')
    return
  }
  const payload: TodoInput = {
    title: form.title.trim(),
    description: form.description.trim(),
    start: inputDateTime(form.start),
    due: inputDateTime(form.due),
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

          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.due') }}</label>
              <input
                v-model="form.due"
                type="datetime-local"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('todos.start') }}</label>
              <input
                v-model="form.start"
                type="datetime-local"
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

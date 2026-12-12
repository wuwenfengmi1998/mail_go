<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    open: boolean
    mode: 'create' | 'rename'
    initialName?: string
    busy?: boolean
    error?: string
  }>(),
  {
    initialName: '',
    busy: false,
    error: '',
  },
)

const emit = defineEmits<{
  submit: [name: string]
  cancel: []
}>()

const { t } = useI18n()

const SYSTEM_NAMES = new Set(['INBOX', 'SENT', 'DRAFTS', 'JUNK', 'TRASH'])
const CONTROL_CHARS = /[\u0000-\u001F\u007F]/

const name = ref('')
const localError = ref('')
const input = ref<HTMLInputElement | null>(null)

const title = computed(() =>
  props.mode === 'create' ? t('folders.createTitle') : t('folders.renameTitle'),
)
const confirmLabel = computed(() =>
  props.mode === 'create' ? t('common.create') : t('common.save'),
)

watch(
  () => props.open,
  async (open) => {
    if (!open) {
      return
    }
    name.value = props.initialName
    localError.value = ''
    await nextTick()
    input.value?.focus()
    input.value?.select()
  },
)

function validate(value: string): string {
  if (!value) {
    return t('folders.errors.nameRequired')
  }
  if (Array.from(value).length > 64) {
    return t('folders.errors.nameTooLong')
  }
  if (value.includes('/') || value === '.' || value === '..' || CONTROL_CHARS.test(value)) {
    return t('folders.errors.nameInvalid')
  }
  if (SYSTEM_NAMES.has(value.toUpperCase())) {
    return t('folders.errors.nameReserved')
  }
  return ''
}

function submit() {
  const value = name.value.trim()
  localError.value = validate(value)
  if (localError.value) {
    return
  }
  emit('submit', value)
}

function cancel() {
  if (props.busy) {
    return
  }
  emit('cancel')
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="cancel"
      @keydown.esc.prevent="cancel"
    >
      <form
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        class="w-full max-w-sm rounded-2xl bg-surface p-6 shadow-lg"
        @submit.prevent="submit"
      >
        <h2 class="text-base font-semibold">{{ title }}</h2>

        <label class="mt-4 block text-xs font-medium text-content-2" for="folder-name">
          {{ t('folders.name') }}
        </label>
        <input
          id="folder-name"
          ref="input"
          v-model="name"
          type="text"
          :placeholder="t('folders.namePlaceholder')"
          class="mt-1.5 h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
          :disabled="busy"
          maxlength="64"
        />

        <p
          v-if="localError || error"
          class="mt-3 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
        >
          {{ localError || error }}
        </p>

        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            :disabled="busy"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-60"
            @click="cancel"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            type="submit"
            :disabled="busy"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
          >
            {{ busy ? t('common.submitting') : confirmLabel }}
          </button>
        </div>
      </form>
    </div>
  </Teleport>
</template>

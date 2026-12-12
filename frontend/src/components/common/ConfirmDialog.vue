<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    message: string
    confirmLabel?: string
    cancelLabel?: string
    busy?: boolean
    error?: string
    danger?: boolean
  }>(),
  {
    confirmLabel: '',
    cancelLabel: '',
    busy: false,
    error: '',
    danger: true,
  },
)

const emit = defineEmits<{
  confirm: []
  cancel: []
}>()

const { t } = useI18n()

const resolvedConfirmLabel = computed(() => props.confirmLabel || t('common.confirm'))
const resolvedCancelLabel = computed(() => props.cancelLabel || t('common.cancel'))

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
    >
      <div role="dialog" aria-modal="true" :aria-label="title" class="w-full max-w-sm rounded-2xl bg-surface p-6 shadow-lg">
        <h2 class="text-base font-semibold">{{ title }}</h2>
        <p class="mt-2 text-sm text-content-2">{{ message }}</p>

        <p
          v-if="error"
          class="mt-3 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
        >
          {{ error }}
        </p>

        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            :disabled="busy"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-60"
            @click="cancel"
          >
            {{ resolvedCancelLabel }}
          </button>
          <button
            type="button"
            :disabled="busy"
            class="h-9 rounded-full px-5 text-sm font-medium text-white transition-colors disabled:cursor-not-allowed disabled:opacity-60"
            :class="danger ? 'bg-red-500 hover:bg-red-600' : 'bg-primary hover:bg-primary-hover'"
            @click="emit('confirm')"
          >
            {{ busy ? t('common.submitting') : resolvedConfirmLabel }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

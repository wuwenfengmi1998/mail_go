<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  page: number
  pageSize: number
  total: number
}>()

const emit = defineEmits<{
  (event: 'update:page', value: number): void
}>()

const { t } = useI18n()

const pages = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
const canPrev = computed(() => props.page > 1)
const canNext = computed(() => props.page < pages.value)
const pageInput = ref('')

function go(page: number) {
  if (page < 1 || page > pages.value || page === props.page) {
    return
  }
  emit('update:page', page)
}

function jumpToInputPage() {
  const value = pageInput.value.trim()
  pageInput.value = ''
  if (!/^\d+$/.test(value)) {
    return
  }
  const target = Math.min(pages.value, Math.max(1, Number(value)))
  go(target)
}
</script>

<template>
  <div class="mt-4 flex flex-wrap items-center justify-between gap-3 text-sm text-content-3">
    <span>{{ t('common.total', { total }) }}</span>
    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        :disabled="!canPrev"
        class="h-8 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="go(1)"
      >
        {{ t('common.first') }}
      </button>
      <button
        type="button"
        :disabled="!canPrev"
        class="h-8 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="go(page - 1)"
      >
        {{ t('common.prev') }}
      </button>
      <span class="text-xs">{{ t('common.pageInfo', { page, pages }) }}</span>
      <button
        type="button"
        :disabled="!canNext"
        class="h-8 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="go(page + 1)"
      >
        {{ t('common.next') }}
      </button>
      <button
        type="button"
        :disabled="!canNext"
        class="h-8 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="go(pages)"
      >
        {{ t('common.last') }}
      </button>
      <label class="flex items-center gap-1.5 text-xs">
        <span>{{ t('common.jumpToPage') }}</span>
        <input
          v-model="pageInput"
          type="text"
          inputmode="numeric"
          autocomplete="off"
          maxlength="9"
          :disabled="pages <= 1"
          :placeholder="String(page)"
          :aria-label="t('common.jumpToPage')"
          class="h-8 w-14 rounded-lg border border-line bg-surface px-2 text-center text-xs text-content-2 outline-none transition-colors focus:border-primary disabled:cursor-not-allowed disabled:opacity-50"
          @keydown.enter.prevent="jumpToInputPage"
        />
      </label>
    </div>
  </div>
</template>

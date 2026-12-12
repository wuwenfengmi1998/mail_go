<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import FolderIcon from '@/components/mail/FolderIcon.vue'
import type { Folder } from '@/api/types'
import { folderLabel } from '@/utils/format'

defineProps<{
  open: boolean
  folders: Folder[]
  busy?: boolean
  error?: string
}>()

const emit = defineEmits<{
  select: [folder: string]
  close: []
}>()

const { t } = useI18n()
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="!busy && emit('close')"
    >
      <div role="dialog" aria-modal="true" :aria-label="t('mail.list.moveTitle')" class="w-full max-w-sm rounded-2xl bg-surface p-5 shadow-lg">
        <div class="flex items-center justify-between gap-3">
          <h2 class="text-base font-semibold">{{ t('mail.list.moveTitle') }}</h2>
          <button
            type="button"
            class="grid h-8 w-8 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary disabled:cursor-not-allowed disabled:opacity-60"
            :disabled="busy"
            :aria-label="t('common.close')"
            @click="emit('close')"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
              <line x1="18" y1="6" x2="6" y2="18" />
              <line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>

        <p
          v-if="error"
          class="mt-3 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
        >
          {{ error }}
        </p>

        <div v-if="folders.length" class="mt-4 max-h-72 divide-y divide-line/70 overflow-y-auto">
          <button
            v-for="folder in folders"
            :key="folder.name"
            type="button"
            class="flex w-full items-center gap-2.5 rounded-lg px-2 py-2.5 text-left text-sm transition-colors hover:bg-page disabled:cursor-not-allowed disabled:opacity-60"
            :disabled="busy"
            @click="emit('select', folder.name)"
          >
            <FolderIcon
              :name="folder.name"
              :special-use="folder.special_use"
              class="h-4.5 w-4.5 shrink-0 text-content-3"
            />
            <span class="min-w-0 flex-1 truncate">{{ folderLabel(t, folder.name) }}</span>
            <span v-if="folder.total" class="shrink-0 text-xs text-content-3">{{ folder.total }}</span>
          </button>
        </div>
        <p v-else class="mt-4 rounded-lg bg-page px-3 py-4 text-center text-xs text-content-3">
          {{ t('mail.list.moveEmpty') }}
        </p>
      </div>
    </div>
  </Teleport>
</template>

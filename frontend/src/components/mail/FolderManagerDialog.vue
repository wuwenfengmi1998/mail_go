<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import FolderIcon from '@/components/mail/FolderIcon.vue'
import type { Folder } from '@/api/types'

defineProps<{
  open: boolean
  folders: Folder[]
}>()

const emit = defineEmits<{
  close: []
  create: []
  rename: [folder: Folder]
  remove: [folder: Folder]
}>()

const { t } = useI18n()
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[60] flex items-center justify-center bg-black/60 p-4"
      @click.self="emit('close')"
    >
      <div role="dialog" aria-modal="true" :aria-label="t('folders.manage')" class="w-full max-w-sm rounded-2xl bg-surface p-5 shadow-lg">
        <div class="flex items-center justify-between gap-3">
          <h2 class="text-base font-semibold">{{ t('folders.manage') }}</h2>
          <button
            type="button"
            class="grid h-8 w-8 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary"
            :aria-label="t('common.close')"
            @click="emit('close')"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
              <line x1="18" y1="6" x2="6" y2="18" />
              <line x1="6" y1="6" x2="18" y2="18" />
            </svg>
          </button>
        </div>

        <div v-if="folders.length" class="mt-4 max-h-72 divide-y divide-line/70 overflow-y-auto">
          <div
            v-for="folder in folders"
            :key="folder.name"
            class="flex items-center gap-2 py-2"
          >
            <FolderIcon :name="folder.name" :special-use="folder.special_use" class="h-4.5 w-4.5 shrink-0 text-content-3" />
            <span class="min-w-0 flex-1 truncate text-sm">{{ folder.name }}</span>
            <button
              type="button"
              class="grid h-8 w-8 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary"
              :title="t('folders.rename')"
              :aria-label="t('folders.rename')"
              @click="emit('rename', folder)"
            >
              <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
                <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
              </svg>
            </button>
            <button
              type="button"
              class="grid h-8 w-8 place-items-center rounded-full text-content-3 transition-colors hover:bg-red-500/10 hover:text-red-500"
              :title="t('folders.delete')"
              :aria-label="t('folders.delete')"
              @click="emit('remove', folder)"
            >
              <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <polyline points="3 6 5 6 21 6" />
                <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
              </svg>
            </button>
          </div>
        </div>
        <p v-else class="mt-4 rounded-lg bg-page px-3 py-4 text-center text-xs text-content-3">
          {{ t('folders.customEmpty') }}
        </p>

        <button
          type="button"
          class="mt-5 flex h-10 w-full items-center justify-center gap-2 rounded-full bg-primary text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
          @click="emit('create')"
        >
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <line x1="12" y1="5" x2="12" y2="19" />
            <line x1="5" y1="12" x2="19" y2="12" />
          </svg>
          {{ t('folders.create') }}
        </button>
      </div>
    </div>
  </Teleport>
</template>

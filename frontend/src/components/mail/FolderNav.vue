<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { useFoldersStore } from '@/stores/folders'
import { folderLabel } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    activeName?: string
    mobile?: boolean
  }>(),
  { activeName: '', mobile: false },
)

const { t } = useI18n()
const folders = useFoldersStore()

const items = computed(() => folders.folders)

function isActive(name: string): boolean {
  return props.activeName.toLowerCase() === name.toLowerCase()
}

function iconFor(name: string, specialUse: string): string {
  const upper = name.toUpperCase()
  if (specialUse === 'Sent' || upper === 'SENT') return 'sent'
  if (specialUse === 'Drafts' || upper === 'DRAFTS') return 'drafts'
  if (specialUse === 'Trash' || upper === 'TRASH') return 'trash'
  if (upper === 'INBOX') return 'inbox'
  return 'folder'
}
</script>

<template>
  <nav :class="mobile ? 'flex w-full items-center gap-1 overflow-x-auto' : 'flex flex-col gap-0.5'">
    <RouterLink
      v-for="folder in items"
      :key="folder.name"
      :to="{ name: 'folder', params: { name: folder.name } }"
      class="group relative flex items-center gap-2.5 rounded-lg text-sm transition-colors"
      :class="[
        mobile
          ? 'min-w-16 flex-1 flex-col justify-center gap-0.5 px-1 py-1.5 text-[10px]'
          : 'px-3 py-2',
        isActive(folder.name)
          ? 'bg-primary/10 font-medium text-primary'
          : 'text-content-2 hover:bg-page hover:text-primary',
      ]"
    >
      <span class="relative">
        <svg
          v-if="iconFor(folder.name, folder.special_use) === 'inbox'"
          :class="mobile ? 'h-5 w-5' : 'h-4.5 w-4.5'"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <polyline points="22 12 16 12 14 15 10 15 8 12 2 12" />
          <path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z" />
        </svg>
        <svg
          v-else-if="iconFor(folder.name, folder.special_use) === 'sent'"
          :class="mobile ? 'h-5 w-5' : 'h-4.5 w-4.5'"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <line x1="22" y1="2" x2="11" y2="13" />
          <polygon points="22 2 15 22 11 13 2 9 22 2" />
        </svg>
        <svg
          v-else-if="iconFor(folder.name, folder.special_use) === 'drafts'"
          :class="mobile ? 'h-5 w-5' : 'h-4.5 w-4.5'"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
          <polyline points="14 2 14 8 20 8" />
          <line x1="16" y1="13" x2="8" y2="13" />
          <line x1="16" y1="17" x2="8" y2="17" />
        </svg>
        <svg
          v-else-if="iconFor(folder.name, folder.special_use) === 'trash'"
          :class="mobile ? 'h-5 w-5' : 'h-4.5 w-4.5'"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <polyline points="3 6 5 6 21 6" />
          <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
        </svg>
        <svg
          v-else
          :class="mobile ? 'h-5 w-5' : 'h-4.5 w-4.5'"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.8"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
        </svg>
        <span
          v-if="folder.name === 'INBOX' && folder.unseen"
          class="absolute -right-3 -top-2 min-w-4 rounded-full bg-red-500 px-1 text-center text-[10px] font-semibold leading-4 text-white"
        >
          {{ folder.unseen > 99 ? '99+' : folder.unseen }}
        </span>
      </span>
      <span class="truncate">{{ folderLabel(t, folder.name) }}</span>
      <span
        v-if="!mobile && folder.name !== 'INBOX' && folder.total"
        class="ml-auto text-xs text-content-3"
      >
        {{ folder.total }}
      </span>
    </RouterLink>
  </nav>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import type { Folder } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import FolderDialog from '@/components/mail/FolderDialog.vue'
import FolderIcon from '@/components/mail/FolderIcon.vue'
import FolderManagerDialog from '@/components/mail/FolderManagerDialog.vue'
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
const route = useRoute()
const router = useRouter()
const folders = useFoldersStore()

const items = computed(() => folders.folders)

function isSystemFolder(folder: Folder): boolean {
  return folder.special_use !== '' || folder.name.toUpperCase() === 'INBOX'
}

const customFolders = computed(() => items.value.filter((folder) => !isSystemFolder(folder)))

function isActive(name: string): boolean {
  return props.activeName.toLowerCase() === name.toLowerCase()
}

// ---------- 桌面端行内菜单 ----------
const menuName = ref('')

function toggleMenu(name: string) {
  menuName.value = menuName.value === name ? '' : name
}

function closeMenu() {
  menuName.value = ''
}

// ---------- 移动端管理面板 ----------
const managerOpen = ref(false)

// ---------- 新建 / 重命名 ----------
interface NameDialogState {
  open: boolean
  mode: 'create' | 'rename'
  oldName: string
  initialName: string
}

const nameDialog = ref<NameDialogState>({
  open: false,
  mode: 'create',
  oldName: '',
  initialName: '',
})
const nameBusy = ref(false)
const nameError = ref('')

function openCreate() {
  closeMenu()
  managerOpen.value = false
  nameDialog.value = { open: true, mode: 'create', oldName: '', initialName: '' }
  nameError.value = ''
}

function openRename(folder: Folder) {
  closeMenu()
  managerOpen.value = false
  nameDialog.value = {
    open: true,
    mode: 'rename',
    oldName: folder.name,
    initialName: folder.name,
  }
  nameError.value = ''
}

async function syncRouteAfterRename(oldName: string, newName: string) {
  if (String(route.params.name ?? '') !== oldName) {
    return
  }
  if (route.name !== 'folder' && route.name !== 'mail') {
    return
  }
  await router.replace({
    name: route.name,
    params: { ...route.params, name: newName },
    query: route.query,
  })
}

async function submitName(name: string) {
  nameBusy.value = true
  nameError.value = ''
  try {
    if (nameDialog.value.mode === 'create') {
      await folders.create(name)
    } else {
      const oldName = nameDialog.value.oldName
      await folders.rename(oldName, name)
      await syncRouteAfterRename(oldName, name)
    }
    nameDialog.value.open = false
  } catch (err) {
    nameError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    nameBusy.value = false
  }
}

// ---------- 删除 ----------
const deleteDialog = ref<{ open: boolean; name: string }>({ open: false, name: '' })
const deleteBusy = ref(false)
const deleteError = ref('')

function openDelete(folder: Folder) {
  closeMenu()
  managerOpen.value = false
  deleteDialog.value = { open: true, name: folder.name }
  deleteError.value = ''
}

async function confirmDelete() {
  deleteBusy.value = true
  deleteError.value = ''
  try {
    const name = deleteDialog.value.name
    await folders.remove(name)
    deleteDialog.value.open = false
    if (
      String(route.params.name ?? '') === name &&
      (route.name === 'folder' || route.name === 'mail')
    ) {
      await router.replace({ name: 'folder', params: { name: 'INBOX' } })
    }
  } catch (err) {
    deleteError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    deleteBusy.value = false
  }
}
</script>

<template>
  <nav v-if="mobile" class="flex w-full items-center gap-1 overflow-x-auto">
    <RouterLink
      v-for="folder in items"
      :key="folder.name"
      :to="{ name: 'folder', params: { name: folder.name } }"
      class="group relative flex min-w-16 flex-1 flex-col items-center justify-center gap-0.5 rounded-lg px-1 py-1.5 text-[10px] transition-colors"
      :class="
        isActive(folder.name)
          ? 'bg-primary/10 font-medium text-primary'
          : 'text-content-2 hover:bg-page hover:text-primary'
      "
    >
      <span class="relative">
        <FolderIcon :name="folder.name" :special-use="folder.special_use" class="h-5 w-5" />
        <span
          v-if="folder.name === 'INBOX' && folder.unseen"
          class="absolute -right-3 -top-2 min-w-4 rounded-full bg-red-500 px-1 text-center text-[10px] font-semibold leading-4 text-white"
        >
          {{ folder.unseen > 99 ? '99+' : folder.unseen }}
        </span>
      </span>
      <span class="max-w-full truncate">{{ folderLabel(t, folder.name) }}</span>
    </RouterLink>
    <button
      type="button"
      class="flex min-w-16 flex-1 flex-col items-center justify-center gap-0.5 rounded-lg px-1 py-1.5 text-[10px] text-content-3 transition-colors hover:bg-page hover:text-primary"
      :aria-label="t('folders.manage')"
      @click="managerOpen = true"
    >
      <svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
        <line x1="12" y1="11" x2="12" y2="17" />
        <line x1="9" y1="14" x2="15" y2="14" />
      </svg>
      <span class="max-w-full truncate">{{ t('folders.manageShort') }}</span>
    </button>
  </nav>

  <nav v-else class="flex flex-col gap-0.5">
    <div class="mb-0.5 flex items-center justify-between px-2 py-0.5">
      <span class="text-[11px] font-semibold uppercase tracking-wider text-content-3">
        {{ t('folders.title') }}
      </span>
      <button
        type="button"
        class="grid h-6 w-6 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary"
        :title="t('folders.create')"
        :aria-label="t('folders.create')"
        @click="openCreate"
      >
        <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <line x1="12" y1="5" x2="12" y2="19" />
          <line x1="5" y1="12" x2="19" y2="12" />
        </svg>
      </button>
    </div>

    <div v-for="folder in items" :key="folder.name" class="group relative">
      <RouterLink
        :to="{ name: 'folder', params: { name: folder.name } }"
        class="relative flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm transition-colors"
        :class="[
          !isSystemFolder(folder) ? 'pr-9' : '',
          isActive(folder.name)
            ? 'bg-primary/10 font-medium text-primary'
            : 'text-content-2 hover:bg-page hover:text-primary',
        ]"
      >
        <span class="relative">
          <FolderIcon :name="folder.name" :special-use="folder.special_use" class="h-4.5 w-4.5" />
          <span
            v-if="folder.name === 'INBOX' && folder.unseen"
            class="absolute -right-3 -top-2 min-w-4 rounded-full bg-red-500 px-1 text-center text-[10px] font-semibold leading-4 text-white"
          >
            {{ folder.unseen > 99 ? '99+' : folder.unseen }}
          </span>
        </span>
        <span class="truncate">{{ folderLabel(t, folder.name) }}</span>
        <span
          v-if="folder.name !== 'INBOX' && folder.total"
          class="ml-auto text-xs text-content-3"
        >
          {{ folder.total }}
        </span>
      </RouterLink>

      <template v-if="!isSystemFolder(folder)">
        <button
          type="button"
          class="absolute right-1.5 top-1/2 z-10 grid h-6 w-6 -translate-y-1/2 place-items-center rounded-full text-content-3 opacity-0 transition-all hover:bg-page hover:text-primary focus-visible:opacity-100 group-focus-within:opacity-100 group-hover:opacity-100"
          :aria-label="t('folders.manage')"
          @click.stop.prevent="toggleMenu(folder.name)"
        >
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="currentColor">
            <circle cx="5" cy="12" r="1.6" />
            <circle cx="12" cy="12" r="1.6" />
            <circle cx="19" cy="12" r="1.6" />
          </svg>
        </button>

        <template v-if="menuName === folder.name">
          <div class="fixed inset-0 z-10" @click="closeMenu" />
          <div class="absolute right-0 top-full z-20 mt-1 w-28 overflow-hidden rounded-lg border border-line bg-surface p-1 shadow-lg">
            <button
              type="button"
              class="flex w-full items-center rounded-md px-2.5 py-1.5 text-left text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
              @click="openRename(folder)"
            >
              {{ t('folders.rename') }}
            </button>
            <button
              type="button"
              class="flex w-full items-center rounded-md px-2.5 py-1.5 text-left text-sm text-content-2 transition-colors hover:bg-red-500/10 hover:text-red-500"
              @click="openDelete(folder)"
            >
              {{ t('folders.delete') }}
            </button>
          </div>
        </template>
      </template>
    </div>
  </nav>

  <FolderDialog
    :open="nameDialog.open"
    :mode="nameDialog.mode"
    :initial-name="nameDialog.initialName"
    :busy="nameBusy"
    :error="nameError"
    @submit="submitName"
    @cancel="nameDialog.open = false"
  />

  <ConfirmDialog
    :open="deleteDialog.open"
    :title="t('folders.deleteTitle')"
    :message="t('folders.deleteConfirm', { name: deleteDialog.name })"
    :busy="deleteBusy"
    :error="deleteError"
    @confirm="confirmDelete"
    @cancel="deleteDialog.open = false"
  />

  <FolderManagerDialog
    v-if="mobile"
    :open="managerOpen"
    :folders="customFolders"
    @close="managerOpen = false"
    @create="openCreate"
    @rename="openRename"
    @remove="openDelete"
  />
</template>

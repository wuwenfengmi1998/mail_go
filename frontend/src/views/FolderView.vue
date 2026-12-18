<script setup lang="ts">
import { computed, onUnmounted, ref, watch, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import {
  deleteMessage,
  emptyFolder,
  getMessages,
  moveMessages,
  restoreMessage,
  searchMessages,
} from '@/api/mail'
import type { MessageSummary, Paginated } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import HighlightText from '@/components/common/HighlightText.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import FolderPickerDialog from '@/components/mail/FolderPickerDialog.vue'
import { useListScrollRestore } from '@/composables/useListScrollRestore'
import { useFoldersStore } from '@/stores/folders'
import { useLiveStore } from '@/stores/live'
import { mailSelectionKey, useMailSelectionStore } from '@/stores/mailSelection'
import { useSiteStore } from '@/stores/site'
import { folderLabel, formatShortDate } from '@/utils/format'
import { isIncompleteSearchInput } from '@/utils/searchSyntax'

const PAGE_SIZE = 20

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const site = useSiteStore()
const folders = useFoldersStore()
const live = useLiveStore()
const selection = useMailSelectionStore()

const messages = ref<MessageSummary[]>([])
const total = ref(0)
const loading = ref(false)
const loadedKey = ref('')
const error = ref('')
const filterInput = ref('')
const busy = ref(false)
const selectAllInput = ref<HTMLInputElement | null>(null)

const folderName = computed(() => String(route.params.name ?? 'INBOX'))
const page = computed(() => {
  const value = Number(route.query.page)
  return Number.isFinite(value) && value > 0 ? value : 1
})
const queryText = computed(() => {
  const value = route.query.q
  return typeof value === 'string' ? value.trim() : ''
})
const terms = ref<string[]>([])
const selectionKey = computed(() =>
  mailSelectionKey(folderName.value, queryText.value, page.value),
)
const listReady = computed(() => !loading.value && loadedKey.value === selectionKey.value)
const { saveNow: saveScrollPosition } = useListScrollRestore(selectionKey, listReady)
const selected = computed(() => new Set(selection.ids(selectionKey.value)))
const isTrash = computed(() => folderName.value.toLowerCase() === 'trash')
const isJunk = computed(() => folderName.value.toLowerCase() === 'junk')
const isRestorable = computed(() => isTrash.value || isJunk.value)
const canEmpty = computed(() => isTrash.value || isJunk.value)
const isSentLike = computed(() => {
  const name = folderName.value.toLowerCase()
  return name === 'sent' || name === 'drafts'
})
const title = computed(() => folderLabel(t, folderName.value))
const moveTargets = computed(() => {
  const current = folderName.value.toLowerCase()
  return folders.folders.filter((folder) => folder.name.toLowerCase() !== current)
})

const allSelected = computed(
  () => messages.value.length > 0 && messages.value.every((message) => selected.value.has(message.id)),
)
const selectedCount = computed(() => selected.value.size)
const partiallySelected = computed(() => selectedCount.value > 0 && !allSelected.value)

watchEffect(() => {
  if (selectAllInput.value) {
    selectAllInput.value.indeterminate = partiallySelected.value
  }
})

interface DialogState {
  open: boolean
  type: 'batch' | 'empty' | 'row'
  targetId: number
  title: string
  message: string
}

const dialog = ref<DialogState>({
  open: false,
  type: 'batch',
  targetId: 0,
  title: '',
  message: '',
})

const moveDialogOpen = ref(false)
const moveTargetIds = ref<number[]>([])
const moveBusy = ref(false)
const moveError = ref('')

let loadRequest = 0
let liveTimer: ReturnType<typeof setTimeout> | undefined
let filterTimer: ReturnType<typeof setTimeout> | undefined

// silent 用于 SSE 触发的后台刷新：不显示骨架屏。
async function load(silent = false) {
  const request = ++loadRequest
  const requestKey = selectionKey.value
  if (!silent) {
    loading.value = true
    terms.value = []
  }
  try {
    const keyword = queryText.value
    let response: Paginated<MessageSummary>
    let nextTerms: string[] = []
    if (keyword) {
      const searchResponse = await searchMessages({
        q: keyword,
        folder: folderName.value,
        page: page.value,
        pageSize: PAGE_SIZE,
      })
      response = searchResponse
      nextTerms = searchResponse.terms ?? []
    } else {
      response = await getMessages(folderName.value, page.value, PAGE_SIZE)
    }
    if (request !== loadRequest) {
      return
    }
    messages.value = response.items
    total.value = response.total
    terms.value = nextTerms
    error.value = ''
    loadedKey.value = requestKey
    selection.prune(
      selectionKey.value,
      response.items.map((message) => message.id),
    )
  } catch (err) {
    if (request === loadRequest && !silent) {
      error.value = err instanceof Error ? err.message : t('common.network')
    }
  } finally {
    if (request === loadRequest) {
      loading.value = false
    }
  }
}

watch(
  () => [folderName.value, queryText.value, page.value],
  () => {
    void load()
  },
  { immediate: true },
)

watch(
  [() => route.params.name, () => route.query.q],
  ([name, value], previous) => {
    const previousName = previous?.[0]
    if (previousName !== undefined && name !== previousName && filterTimer) {
      clearTimeout(filterTimer)
      filterTimer = undefined
    }
    if (filterTimer) {
      return
    }
    filterInput.value = typeof value === 'string' ? value : ''
  },
  { immediate: true },
)

// SSE 事件到达后静默刷新当前列表；防抖合并短时间内的多条事件。
watch(
  () => live.revision,
  () => {
    if (liveTimer) {
      clearTimeout(liveTimer)
    }
    liveTimer = setTimeout(() => {
      liveTimer = undefined
      void load(true)
    }, 200)
  },
)

onUnmounted(() => {
  if (liveTimer) {
    clearTimeout(liveTimer)
  }
  if (filterTimer) {
    clearTimeout(filterTimer)
  }
})

function applyFilter() {
  if (filterTimer) {
    clearTimeout(filterTimer)
    filterTimer = undefined
  }
  const value = filterInput.value.trim()
  if (value === queryText.value && route.query.page === undefined) {
    return
  }
  const query = { ...route.query }
  if (value) {
    query.q = value
  } else {
    delete query.q
  }
  delete query.page
  void router.replace({ query })
}

function onFilterInput() {
  if (filterTimer) {
    clearTimeout(filterTimer)
    filterTimer = undefined
  }
  if (isIncompleteSearchInput(filterInput.value)) {
    return
  }
  filterTimer = setTimeout(() => {
    filterTimer = undefined
    if (isIncompleteSearchInput(filterInput.value)) {
      return
    }
    applyFilter()
  }, 300)
}

function toggleSelectAll() {
  if (allSelected.value) {
    selection.clear(selectionKey.value)
    return
  }
  selection.add(
    selectionKey.value,
    messages.value.map((message) => message.id),
  )
}

function toggleSelected(id: number) {
  selection.toggle(selectionKey.value, id)
}

function clearSelection() {
  selection.clear(selectionKey.value)
}

function goPage(value: number) {
  void router.push({ query: { ...route.query, page: String(value) } })
}

function openMail(message: MessageSummary) {
  saveScrollPosition()
  void router.push({
    name: 'mail',
    params: { name: folderName.value, id: message.id },
    state: { returnTo: route.fullPath },
  })
}

function openBatchDelete() {
  if (!selected.value.size) return
  dialog.value = {
    open: true,
    type: 'batch',
    targetId: 0,
    title: t('mail.list.delete'),
    message: t('mail.list.batchDeleteConfirm', { count: selected.value.size }),
  }
}

function openEmptyFolder() {
  dialog.value = {
    open: true,
    type: 'empty',
    targetId: 0,
    title: t('mail.list.emptyTrash'),
    message: isTrash.value
      ? t('mail.list.emptyTrashConfirm')
      : t('mail.list.emptyFolderConfirm', { name: title.value }),
  }
}

function openRowDelete(message: MessageSummary) {
  dialog.value = {
    open: true,
    type: 'row',
    targetId: message.id,
    title: isTrash.value ? t('mail.list.permanentDelete') : t('mail.list.delete'),
    message: isTrash.value
      ? t('mail.list.permanentDeleteConfirm')
      : t('mail.list.deleteConfirm'),
  }
}

function openMoveDialog(ids: number[]) {
  if (!ids.length) {
    return
  }
  moveTargetIds.value = ids
  moveError.value = ''
  moveDialogOpen.value = true
}

async function moveTo(target: string, ids: number[]) {
  if (!ids.length) {
    return
  }
  moveBusy.value = true
  moveError.value = ''
  try {
    await moveMessages(ids, target)
    selection.removeFromAll(ids)
    moveDialogOpen.value = false
    await load()
    await folders.load(true)
  } catch (err) {
    const message = err instanceof Error ? err.message : t('common.network')
    if (moveDialogOpen.value) {
      moveError.value = message
    } else {
      error.value = message
    }
  } finally {
    moveBusy.value = false
  }
}

function confirmMove(target: string) {
  void moveTo(target, moveTargetIds.value)
}

function markSelectedSpam() {
  if (!selected.value.size) {
    return
  }
  void moveTo('Junk', Array.from(selected.value))
}

async function confirmDialog() {
  busy.value = true
  error.value = ''
  try {
    if (dialog.value.type === 'batch') {
      const ids = Array.from(selected.value)
      for (const id of ids) {
        await deleteMessage(id)
      }
      selection.removeFromAll(ids)
    } else if (dialog.value.type === 'empty') {
      await emptyFolder(folderName.value)
      selection.clear(selectionKey.value)
    } else if (dialog.value.type === 'row') {
      await deleteMessage(dialog.value.targetId)
      selection.removeFromAll([dialog.value.targetId])
    }
    dialog.value.open = false
    await load()
    await folders.load(true)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

async function restoreRow(message: MessageSummary) {
  busy.value = true
  try {
    await restoreMessage(message.id)
    selection.removeFromAll([message.id])
    await load()
    await folders.load(true)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    busy.value = false
  }
}

function displayName(message: MessageSummary): string {
  return isSentLike.value ? message.to_name || message.to_email : message.from_name || message.from_email
}

function displayAddress(message: MessageSummary): string {
  return isSentLike.value ? message.to_email : message.from_email
}
</script>

<template>
  <MailLayout>
    <section class="flex min-h-[calc(100vh-9.5rem)] flex-col overflow-hidden rounded-2xl bg-surface shadow-sm ring-1 ring-line">
      <header class="relative z-10 flex shrink-0 flex-wrap items-center gap-2 border-b border-line px-4 py-3 sm:px-5">
        <h1 class="mr-auto text-base font-semibold">{{ title }}</h1>
        <SearchInput
          v-model="filterInput"
          size="sm"
          class="w-40 sm:w-56"
          :placeholder="t('mail.search.inFolderPlaceholder', { name: title })"
          @input="onFilterInput"
          @submit="applyFilter"
        />
        <RouterLink
          v-if="queryText"
          :to="{ name: 'search', query: { q: queryText } }"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-primary transition-colors hover:border-primary"
        >
          {{ t('mail.search.searchAll') }}
        </RouterLink>
        <button
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
          @click="load()"
        >
          <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <polyline points="23 4 23 10 17 10" />
            <path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" />
          </svg>
          {{ t('common.refresh') }}
        </button>
      </header>

      <div class="relative z-10 flex shrink-0 flex-wrap items-center gap-3 border-b border-line px-4 py-2.5 text-sm sm:px-5">
        <label class="-mx-2 flex h-11 cursor-pointer select-none items-center gap-2 rounded-xl px-2 text-xs text-content-2 transition-colors hover:bg-page">
          <input
            ref="selectAllInput"
            type="checkbox"
            :checked="allSelected"
            class="h-5 w-5 shrink-0 cursor-pointer accent-[var(--app-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40 focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
            @change="toggleSelectAll"
          />
          {{ t('mail.list.selectAll') }}
        </label>
        <button
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500 disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="!selectedCount || loading"
          @click="openBatchDelete"
        >
          {{ isTrash ? t('mail.list.permanentDelete') : t('mail.list.delete') }}
        </button>
        <button
          v-if="!isJunk"
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="!selectedCount || moveBusy || loading"
          @click="markSelectedSpam"
        >
          {{ t('mail.list.markSpam') }}
        </button>
        <button
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="!selectedCount || moveBusy || loading"
          @click="openMoveDialog(Array.from(selected))"
        >
          {{ t('mail.list.move') }}
        </button>
        <button
          v-if="canEmpty"
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500"
          @click="openEmptyFolder"
        >
          {{ t('mail.list.emptyTrash') }}
        </button>
        <div v-if="selectedCount" class="flex items-center gap-1.5 text-xs">
          <span class="rounded-full bg-primary/10 px-2.5 py-1 font-medium text-primary">
            {{ t('mail.list.selectedCount', { count: selectedCount }) }}
          </span>
          <button
            type="button"
            class="flex h-8 items-center rounded-full px-2 text-content-3 transition-colors hover:bg-page hover:text-primary"
            @click="clearSelection"
          >
            {{ t('mail.list.clearSelection') }}
          </button>
        </div>
        <span class="ml-auto text-xs text-content-3">
          {{
            queryText
              ? t('mail.search.resultCount', { count: total })
              : t('folders.count', { count: total })
          }}
        </span>
      </div>

      <p
        v-if="error"
        class="m-3 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
      >
        {{ error }}
      </p>

      <div v-if="loading" class="flex-1">
        <div v-for="index in 6" :key="index" class="flex items-center gap-3 border-b border-line/70 px-5 py-4">
          <span class="h-9 w-9 animate-pulse rounded-full bg-line" />
          <span class="h-3 w-32 animate-pulse rounded bg-line" />
          <span class="h-3 flex-1 animate-pulse rounded bg-line/70" />
        </div>
      </div>

      <EmptyState
        v-else-if="!messages.length"
        class="min-h-0 flex-1"
        :icon="queryText ? '🔍' : isTrash ? '🗑' : isJunk ? '🚫' : '📭'"
        :text="queryText ? t('mail.search.noResults') : t('folders.noMessages')"
      />

      <ul v-else class="flex-1 divide-y divide-line/70">
        <li
          v-for="message in messages"
          :key="message.id"
          class="group flex cursor-pointer items-center gap-3 px-4 py-3 transition-colors hover:bg-page sm:px-5"
          :class="selected.has(message.id) ? 'bg-primary/5' : ''"
          @click="openMail(message)"
        >
          <label
            class="-mx-3 flex h-11 w-11 shrink-0 cursor-pointer items-center justify-center rounded-xl transition-colors hover:bg-primary/10 active:bg-primary/15"
            :class="selected.has(message.id) ? 'bg-primary/10' : ''"
            @click.stop
          >
            <input
              type="checkbox"
              :checked="selected.has(message.id)"
              class="h-5 w-5 cursor-pointer accent-[var(--app-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40 focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
              :aria-label="
                t('mail.list.selectMessage', {
                  name: displayName(message),
                  subject: message.subject || t('mail.list.noSubject'),
                })
              "
              @change="toggleSelected(message.id)"
            />
          </label>
          <UserAvatar :name="displayAddress(message)" size-class="h-9 w-9 text-xs" />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <span
                v-if="!message.is_read"
                class="h-1.5 w-1.5 shrink-0 rounded-full bg-primary"
              />
              <span
                class="truncate text-sm"
                :class="message.is_read ? 'text-content-2' : 'font-semibold text-content-1'"
              >
                <HighlightText :text="displayName(message)" :terms="terms" />
              </span>
              <span
                class="hidden truncate text-sm sm:block"
                :class="message.is_read ? 'text-content-1' : 'font-medium text-content-1'"
              >
                <HighlightText
                  :text="message.subject || t('mail.list.noSubject')"
                  :terms="terms"
                />
              </span>
              <span
                v-if="message.has_html && !message.snippet"
                class="hidden shrink-0 rounded-full bg-page px-2 py-0.5 text-[10px] text-content-3 md:inline"
              >
                HTML
              </span>
              <span class="ml-auto shrink-0 text-[11px] text-content-3">
                {{ formatShortDate(message.date, locale, site.site.timezone) }}
              </span>
            </div>
            <div class="mt-0.5 flex items-center gap-2">
              <span class="truncate text-xs text-content-2 sm:hidden">
                <HighlightText
                  :text="message.subject || t('mail.list.noSubject')"
                  :terms="terms"
                />
              </span>
              <span class="hidden truncate text-xs text-content-3 sm:block">
                <HighlightText
                  :text="message.snippet || (message.has_html ? t('mail.list.htmlMail') : '')"
                  :terms="terms"
                />
              </span>
            </div>
          </div>
          <button
            v-if="isRestorable"
            type="button"
            class="hidden h-8 w-8 shrink-0 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary sm:grid"
            :title="isTrash ? t('mail.list.restore') : t('mail.list.notSpam')"
            @click.stop="restoreRow(message)"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="1 4 1 10 7 10" />
              <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10" />
            </svg>
          </button>
          <button
            type="button"
            class="hidden h-8 w-8 shrink-0 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary sm:grid"
            :title="t('mail.list.move')"
            @click.stop="openMoveDialog([message.id])"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
              <polyline points="12 11 15 14 12 17" />
              <line x1="8" y1="14" x2="15" y2="14" />
            </svg>
          </button>
          <button
            type="button"
            class="hidden h-8 w-8 shrink-0 place-items-center rounded-full text-content-3 transition-colors hover:bg-red-500/10 hover:text-red-500 sm:grid"
            :title="isTrash ? t('mail.list.permanentDelete') : t('mail.list.delete')"
            @click.stop="openRowDelete(message)"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="3 6 5 6 21 6" />
              <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
            </svg>
          </button>
        </li>
      </ul>

      <div v-if="total > PAGE_SIZE" class="border-t border-line px-4 pb-3 sm:px-5">
        <PaginationBar :page="page" :page-size="PAGE_SIZE" :total="total" @update:page="goPage" />
      </div>
    </section>

    <ConfirmDialog
      :open="dialog.open"
      :title="dialog.title"
      :message="dialog.message"
      :busy="busy"
      @confirm="confirmDialog"
      @cancel="dialog.open = false"
    />

    <FolderPickerDialog
      :open="moveDialogOpen"
      :folders="moveTargets"
      :busy="moveBusy"
      :error="moveError"
      @select="confirmMove"
      @close="moveDialogOpen = false"
    />
  </MailLayout>
</template>

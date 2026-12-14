<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import {
  deleteMessage,
  emptyFolder,
  getThreads,
  moveMessages,
  restoreMessage,
  searchMessages,
} from '@/api/mail'
import type { MessageSummary, MessageThread, Paginated } from '@/api/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import FolderPickerDialog from '@/components/mail/FolderPickerDialog.vue'
import MailMessageRow from '@/components/mail/MailMessageRow.vue'
import { useFoldersStore } from '@/stores/folders'
import { useLiveStore } from '@/stores/live'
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

const messages = ref<MessageSummary[]>([])
const threads = ref<MessageThread[]>([])
const expandedThreads = ref(new Set<string>())
const total = ref(0)
const loading = ref(false)
const error = ref('')
const selected = ref(new Set<number>())
const filterInput = ref('')
const busy = ref(false)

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
const searchMode = computed(() => queryText.value !== '')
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

type FolderRow =
  | { kind: 'thread'; thread: MessageThread }
  | { kind: 'message'; message: MessageSummary; nested: boolean }

const threadRows = computed<FolderRow[]>(() => {
  if (searchMode.value) {
    return messages.value.map((message) => ({ kind: 'message', message, nested: false }))
  }
  const rows: FolderRow[] = []
  for (const thread of threads.value) {
    if (thread.messages.length <= 1) {
      const single = thread.latest_message ?? thread.messages[0]
      if (single) {
        rows.push({ kind: 'message', message: single, nested: false })
      }
      continue
    }
    rows.push({ kind: 'thread', thread })
    if (expandedThreads.value.has(thread.thread_id)) {
      // 展开时只追加较旧邮件，折叠行本身代表最新邮件。
      for (let i = 1; i < thread.messages.length; i++) {
        const message = thread.messages[i]
        if (message) {
          rows.push({ kind: 'message', message, nested: true })
        }
      }
    }
  }
  return rows
})

const selectableIDs = computed(() => {
  if (searchMode.value) {
    return messages.value.map((message) => message.id)
  }
  return threads.value.flatMap((thread) => thread.messages.map((message) => message.id))
})

const allSelected = computed(
  () =>
    selectableIDs.value.length > 0 &&
    selectableIDs.value.every((id) => selected.value.has(id)),
)
const selectedCount = computed(() => selected.value.size)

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

// silent 用于 SSE 触发的后台刷新：不显示骨架屏、不清空选中项。
async function load(silent = false) {
  const request = ++loadRequest
  if (!silent) {
    loading.value = true
    selected.value = new Set()
    terms.value = []
  }
  try {
    const keyword = queryText.value
    let nextTerms: string[] = []
    let nextTotal = 0
    let availableIDs: number[] = []
    if (keyword) {
      const searchResponse = await searchMessages({
        q: keyword,
        folder: folderName.value,
        page: page.value,
        pageSize: PAGE_SIZE,
      })
      if (request !== loadRequest) {
        return
      }
      messages.value = searchResponse.items
      threads.value = []
      nextTerms = searchResponse.terms ?? []
      nextTotal = searchResponse.total
      availableIDs = searchResponse.items.map((message) => message.id)
    } else {
      const threadResponse: Paginated<MessageThread> = await getThreads(
        folderName.value,
        page.value,
        PAGE_SIZE,
      )
      if (request !== loadRequest) {
        return
      }
      threads.value = threadResponse.items
      messages.value = []
      nextTotal = threadResponse.total
      availableIDs = threadResponse.items.flatMap((thread) =>
        thread.messages.map((message) => message.id),
      )
      const availableThreads = new Set(
        threadResponse.items.map((thread) => thread.thread_id),
      )
      expandedThreads.value = new Set(
        Array.from(expandedThreads.value).filter((id) => availableThreads.has(id)),
      )
    }
    total.value = nextTotal
    terms.value = nextTerms
    error.value = ''
    if (silent && selected.value.size) {
      const available = new Set(availableIDs)
      selected.value = new Set(
        Array.from(selected.value).filter((id) => available.has(id)),
      )
    }
  } catch (err) {
    if (request === loadRequest && !silent) {
      error.value = err instanceof Error ? err.message : t('common.network')
    }
  } finally {
    if (request === loadRequest && !silent) {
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

watch(folderName, () => {
  expandedThreads.value = new Set()
})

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

let liveTimer: ReturnType<typeof setTimeout> | undefined
let filterTimer: ReturnType<typeof setTimeout> | undefined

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
  selected.value = new Set()
  void router.replace({ query })
}

function onFilterInput() {
  selected.value = new Set()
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
    selected.value = new Set()
    return
  }
  selected.value = new Set(selectableIDs.value)
}

function threadSelected(thread: MessageThread): boolean {
  return (
    thread.messages.length > 0 &&
    thread.messages.every((message) => selected.value.has(message.id))
  )
}

function toggleThreadSelection(thread: MessageThread) {
  const next = new Set(selected.value)
  const select = !threadSelected(thread)
  for (const message of thread.messages) {
    if (select) {
      next.add(message.id)
    } else {
      next.delete(message.id)
    }
  }
  selected.value = next
}

function toggleThreadExpanded(threadID: string) {
  const next = new Set(expandedThreads.value)
  if (next.has(threadID)) {
    next.delete(threadID)
  } else {
    next.add(threadID)
  }
  expandedThreads.value = next
}

function openRowMove(message: MessageSummary) {
  openMoveDialog([message.id])
}

function toggleSelected(id: number) {
  if (selected.value.has(id)) {
    selected.value.delete(id)
  } else {
    selected.value.add(id)
  }
}

function goPage(value: number) {
  void router.push({ query: { ...route.query, page: String(value) } })
}

function openMail(message: MessageSummary) {
  void router.push({
    name: 'mail',
    params: { name: folderName.value, id: message.id },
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
    } else if (dialog.value.type === 'empty') {
      await emptyFolder(folderName.value)
    } else if (dialog.value.type === 'row') {
      await deleteMessage(dialog.value.targetId)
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
        <label class="flex cursor-pointer select-none items-center gap-2 text-xs text-content-2">
          <input
            type="checkbox"
            :checked="allSelected"
            class="h-4 w-4 accent-[var(--app-primary)]"
            @change="toggleSelectAll"
          />
          {{ t('mail.list.selectAll') }}
        </label>
        <button
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-red-400 hover:text-red-500 disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="!selectedCount"
          @click="openBatchDelete"
        >
          {{ isTrash ? t('mail.list.permanentDelete') : t('mail.list.delete') }}
        </button>
        <button
          v-if="!isJunk"
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="!selectedCount || moveBusy"
          @click="markSelectedSpam"
        >
          {{ t('mail.list.markSpam') }}
        </button>
        <button
          type="button"
          class="flex h-8 items-center rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="!selectedCount || moveBusy"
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
        <span class="ml-auto text-xs text-content-3">
          {{
            queryText
              ? t('mail.search.resultCount', { count: total })
              : t('folders.threadCount', { count: total })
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
        v-else-if="!threadRows.length"
        class="min-h-0 flex-1"
        :icon="queryText ? '🔍' : isTrash ? '🗑' : isJunk ? '🚫' : '📭'"
        :text="queryText ? t('mail.search.noResults') : t('folders.noMessages')"
      />

      <ul v-else class="flex-1 divide-y divide-line/70">
        <template
          v-for="row in threadRows"
          :key="row.kind === 'thread'
            ? 'thread:' + row.thread.thread_id
            : 'message:' + row.message.id + (row.nested ? ':nested' : '')"
        >
          <li
            v-if="row.kind === 'thread'"
            class="group flex cursor-pointer items-center gap-3 px-4 py-3 transition-colors hover:bg-page sm:px-5"
            :class="threadSelected(row.thread) ? 'bg-primary/5' : ''"
            @click="openMail(row.thread.latest_message)"
          >
            <label class="flex items-center" @click.stop>
              <input
                type="checkbox"
                :checked="threadSelected(row.thread)"
                class="h-4 w-4 accent-[var(--app-primary)]"
                @change="toggleThreadSelection(row.thread)"
              />
            </label>
            <UserAvatar
              :name="displayAddress(row.thread.latest_message)"
              size-class="h-9 w-9 text-xs"
            />
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2">
                <span
                  v-if="row.thread.unread_count"
                  class="h-1.5 w-1.5 shrink-0 rounded-full bg-primary"
                />
                <span
                  class="truncate text-sm"
                  :class="row.thread.unread_count
                    ? 'font-semibold text-content-1'
                    : 'text-content-2'"
                >
                  {{ displayName(row.thread.latest_message) }}
                </span>
                <span
                  class="hidden truncate text-sm sm:block"
                  :class="row.thread.unread_count ? 'font-medium text-content-1' : 'text-content-1'"
                >
                  {{ row.thread.subject || row.thread.latest_message.subject || t('mail.list.noSubject') }}
                </span>
                <span class="shrink-0 rounded-full bg-page px-2 py-0.5 text-[10px] text-content-3">
                  {{ t('mail.list.threadMessages', { count: row.thread.message_count }) }}
                </span>
                <span
                  v-if="row.thread.unread_count"
                  class="hidden shrink-0 rounded-full bg-primary/10 px-2 py-0.5 text-[10px] text-primary sm:inline"
                >
                  {{ t('mail.list.unreadCount', { count: row.thread.unread_count }) }}
                </span>
                <span class="ml-auto shrink-0 text-[11px] text-content-3">
                  {{ formatShortDate(row.thread.latest_message.date, locale, site.site.timezone) }}
                </span>
              </div>
              <div class="mt-0.5 flex items-center gap-2">
                <span class="truncate text-xs text-content-2 sm:hidden">
                  {{ row.thread.subject || row.thread.latest_message.subject || t('mail.list.noSubject') }}
                </span>
                <span class="hidden truncate text-xs text-content-3 sm:block">
                  {{
                    row.thread.latest_message.snippet ||
                    (row.thread.latest_message.has_html ? t('mail.list.htmlMail') : '')
                  }}
                </span>
              </div>
            </div>
            <button
              type="button"
              class="grid h-8 w-8 shrink-0 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-primary"
              :title="expandedThreads.has(row.thread.thread_id)
                ? t('mail.list.collapseThread')
                : t('mail.list.expandThread')"
              @click.stop="toggleThreadExpanded(row.thread.thread_id)"
            >
              <svg
                class="h-4 w-4 transition-transform"
                :class="expandedThreads.has(row.thread.thread_id) ? 'rotate-90' : ''"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <polyline points="9 18 15 12 9 6" />
              </svg>
            </button>
          </li>
          <MailMessageRow
            v-else
            :message="row.message"
            :selected="selected.has(row.message.id)"
            :restorable="isRestorable"
            :trash="isTrash"
            :terms="terms"
            :nested="row.nested"
            @open="openMail"
            @toggle-select="toggleSelected"
            @move="openRowMove"
            @remove="openRowDelete"
            @restore="restoreRow"
          />
        </template>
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

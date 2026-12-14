<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { searchMessages } from '@/api/mail'
import type { MessageSummary } from '@/api/types'
import EmptyState from '@/components/common/EmptyState.vue'
import HighlightText from '@/components/common/HighlightText.vue'
import PaginationBar from '@/components/common/PaginationBar.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import { useFoldersStore } from '@/stores/folders'
import { useLiveStore } from '@/stores/live'
import { useSiteStore } from '@/stores/site'
import { folderLabel, formatShortDate } from '@/utils/format'

const PAGE_SIZE = 20

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const site = useSiteStore()
const folders = useFoldersStore()
const live = useLiveStore()

const messages = ref<MessageSummary[]>([])
const total = ref(0)
const loading = ref(false)
const error = ref('')

const queryText = computed(() =>
  typeof route.query.q === 'string' ? route.query.q.trim() : '',
)
const folderFilter = computed(() =>
  typeof route.query.folder === 'string' ? route.query.folder.trim() : '',
)
const includeTrashJunk = computed(() => route.query.include === '1')
const page = computed(() => {
  const value = Number(route.query.page)
  return Number.isFinite(value) && value > 0 ? value : 1
})
const terms = ref<string[]>([])

let loadRequest = 0

async function load(silent = false) {
  const query = queryText.value
  const request = ++loadRequest
  if (!query) {
    messages.value = []
    total.value = 0
    error.value = ''
    terms.value = []
    loading.value = false
    return
  }
  if (!silent) {
    loading.value = true
    messages.value = []
    total.value = 0
    terms.value = []
  }
  try {
    const response = await searchMessages({
      q: query,
      folder: folderFilter.value || undefined,
      includeTrashJunk: includeTrashJunk.value,
      page: page.value,
      pageSize: PAGE_SIZE,
    })
    if (request !== loadRequest) {
      return
    }
    messages.value = response.items
    total.value = response.total
    terms.value = response.terms ?? []
    error.value = ''
  } catch (err) {
    if (request !== loadRequest) {
      return
    }
    if (!silent) {
      terms.value = []
      error.value = err instanceof Error ? err.message : t('common.network')
    }
  } finally {
    if (request === loadRequest && !silent) {
      loading.value = false
    }
  }
}

watch(
  () => [queryText.value, folderFilter.value, includeTrashJunk.value, page.value],
  () => {
    void load()
  },
  { immediate: true },
)

let liveTimer: ReturnType<typeof setTimeout> | undefined

watch(
  () => live.revision,
  () => {
    if (!queryText.value) {
      return
    }
    if (liveTimer) {
      clearTimeout(liveTimer)
    }
    liveTimer = setTimeout(() => {
      liveTimer = undefined
      void load(true)
    }, 300)
  },
)

onUnmounted(() => {
  if (liveTimer) {
    clearTimeout(liveTimer)
  }
})

function replaceQuery(mutator: (query: Record<string, string>) => void) {
  const next: Record<string, string> = {}
  for (const [key, value] of Object.entries(route.query)) {
    if (typeof value === 'string' && value) {
      next[key] = value
    }
  }
  mutator(next)
  void router.replace({ name: 'search', query: next })
}

function onFolderChange(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  replaceQuery((query) => {
    if (value) {
      query.folder = value
    } else {
      delete query.folder
    }
    delete query.page
  })
}

function onIncludeChange(event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  replaceQuery((query) => {
    if (checked) {
      query.include = '1'
    } else {
      delete query.include
    }
    delete query.page
  })
}

function goPage(value: number) {
  void router.push({ name: 'search', query: { ...route.query, page: String(value) } })
}

function openMail(message: MessageSummary) {
  void router.push({
    name: 'mail',
    params: { name: message.folder, id: message.id },
    state: { returnTo: route.fullPath },
  })
}

function isSentLike(folder: string): boolean {
  const name = folder.toLowerCase()
  return name === 'sent' || name === 'drafts'
}

function displayName(message: MessageSummary): string {
  return isSentLike(message.folder)
    ? message.to_name || message.to_email
    : message.from_name || message.from_email
}

function displayAddress(message: MessageSummary): string {
  return isSentLike(message.folder) ? message.to_email : message.from_email
}
</script>

<template>
  <MailLayout>
    <section class="flex min-h-[calc(100vh-9.5rem)] flex-col overflow-hidden rounded-2xl bg-surface shadow-sm ring-1 ring-line">
      <header class="relative z-10 flex shrink-0 flex-wrap items-center gap-2 border-b border-line px-4 py-3 sm:px-5">
        <h1 class="mr-auto text-base font-semibold">{{ t('mail.search.title') }}</h1>
      </header>

      <div class="relative z-10 flex shrink-0 flex-wrap items-center gap-3 border-b border-line px-4 py-2.5 text-xs sm:px-5">
        <span v-if="queryText" class="min-w-0 truncate text-content-2">
          {{ t('mail.search.resultsFor', { query: queryText }) }}
        </span>
        <span v-if="queryText && !loading" class="shrink-0 text-content-3">
          {{ t('mail.search.resultCount', { count: total }) }}
        </span>
        <div class="ml-auto flex flex-wrap items-center gap-3">
          <label class="flex items-center gap-1.5 text-content-2">
            <span>{{ t('mail.search.scope') }}</span>
            <select
              :value="folderFilter"
              class="h-8 max-w-48 rounded-lg border border-line bg-page px-2 text-xs text-content-1 outline-none transition-colors focus:border-primary"
              @change="onFolderChange"
            >
              <option value="">{{ t('mail.search.allFolders') }}</option>
              <option v-for="folder in folders.folders" :key="folder.name" :value="folder.name">
                {{ folderLabel(t, folder.name) }}
              </option>
            </select>
          </label>
          <label
            v-if="!folderFilter"
            class="flex cursor-pointer select-none items-center gap-1.5 text-content-2"
          >
            <input
              type="checkbox"
              :checked="includeTrashJunk"
              class="h-3.5 w-3.5 accent-[var(--app-primary)]"
              @change="onIncludeChange"
            />
            {{ t('mail.search.includeTrashJunk') }}
          </label>
        </div>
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
        v-else-if="!queryText"
        class="min-h-0 flex-1"
        icon="🔍"
        :text="t('mail.search.emptyHint')"
      />

      <EmptyState
        v-else-if="!messages.length"
        class="min-h-0 flex-1"
        icon="🔍"
        :text="t('mail.search.noResults')"
      />

      <ul v-else class="flex-1 divide-y divide-line/70">
        <li
          v-for="message in messages"
          :key="message.id"
          class="group flex cursor-pointer items-center gap-3 px-4 py-3 transition-colors hover:bg-page sm:px-5"
          @click="openMail(message)"
        >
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
              <span class="shrink-0 rounded-full bg-page px-2 py-0.5 text-[10px] text-content-3">
                {{ folderLabel(t, message.folder) }}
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
        </li>
      </ul>

      <div v-if="total > PAGE_SIZE" class="border-t border-line px-4 pb-3 sm:px-5">
        <PaginationBar :page="page" :page-size="PAGE_SIZE" :total="total" @update:page="goPage" />
      </div>
    </section>
  </MailLayout>
</template>

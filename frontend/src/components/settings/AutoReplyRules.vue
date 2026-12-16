<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getAutoReplyRules,
  updateAutoReplyRules,
  type AutoReplyRuleInput,
} from '@/api/auth'
import type { AutoReplyRule } from '@/api/types'
import RichTextEditor from '@/components/common/RichTextEditor.vue'

const { t } = useI18n()

const maxRules = 20
const maxContentBytes = 512 * 1024

interface DraftRule {
  key: number
  matchSubject: string
  textContent: string
  htmlContent: string
  permanent: boolean
  startDate: string
  endDate: string
  expired: boolean
  notStarted: boolean
}

const rules = ref<DraftRule[]>([])
const loaded = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')

let keySeq = 0

const editorOpen = ref(false)
const editorIndex = ref<number | null>(null)
const editorDraft = ref<DraftRule>(newDraft())
const editorError = ref('')

function nextKey(): number {
  keySeq += 1
  return keySeq
}

function newDraft(): DraftRule {
  return {
    key: nextKey(),
    matchSubject: '',
    textContent: '',
    htmlContent: '',
    permanent: true,
    startDate: '',
    endDate: '',
    expired: false,
    notStarted: false,
  }
}

function toDraft(rule: AutoReplyRule): DraftRule {
  return {
    key: nextKey(),
    matchSubject: rule.match_subject,
    textContent: rule.text_content,
    htmlContent: rule.html_content,
    permanent: rule.permanent,
    startDate: rule.start_date,
    endDate: rule.end_date,
    expired: rule.expired,
    notStarted: rule.not_started,
  }
}

function toInput(rule: DraftRule): AutoReplyRuleInput {
  return {
    match_subject: rule.matchSubject.trim(),
    text_content: rule.textContent,
    html_content: rule.htmlContent,
    permanent: rule.permanent,
    start_date: rule.permanent ? '' : rule.startDate,
    end_date: rule.permanent ? '' : rule.endDate,
  }
}

async function loadRules() {
  error.value = ''
  try {
    const response = await getAutoReplyRules()
    rules.value = response.items.map(toDraft)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('mail.settings.autoReplyLoadFailed')
  } finally {
    loaded.value = true
  }
}

onMounted(loadRules)

function openAdd() {
  if (busy.value || rules.value.length >= maxRules) {
    return
  }
  editorIndex.value = null
  editorDraft.value = newDraft()
  editorError.value = ''
  editorOpen.value = true
}

function openEdit(index: number) {
  const source = rules.value[index]
  if (!source || busy.value) {
    return
  }
  editorIndex.value = index
  editorDraft.value = { ...source }
  editorError.value = ''
  editorOpen.value = true
}

function closeEditor() {
  if (busy.value) {
    return
  }
  editorOpen.value = false
  editorError.value = ''
}

function htmlHasContent(value: string): boolean {
  if (!value.trim()) {
    return false
  }
  const container = document.createElement('div')
  container.innerHTML = value
  if (container.querySelector('img')) {
    return true
  }
  return (container.textContent ?? '').replace(/\u00a0/g, ' ').trim() !== ''
}

async function persistRules(next: DraftRule[]) {
  if (next.length > maxRules) {
    throw new Error(t('mail.settings.autoReplyTooManyRules', { max: maxRules }))
  }
  const response = await updateAutoReplyRules(next.map(toInput))
  rules.value = response.items.map(toDraft)
  notice.value = t('mail.settings.autoReplySaved')
}

async function confirmEditor() {
  editorError.value = ''
  const draft = editorDraft.value
  draft.matchSubject = draft.matchSubject.trim()
  draft.textContent = draft.textContent.trim()
  draft.htmlContent = draft.htmlContent.trim()

  if (!draft.textContent && !htmlHasContent(draft.htmlContent)) {
    editorError.value = t('mail.settings.autoReplyContentRequired')
    return
  }
  if (new TextEncoder().encode(draft.textContent).length > maxContentBytes ||
      new TextEncoder().encode(draft.htmlContent).length > maxContentBytes) {
    editorError.value = t('mail.settings.autoReplyContentTooLong', { kb: maxContentBytes / 1024 })
    return
  }
  if (!draft.permanent) {
    if (!draft.startDate || !draft.endDate) {
      editorError.value = t('mail.settings.autoReplyDateRequired')
      return
    }
    if (draft.startDate > draft.endDate) {
      editorError.value = t('mail.settings.autoReplyDateInvalid')
      return
    }
  } else {
    draft.startDate = ''
    draft.endDate = ''
  }

  const next = editorIndex.value === null
    ? [...rules.value, draft]
    : rules.value.map((rule, index) => (index === editorIndex.value ? draft : rule))

  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await persistRules(next)
    editorOpen.value = false
  } catch (err) {
    editorError.value =
      err instanceof Error ? err.message : t('mail.settings.autoReplySaveFailed')
  } finally {
    busy.value = false
  }
}

async function removeRule(index: number) {
  if (busy.value) {
    return
  }
  const next = rules.value.filter((_, itemIndex) => itemIndex !== index)
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await persistRules(next)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('mail.settings.autoReplySaveFailed')
  } finally {
    busy.value = false
  }
}

function validityLabel(rule: DraftRule): string {
  if (rule.permanent) {
    return t('mail.settings.autoReplyPermanent')
  }
  return `${rule.startDate} ~ ${rule.endDate}`
}

function preview(rule: DraftRule): string {
  let source = rule.textContent.trim()
  if (!source) {
    source = rule.htmlContent.replace(/<[^>]*>/g, ' ').replace(/&nbsp;/gi, ' ')
  }
  const compact = source.replace(/\s+/g, ' ').trim()
  if (compact.length <= 120) {
    return compact
  }
  return `${compact.slice(0, 120)}…`
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
    <div class="mb-5 flex items-start justify-between gap-3">
      <div>
        <h2 class="text-base font-semibold">{{ t('mail.settings.autoReply') }}</h2>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.autoReplyHelp') }}
        </p>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.autoReplyPriorityHint') }}
        </p>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.autoReplyAutoSaveHint') }}
        </p>
      </div>
      <button
        type="button"
        :disabled="busy || rules.length >= maxRules"
        class="shrink-0 rounded-full border border-line px-4 py-1.5 text-xs font-medium text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="openAdd"
      >
        {{ t('mail.settings.autoReplyAdd') }}
      </button>
    </div>

    <p v-if="!loaded" class="text-sm text-content-3">{{ t('common.loading') }}</p>
    <p
      v-else-if="rules.length === 0"
      class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-sm text-content-3"
    >
      {{ t('mail.settings.autoReplyEmpty') }}
    </p>

    <div class="space-y-3">
      <div
        v-for="(rule, index) in rules"
        :key="rule.key"
        class="rounded-xl border border-line bg-page p-4"
        :class="{ 'opacity-70': rule.expired }"
      >
        <div class="flex items-start justify-between gap-3">
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2">
              <p class="text-sm font-medium">
                {{ rule.matchSubject || t('mail.settings.autoReplyAllMail') }}
              </p>
              <span
                v-if="rule.expired"
                class="rounded-full bg-red-500/10 px-2 py-0.5 text-[11px] text-red-500 dark:text-red-400"
              >
                {{ t('mail.settings.autoReplyExpired') }}
              </span>
              <span
                v-else-if="rule.notStarted"
                class="rounded-full bg-amber-500/10 px-2 py-0.5 text-[11px] text-amber-600 dark:text-amber-400"
              >
                {{ t('mail.settings.autoReplyNotStarted') }}
              </span>
            </div>
            <p class="mt-1 text-xs text-content-3">{{ validityLabel(rule) }}</p>
            <p class="mt-2 line-clamp-2 break-words text-xs text-content-2">{{ preview(rule) }}</p>
          </div>
          <div class="flex shrink-0 items-center gap-1">
            <button
              type="button"
              :disabled="busy"
              class="rounded-lg px-2 py-1 text-xs text-content-2 transition-colors hover:bg-surface hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
              @click="openEdit(index)"
            >
              {{ t('mail.settings.autoReplyEdit') }}
            </button>
            <button
              type="button"
              :disabled="busy"
              class="rounded-lg px-2 py-1 text-xs text-red-500 transition-colors hover:bg-red-50 dark:hover:bg-red-950/30 disabled:cursor-not-allowed disabled:opacity-50"
              @click="removeRule(index)"
            >
              {{ t('mail.settings.autoReplyDelete') }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <p v-if="error" class="mt-3 text-xs text-red-500">{{ error }}</p>
    <p v-if="busy" class="mt-3 text-xs text-content-3">{{ t('common.saving') }}</p>
    <p v-if="notice" class="mt-3 text-xs text-primary">{{ notice }}</p>
    <p class="mt-3 text-xs text-content-3">{{ t('mail.settings.autoReplyOutboundHint') }}</p>

    <div
      v-if="editorOpen"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="closeEditor"
    >
      <div
        role="dialog"
        aria-modal="true"
        :aria-label="editorIndex === null ? t('mail.settings.autoReplyAdd') : t('mail.settings.autoReplyEdit')"
        class="max-h-[90vh] w-full max-w-2xl overflow-y-auto rounded-2xl bg-surface p-6 shadow-lg"
      >
        <h2 class="text-base font-semibold">
          {{ editorIndex === null ? t('mail.settings.autoReplyAdd') : t('mail.settings.autoReplyEdit') }}
        </h2>

        <div class="mt-5 space-y-4">
          <div>
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.autoReplyMatchSubject') }}
            </label>
            <input
              v-model="editorDraft.matchSubject"
              type="text"
              :placeholder="t('mail.settings.autoReplySubjectPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
            />
          </div>

          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-sm text-content-2">
                {{ t('mail.settings.autoReplyValidity') }}
              </label>
              <select
                v-model="editorDraft.permanent"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
              >
                <option :value="true">{{ t('mail.settings.autoReplyPermanent') }}</option>
                <option :value="false">{{ t('mail.settings.autoReplyDateRange') }}</option>
              </select>
            </div>
          </div>

          <div v-if="!editorDraft.permanent" class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1.5 block text-sm text-content-2">
                {{ t('mail.settings.autoReplyStartDate') }}
              </label>
              <input
                v-model="editorDraft.startDate"
                type="date"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">
                {{ t('mail.settings.autoReplyEndDate') }}
              </label>
              <input
                v-model="editorDraft.endDate"
                type="date"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
              />
            </div>
          </div>

          <div>
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.autoReplyContent') }}
            </label>
            <RichTextEditor
              v-model="editorDraft.htmlContent"
              :placeholder="t('mail.settings.autoReplyContentPlaceholder')"
              @update:text="editorDraft.textContent = $event"
            />
          </div>
        </div>

        <p v-if="editorError" class="mt-3 text-xs text-red-500">{{ editorError }}</p>

        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            :disabled="busy"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
            @click="closeEditor"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            type="button"
            :disabled="busy"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
            @click="confirmEditor"
          >
            {{ busy ? t('common.saving') : t('common.save') }}
          </button>
        </div>
      </div>
    </div>
  </section>
</template>

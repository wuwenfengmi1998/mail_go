<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getAutoClassifyRules,
  updateAutoClassifyRules,
  type AutoClassifyRuleInput,
} from '@/api/auth'
import { getFolders } from '@/api/mail'
import type { AutoClassifyRule, Folder } from '@/api/types'
import FolderIcon from '@/components/mail/FolderIcon.vue'

const { t } = useI18n()

const maxRules = 20
const maxSubject = 255
const maxSenders = 20

type MatchType = 'sender' | 'subject'

interface DraftRule {
  key: number
  matchType: MatchType
  matchSubject: string
  matchSenders: string
  targetFolder: string
}

const rules = ref<DraftRule[]>([])
const folders = ref<Folder[]>([])
const foldersLoaded = ref(false)
const loaded = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')

let keySeq = 0

const editorOpen = ref(false)
const editorIndex = ref<number | null>(null)
const editorDraft = ref<DraftRule>(newDraft())
const editorError = ref('')

const customFolders = computed(() =>
  folders.value.filter(
    (folder) => folder.special_use === '' && folder.name.toUpperCase() !== 'INBOX',
  ),
)

function nextKey(): number {
  keySeq += 1
  return keySeq
}

function newDraft(): DraftRule {
  return {
    key: nextKey(),
    matchType: 'sender',
    matchSubject: '',
    matchSenders: '',
    targetFolder: '',
  }
}

function toDraft(rule: AutoClassifyRule): DraftRule {
  return {
    key: nextKey(),
    matchType: rule.match_type === 'sender' ? 'sender' : 'subject',
    matchSubject: rule.match_subject,
    matchSenders: rule.match_senders.join(', '),
    targetFolder: rule.target_folder,
  }
}

function splitSenders(value: string): string[] {
  return value
    .split(/[\s,;]+/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function isEmailAddress(value: string): boolean {
  return /^[^\s@]+@[^\s@]+$/.test(value)
}

function toInput(rule: DraftRule): AutoClassifyRuleInput {
  return {
    match_type: rule.matchType,
    match_subject: rule.matchSubject.trim(),
    match_senders: splitSenders(rule.matchSenders),
    target_folder: rule.targetFolder,
  }
}

async function loadFolders() {
  try {
    const response = await getFolders()
    folders.value = response.items
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    foldersLoaded.value = true
  }
}

async function loadRules() {
  error.value = ''
  try {
    const response = await getAutoClassifyRules()
    rules.value = response.items.map(toDraft)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('mail.settings.autoClassifyLoadFailed')
  } finally {
    loaded.value = true
  }
}

onMounted(() => {
  void loadRules()
  void loadFolders()
})

async function openAdd() {
  if (busy.value || rules.value.length >= maxRules) {
    return
  }
  await loadFolders()
  if (customFolders.value.length === 0) {
    error.value = t('mail.settings.autoClassifyNoFolders')
    return
  }
  editorIndex.value = null
  editorDraft.value = { ...newDraft(), targetFolder: customFolders.value[0]?.name ?? '' }
  editorError.value = ''
  editorOpen.value = true
}

async function openEdit(index: number) {
  const source = rules.value[index]
  if (!source || busy.value) {
    return
  }
  await loadFolders()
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

async function persistRules(next: DraftRule[]) {
  if (next.length > maxRules) {
    throw new Error(t('mail.settings.autoClassifyTooManyRules', { max: maxRules }))
  }
  const response = await updateAutoClassifyRules(next.map(toInput))
  rules.value = response.items.map(toDraft)
  notice.value = t('mail.settings.autoClassifySaved')
}

async function confirmEditor() {
  editorError.value = ''
  const draft = editorDraft.value
  draft.matchSubject = draft.matchSubject.trim()
  draft.matchSenders = draft.matchSenders.trim()

  if ([...draft.matchSubject].length > maxSubject) {
    editorError.value = t('mail.settings.autoClassifySubjectTooLong', { max: maxSubject })
    return
  }
  if (draft.matchType === 'subject' && !draft.matchSubject) {
    editorError.value = t('mail.settings.autoClassifySubjectRequired')
    return
  }

  const senders: string[] = []
  const seenSenders = new Set<string>()
  for (const address of splitSenders(draft.matchSenders)) {
    if (!isEmailAddress(address)) {
      editorError.value = t('mail.settings.autoClassifyInvalidSender', { email: address })
      return
    }
    const key = address.toLowerCase()
    if (seenSenders.has(key)) {
      continue
    }
    seenSenders.add(key)
    senders.push(address)
  }
  if (draft.matchType === 'sender' && senders.length === 0) {
    editorError.value = t('mail.settings.autoClassifySendersRequired')
    return
  }
  if (senders.length > maxSenders) {
    editorError.value = t('mail.settings.autoClassifyTooManySenders', { max: maxSenders })
    return
  }
  draft.matchSenders = senders.join(', ')

  if (!draft.targetFolder || !customFolders.value.some((folder) => folder.name === draft.targetFolder)) {
    editorError.value = t('mail.settings.autoClassifyFolderRequired')
    return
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
      err instanceof Error ? err.message : t('mail.settings.autoClassifySaveFailed')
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
    error.value = err instanceof Error ? err.message : t('mail.settings.autoClassifySaveFailed')
  } finally {
    busy.value = false
  }
}

async function moveRule(index: number, offset: number) {
  if (busy.value) {
    return
  }
  const target = index + offset
  if (target < 0 || target >= rules.value.length) {
    return
  }
  const next = [...rules.value]
  const [rule] = next.splice(index, 1)
  if (rule) {
    next.splice(target, 0, rule)
  }
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await persistRules(next)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('mail.settings.autoClassifySaveFailed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
    <div class="mb-5 flex items-start justify-between gap-3">
      <div>
        <h2 class="text-base font-semibold">{{ t('mail.settings.autoClassify') }}</h2>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.autoClassifyHelp') }}
        </p>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.autoClassifyPriorityHint') }}
        </p>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.autoClassifyAutoSaveHint') }}
        </p>
      </div>
      <button
        type="button"
        :disabled="busy || !foldersLoaded || rules.length >= maxRules"
        class="shrink-0 rounded-full border border-line px-4 py-1.5 text-xs font-medium text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="openAdd"
      >
        {{ t('mail.settings.autoClassifyAdd') }}
      </button>
    </div>

    <p v-if="!loaded" class="text-sm text-content-3">{{ t('common.loading') }}</p>
    <p
      v-else-if="rules.length === 0"
      class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-sm text-content-3"
    >
      {{ t('mail.settings.autoClassifyEmpty') }}
    </p>

    <p v-if="foldersLoaded && customFolders.length === 0" class="mt-3 rounded-lg bg-amber-500/10 px-3 py-2 text-xs text-amber-600 dark:text-amber-400">
      {{ t('mail.settings.autoClassifyNoFolders') }}
    </p>

    <div class="space-y-3">
      <div
        v-for="(rule, index) in rules"
        :key="rule.key"
        class="rounded-xl border border-line bg-page p-4"
      >
        <div class="flex items-start justify-between gap-3">
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2">
              <span class="rounded-full bg-primary/10 px-2 py-0.5 text-[11px] text-primary">
                {{ rule.matchType === 'sender' ? t('mail.settings.autoClassifyMatchSender') : t('mail.settings.autoClassifyMatchSubject') }}
              </span>
              <p class="min-w-0 break-words text-sm font-medium">
                {{ rule.matchType === 'sender' ? rule.matchSenders : rule.matchSubject }}
              </p>
            </div>
            <p class="mt-1 flex items-center gap-1.5 text-xs text-content-3">
              <FolderIcon :name="rule.targetFolder" special-use="" class="h-4 w-4 shrink-0" />
              <span class="truncate">{{ rule.targetFolder }}</span>
            </p>
          </div>
          <div class="flex shrink-0 items-center gap-1">
            <button
              type="button"
              :disabled="busy || index === 0"
              class="rounded-lg px-1.5 py-1 text-xs text-content-2 transition-colors hover:bg-surface hover:text-primary disabled:cursor-not-allowed disabled:opacity-30"
              :title="t('mail.settings.autoClassifyMoveUp')"
              :aria-label="t('mail.settings.autoClassifyMoveUp')"
              @click="moveRule(index, -1)"
            >
              ↑
            </button>
            <button
              type="button"
              :disabled="busy || index === rules.length - 1"
              class="rounded-lg px-1.5 py-1 text-xs text-content-2 transition-colors hover:bg-surface hover:text-primary disabled:cursor-not-allowed disabled:opacity-30"
              :title="t('mail.settings.autoClassifyMoveDown')"
              :aria-label="t('mail.settings.autoClassifyMoveDown')"
              @click="moveRule(index, 1)"
            >
              ↓
            </button>
            <button
              type="button"
              :disabled="busy"
              class="rounded-lg px-2 py-1 text-xs text-content-2 transition-colors hover:bg-surface hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
              @click="openEdit(index)"
            >
              {{ t('mail.settings.autoClassifyEdit') }}
            </button>
            <button
              type="button"
              :disabled="busy"
              class="rounded-lg px-2 py-1 text-xs text-red-500 transition-colors hover:bg-red-50 dark:hover:bg-red-950/30 disabled:cursor-not-allowed disabled:opacity-50"
              @click="removeRule(index)"
            >
              {{ t('mail.settings.autoClassifyDelete') }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <p v-if="error" class="mt-3 text-xs text-red-500">{{ error }}</p>
    <p v-if="busy" class="mt-3 text-xs text-content-3">{{ t('common.saving') }}</p>
    <p v-if="notice" class="mt-3 text-xs text-primary">{{ notice }}</p>

    <div
      v-if="editorOpen"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="closeEditor"
    >
      <div
        role="dialog"
        aria-modal="true"
        :aria-label="editorIndex === null ? t('mail.settings.autoClassifyAdd') : t('mail.settings.autoClassifyEdit')"
        class="max-h-[90vh] w-full max-w-lg overflow-y-auto rounded-2xl bg-surface p-6 shadow-lg"
      >
        <h2 class="text-base font-semibold">
          {{ editorIndex === null ? t('mail.settings.autoClassifyAdd') : t('mail.settings.autoClassifyEdit') }}
        </h2>

        <div class="mt-5 space-y-4">
          <div>
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.autoClassifyMatchType') }}
            </label>
            <select
              v-model="editorDraft.matchType"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
            >
              <option value="sender">{{ t('mail.settings.autoClassifyMatchSender') }}</option>
              <option value="subject">{{ t('mail.settings.autoClassifyMatchSubject') }}</option>
            </select>
          </div>
          <div v-if="editorDraft.matchType === 'sender'">
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.autoClassifySenderAddresses') }}
            </label>
            <textarea
              v-model="editorDraft.matchSenders"
              rows="3"
              :placeholder="t('mail.settings.autoClassifySenderPlaceholder')"
              class="w-full rounded-lg border border-line bg-page px-3 py-2 text-sm outline-none transition-colors focus:border-primary"
            />
          </div>
          <div v-else>
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.autoClassifySubject') }}
            </label>
            <input
              v-model="editorDraft.matchSubject"
              type="text"
              :placeholder="t('mail.settings.autoClassifySubjectPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
            />
          </div>
          <div>
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.autoClassifyTargetFolder') }}
            </label>
            <select
              v-model="editorDraft.targetFolder"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
            >
              <option v-for="folder in customFolders" :key="folder.name" :value="folder.name">
                {{ folder.name }}
              </option>
            </select>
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

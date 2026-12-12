<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getForwardingRules,
  updateForwardingRules,
  type ForwardingRuleInput,
} from '@/api/auth'
import type { ForwardingRule } from '@/api/types'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const auth = useAuthStore()

const maxRules = 20
const maxRecipients = 20
const maxSubject = 255

interface DraftRule {
  key: number
  matchSubject: string
  recipients: string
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
  return { key: nextKey(), matchSubject: '', recipients: '' }
}

function toDraft(rule: ForwardingRule): DraftRule {
  return {
    key: nextKey(),
    matchSubject: rule.match_subject,
    recipients: rule.recipients.join(', '),
  }
}

function toInput(rule: DraftRule): ForwardingRuleInput {
  return {
    match_subject: rule.matchSubject.trim(),
    recipients: splitRecipients(rule.recipients),
  }
}

function splitRecipients(value: string): string[] {
  return value
    .split(/[\s,;]+/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function isEmailAddress(value: string): boolean {
  return /^[^\s@]+@[^\s@]+$/.test(value)
}

async function loadRules() {
  error.value = ''
  try {
    const response = await getForwardingRules()
    rules.value = response.items.map(toDraft)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('mail.settings.forwardingLoadFailed')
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

async function persistRules(next: DraftRule[]) {
  if (next.length > maxRules) {
    throw new Error(t('mail.settings.forwardingTooManyRules', { max: maxRules }))
  }
  const response = await updateForwardingRules(next.map(toInput))
  rules.value = response.items.map(toDraft)
  notice.value = t('mail.settings.forwardingSaved')
}

function validateDraft(draft: DraftRule): string[] | null {
  const subject = draft.matchSubject.trim()
  if ([...subject].length > maxSubject) {
    editorError.value = t('mail.settings.forwardingSubjectTooLong', { max: maxSubject })
    return null
  }

  const recipients: string[] = []
  const seen = new Set<string>()
  for (const address of splitRecipients(draft.recipients)) {
    if (!isEmailAddress(address)) {
      editorError.value = t('mail.settings.forwardingInvalidRecipient', { email: address })
      return null
    }
    const key = address.toLowerCase()
    if (key === auth.email.toLowerCase()) {
      editorError.value = t('mail.settings.forwardingSelfRecipient')
      return null
    }
    if (seen.has(key)) {
      continue
    }
    seen.add(key)
    recipients.push(address)
  }
  if (recipients.length === 0) {
    editorError.value = t('mail.settings.forwardingRecipientsRequired')
    return null
  }
  if (recipients.length > maxRecipients) {
    editorError.value = t('mail.settings.forwardingTooManyRecipients', { max: maxRecipients })
    return null
  }
  draft.matchSubject = subject
  draft.recipients = recipients.join(', ')
  return recipients
}

async function confirmEditor() {
  editorError.value = ''
  const draft = editorDraft.value
  if (validateDraft(draft) === null) {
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
      err instanceof Error ? err.message : t('mail.settings.forwardingSaveFailed')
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
    error.value = err instanceof Error ? err.message : t('mail.settings.forwardingSaveFailed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
    <div class="mb-5 flex items-start justify-between gap-3">
      <div>
        <h2 class="text-base font-semibold">{{ t('mail.settings.forwarding') }}</h2>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.forwardingHelp') }}
        </p>
        <p class="mt-1 text-xs leading-5 text-content-3">
          {{ t('mail.settings.forwardingAutoSaveHint') }}
        </p>
      </div>
      <button
        type="button"
        :disabled="busy || rules.length >= maxRules"
        class="shrink-0 rounded-full border border-line px-4 py-1.5 text-xs font-medium text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
        @click="openAdd"
      >
        {{ t('mail.settings.forwardingAdd') }}
      </button>
    </div>

    <p v-if="!loaded" class="text-sm text-content-3">{{ t('common.loading') }}</p>
    <p
      v-else-if="rules.length === 0"
      class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-sm text-content-3"
    >
      {{ t('mail.settings.forwardingEmpty') }}
    </p>

    <div class="space-y-3">
      <div
        v-for="(rule, index) in rules"
        :key="rule.key"
        class="rounded-xl border border-line bg-page p-4"
      >
        <div class="flex items-start justify-between gap-3">
          <div class="min-w-0 flex-1">
            <p class="text-sm font-medium">
              {{ rule.matchSubject || t('mail.settings.forwardingAllMail') }}
            </p>
            <p class="mt-1 break-words text-xs text-content-3">{{ rule.recipients }}</p>
          </div>
          <div class="flex shrink-0 items-center gap-1">
            <button
              type="button"
              :disabled="busy"
              class="rounded-lg px-2 py-1 text-xs text-content-2 transition-colors hover:bg-surface hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
              @click="openEdit(index)"
            >
              {{ t('mail.settings.forwardingEdit') }}
            </button>
            <button
              type="button"
              :disabled="busy"
              class="rounded-lg px-2 py-1 text-xs text-red-500 transition-colors hover:bg-red-50 dark:hover:bg-red-950/30 disabled:cursor-not-allowed disabled:opacity-50"
              @click="removeRule(index)"
            >
              {{ t('mail.settings.forwardingRemove') }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <p v-if="error" class="mt-3 text-xs text-red-500">{{ error }}</p>
    <p v-if="busy" class="mt-3 text-xs text-content-3">{{ t('common.saving') }}</p>
    <p v-if="notice" class="mt-3 text-xs text-primary">{{ notice }}</p>
    <p class="mt-3 text-xs text-content-3">{{ t('mail.settings.forwardingOutboundHint') }}</p>

    <div
      v-if="editorOpen"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="closeEditor"
    >
      <div
        role="dialog"
        aria-modal="true"
        :aria-label="editorIndex === null ? t('mail.settings.forwardingAdd') : t('mail.settings.forwardingEdit')"
        class="max-h-[90vh] w-full max-w-lg overflow-y-auto rounded-2xl bg-surface p-6 shadow-lg"
      >
        <h2 class="text-base font-semibold">
          {{ editorIndex === null ? t('mail.settings.forwardingAdd') : t('mail.settings.forwardingEdit') }}
        </h2>

        <div class="mt-5 space-y-4">
          <div>
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.forwardingSubject') }}
            </label>
            <input
              v-model="editorDraft.matchSubject"
              type="text"
              :placeholder="t('mail.settings.forwardingSubjectPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
            />
          </div>
          <div>
            <label class="mb-1.5 block text-sm text-content-2">
              {{ t('mail.settings.forwardingRecipients') }}
            </label>
            <textarea
              v-model="editorDraft.recipients"
              rows="3"
              :placeholder="t('mail.settings.forwardingRecipientsPlaceholder')"
              class="w-full rounded-lg border border-line bg-page px-3 py-2 text-sm outline-none transition-colors focus:border-primary"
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

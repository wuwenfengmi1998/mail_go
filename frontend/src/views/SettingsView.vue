<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
  getForwardingRules,
  updateLanguage,
  updatePassword,
  updateForwardingRules,
  type ForwardingRuleInput,
} from '@/api/auth'
import QuotaBar from '@/components/common/QuotaBar.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import AutoReplyRules from '@/components/settings/AutoReplyRules.vue'
import { applyUserLanguage, setLocale } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { formatBytes } from '@/utils/format'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const language = ref(auth.user?.language ?? 'auto')
const languageNotice = ref('')
const languageError = ref('')

const oldPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const passwordBusy = ref(false)
const passwordError = ref('')
const passwordNotice = ref('')

const maxForwardingRules = 20
const maxForwardingRecipients = 20
const maxForwardingSubject = 255
interface ForwardingRuleDraft {
  matchSubject: string
  recipients: string
}
const forwardingRules = ref<ForwardingRuleDraft[]>([])
const forwardingLoaded = ref(false)
const forwardingBusy = ref(false)
const forwardingError = ref('')
const forwardingNotice = ref('')

const forced = computed(() => route.query.force === '1' || auth.mustChangePassword)

function toDrafts(items: { match_subject: string; recipients: string[] }[]): ForwardingRuleDraft[] {
  return items.map((rule) => ({
    matchSubject: rule.match_subject,
    recipients: rule.recipients.join(', '),
  }))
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

async function loadForwardingRules() {
  forwardingError.value = ''
  try {
    const response = await getForwardingRules()
    forwardingRules.value = toDrafts(response.items)
  } catch (err) {
    forwardingError.value =
      err instanceof Error ? err.message : t('mail.settings.forwardingLoadFailed')
  } finally {
    forwardingLoaded.value = true
  }
}

function addForwardingRule() {
  if (forwardingRules.value.length >= maxForwardingRules) {
    return
  }
  forwardingRules.value.push({ matchSubject: '', recipients: '' })
}

function removeForwardingRule(index: number) {
  forwardingRules.value.splice(index, 1)
}

async function saveForwardingRules() {
  forwardingError.value = ''
  forwardingNotice.value = ''
  if (forwardingRules.value.length > maxForwardingRules) {
    forwardingError.value = t('mail.settings.forwardingTooManyRules', {
      max: maxForwardingRules,
    })
    return
  }

  const payload: ForwardingRuleInput[] = []
  for (const rule of forwardingRules.value) {
    const subject = rule.matchSubject.trim()
    if ([...subject].length > maxForwardingSubject) {
      forwardingError.value = t('mail.settings.forwardingSubjectTooLong', {
        max: maxForwardingSubject,
      })
      return
    }
    const recipients: string[] = []
    const seen = new Set<string>()
    for (const address of splitRecipients(rule.recipients)) {
      if (!isEmailAddress(address)) {
        forwardingError.value = t('mail.settings.forwardingInvalidRecipient', { email: address })
        return
      }
      const key = address.toLowerCase()
      if (key === auth.email.toLowerCase()) {
        forwardingError.value = t('mail.settings.forwardingSelfRecipient')
        return
      }
      if (seen.has(key)) {
        continue
      }
      seen.add(key)
      recipients.push(address)
    }
    if (recipients.length === 0) {
      forwardingError.value = t('mail.settings.forwardingRecipientsRequired')
      return
    }
    if (recipients.length > maxForwardingRecipients) {
      forwardingError.value = t('mail.settings.forwardingTooManyRecipients', {
        max: maxForwardingRecipients,
      })
      return
    }
    payload.push({ match_subject: subject, recipients })
  }

  forwardingBusy.value = true
  try {
    const response = await updateForwardingRules(payload)
    forwardingRules.value = toDrafts(response.items)
    forwardingNotice.value = t('mail.settings.forwardingSaved')
  } catch (err) {
    forwardingError.value =
      err instanceof Error ? err.message : t('mail.settings.forwardingSaveFailed')
  } finally {
    forwardingBusy.value = false
  }
}

onMounted(loadForwardingRules)

async function saveLanguage() {
  languageNotice.value = ''
  languageError.value = ''
  try {
    await updateLanguage(language.value)
    if (auth.user) {
      auth.applyProfile({ ...auth.user, language: language.value })
    }
    if (language.value === 'auto') {
      applyUserLanguage('auto')
    } else if (language.value === 'zh') {
      setLocale('zh-CN')
    } else if (language.value === 'ja') {
      setLocale('ja-JP')
    } else {
      setLocale('en-US')
    }
    languageNotice.value = t('mail.settings.languageSaved')
  } catch (err) {
    languageError.value = err instanceof Error ? err.message : t('mail.settings.languageSaveFailed')
  }
}

async function changePassword() {
  passwordError.value = ''
  passwordNotice.value = ''
  if (!oldPassword.value) {
    passwordError.value = t('mail.settings.currentPasswordWrong')
    return
  }
  if (!newPassword.value) {
    passwordError.value = t('mail.settings.newPasswordRequired')
    return
  }
  if (newPassword.value.length < 8) {
    passwordError.value = t('mail.settings.passwordTooShort')
    return
  }
  if (newPassword.value !== confirmPassword.value) {
    passwordError.value = t('mail.settings.passwordMismatch')
    return
  }
  passwordBusy.value = true
  try {
    await updatePassword({
      old_password: oldPassword.value,
      new_password: newPassword.value,
      confirm_password: confirmPassword.value,
    })
    oldPassword.value = ''
    newPassword.value = ''
    confirmPassword.value = ''
    await auth.restore()
    passwordNotice.value = t('mail.settings.passwordChanged')
    if (forced.value) {
      await router.push({ name: 'folder', params: { name: 'INBOX' } })
    }
  } catch (err) {
    passwordError.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    passwordBusy.value = false
  }
}
</script>

<template>
  <MailLayout>
    <div class="mx-auto max-w-3xl space-y-4">
      <p
        v-if="forced"
        class="rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-700 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300"
      >
        {{ t('mail.settings.forceChangeWarning') }}
      </p>

      <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
        <h1 class="mb-5 text-base font-semibold">{{ t('mail.settings.account') }}</h1>
        <div class="flex items-center gap-4">
          <UserAvatar :name="auth.email" size-class="h-14 w-14 text-xl" />
          <div class="min-w-0">
            <p class="truncate text-base font-semibold">{{ auth.email }}</p>
            <p class="mt-1 text-xs text-content-3">
              {{ t('mail.settings.usedOf', {
                used: formatBytes(auth.user?.used_bytes ?? 0),
                quota: formatBytes(auth.user?.quota_bytes ?? 0),
              }) }}
              <template v-if="auth.isAdmin"> · {{ t('mail.settings.admin') }}</template>
            </p>
          </div>
        </div>
        <div class="mt-5">
          <QuotaBar :used="auth.user?.used_bytes ?? 0" :quota="auth.user?.quota_bytes ?? 0" />
        </div>
      </section>

      <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
        <h2 class="mb-5 text-base font-semibold">{{ t('mail.settings.language') }}</h2>
        <div class="max-w-sm space-y-3">
          <select
            v-model="language"
            class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
          >
            <option value="auto">{{ t('mail.settings.languageAuto') }}</option>
            <option value="zh">中文</option>
            <option value="ja">日本語</option>
            <option value="en">English</option>
          </select>
          <p v-if="languageError" class="text-xs text-red-500">{{ languageError }}</p>
          <p v-if="languageNotice" class="text-xs text-primary">{{ languageNotice }}</p>
          <button
            type="button"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
            @click="saveLanguage"
          >
            {{ t('common.save') }}
          </button>
        </div>
      </section>

      <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
        <div class="mb-5 flex items-start justify-between gap-3">
          <div>
            <h2 class="text-base font-semibold">{{ t('mail.settings.forwarding') }}</h2>
            <p class="mt-1 text-xs leading-5 text-content-3">
              {{ t('mail.settings.forwardingHelp') }}
            </p>
          </div>
          <button
            type="button"
            :disabled="forwardingRules.length >= maxForwardingRules"
            class="shrink-0 rounded-full border border-line px-4 py-1.5 text-xs font-medium text-content-2 transition-colors hover:border-primary hover:text-primary disabled:cursor-not-allowed disabled:opacity-50"
            @click="addForwardingRule"
          >
            {{ t('mail.settings.forwardingAdd') }}
          </button>
        </div>

        <p v-if="!forwardingLoaded" class="text-sm text-content-3">
          {{ t('common.loading') }}
        </p>
        <p
          v-else-if="forwardingRules.length === 0"
          class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-sm text-content-3"
        >
          {{ t('mail.settings.forwardingEmpty') }}
        </p>

        <div class="space-y-3">
          <div
            v-for="(rule, index) in forwardingRules"
            :key="index"
            class="rounded-xl border border-line bg-page p-4"
          >
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0 flex-1 space-y-3">
                <div>
                  <label class="mb-1.5 block text-xs text-content-2">
                    {{ t('mail.settings.forwardingSubject') }}
                  </label>
                  <input
                    v-model="rule.matchSubject"
                    type="text"
                    :placeholder="t('mail.settings.forwardingSubjectPlaceholder')"
                    class="h-9 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors focus:border-primary"
                  />
                </div>
                <div>
                  <label class="mb-1.5 block text-xs text-content-2">
                    {{ t('mail.settings.forwardingRecipients') }}
                  </label>
                  <textarea
                    v-model="rule.recipients"
                    rows="2"
                    :placeholder="t('mail.settings.forwardingRecipientsPlaceholder')"
                    class="w-full rounded-lg border border-line bg-page px-3 py-2 text-sm outline-none transition-colors focus:border-primary"
                  />
                </div>
              </div>
              <button
                type="button"
                class="shrink-0 rounded-lg px-2 py-1 text-xs text-red-500 transition-colors hover:bg-red-50 dark:hover:bg-red-950/30"
                @click="removeForwardingRule(index)"
              >
                {{ t('mail.settings.forwardingRemove') }}
              </button>
            </div>
          </div>
        </div>

        <p v-if="forwardingError" class="mt-3 text-xs text-red-500">{{ forwardingError }}</p>
        <p v-if="forwardingNotice" class="mt-3 text-xs text-primary">{{ forwardingNotice }}</p>

        <div class="mt-4 flex flex-wrap items-center gap-3">
          <button
            type="button"
            :disabled="forwardingBusy"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:opacity-60"
            @click="saveForwardingRules"
          >
            {{ forwardingBusy ? t('common.saving') : t('mail.settings.forwardingSave') }}
          </button>
          <p class="text-xs text-content-3">{{ t('mail.settings.forwardingOutboundHint') }}</p>
        </div>
      </section>

      <AutoReplyRules />

      <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
        <h2 class="mb-5 text-base font-semibold">{{ t('mail.settings.password') }}</h2>
        <form class="max-w-sm space-y-3" @submit.prevent="changePassword">
          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('mail.settings.currentPassword') }}</label>
            <input
              v-model="oldPassword"
              type="password"
              autocomplete="current-password"
              :placeholder="t('mail.settings.currentPasswordPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
            />
          </div>
          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('mail.settings.newPassword') }}</label>
            <input
              v-model="newPassword"
              type="password"
              autocomplete="new-password"
              :placeholder="t('mail.settings.newPasswordPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
            />
          </div>
          <div>
            <label class="mb-1.5 block text-sm text-content-2">{{ t('mail.settings.confirmPassword') }}</label>
            <input
              v-model="confirmPassword"
              type="password"
              autocomplete="new-password"
              :placeholder="t('mail.settings.confirmPasswordPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
            />
          </div>
          <p v-if="passwordError" class="text-xs text-red-500">{{ passwordError }}</p>
          <p v-if="passwordNotice" class="text-xs text-primary">{{ passwordNotice }}</p>
          <button
            type="submit"
            :disabled="passwordBusy"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:opacity-60"
          >
            {{ passwordBusy ? t('common.saving') : t('mail.settings.savePassword') }}
          </button>
        </form>
      </section>

      <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
        <h2 class="mb-3 text-base font-semibold">{{ t('mail.settings.help') }}</h2>
        <p class="text-sm leading-7 text-content-2">
          {{ t('mail.settings.clientHelp') }}<br />
          {{ t('mail.settings.imapServer', {
            domain: auth.user?.domain.name ?? '',
            port: 143,
            sslPort: 993,
          }) }}<br />
          {{ t('mail.settings.smtpServer', {
            domain: auth.user?.domain.name ?? '',
            port: 587,
            sslPort: 465,
          }) }}
        </p>
      </section>
    </div>
  </MailLayout>
</template>

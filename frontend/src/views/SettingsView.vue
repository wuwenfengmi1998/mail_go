<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { updateLanguage, updatePassword } from '@/api/auth'
import QuotaBar from '@/components/common/QuotaBar.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import MailLayout from '@/components/layout/MailLayout.vue'
import AutoReplyRules from '@/components/settings/AutoReplyRules.vue'
import AutoClassifyRules from '@/components/settings/AutoClassifyRules.vue'
import EmailSignature from '@/components/settings/EmailSignature.vue'
import ForwardingRules from '@/components/settings/ForwardingRules.vue'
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

const forced = computed(() => route.query.force === '1' || auth.mustChangePassword)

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

      <EmailSignature />

      <ForwardingRules />

      <AutoReplyRules />

      <AutoClassifyRules />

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

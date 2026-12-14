<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, RouterLink } from 'vue-router'
import { ApiError } from '@/api/http'
import BrandLogo from '@/components/common/BrandLogo.vue'
import LanguageSwitcher from '@/components/layout/LanguageSwitcher.vue'
import ThemeSwitcher from '@/components/layout/ThemeSwitcher.vue'
import { useAuthStore } from '@/stores/auth'
import { useSiteStore } from '@/stores/site'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const site = useSiteStore()

const email = ref('')
const password = ref('')
const ldapUsername = ref('')
const ldapPassword = ref('')
const ldapOpen = ref(false)
const submitting = ref(false)
const submitError = ref('')

const oauthProvider = computed(() => {
  const provider = site.site.oauth2_provider
  if (provider === 'google') return 'Google'
  if (provider === 'github') return 'GitHub'
  return 'OAuth2'
})

const sessionExpired = computed(() => route.query.expired === '1')
const oauthError = computed(() => {
  const value = route.query.error
  if (typeof value !== 'string') return ''
  switch (value) {
    case 'oauth_state':
      return t('auth.errors.oauthState')
    case 'user_not_provisioned':
      return t('auth.errors.userNotProvisioned')
    case 'account_disabled':
      return t('auth.errors.accountDisabled')
    case 'session_failed':
      return t('auth.errors.network')
    default:
      return t('auth.errors.oauthFailed')
  }
})

function localizedError(error: unknown): string {
  if (!(error instanceof ApiError)) {
    return t('auth.errors.network')
  }
  if (error.code === 'banned') {
    return t('auth.errors.banned')
  }
  if (error.status === 401) {
    return error.message || t('auth.errors.invalidCredentials')
  }
  return error.message || t('auth.errors.network')
}

async function submit() {
  submitError.value = ''
  if (!email.value.trim() || !password.value) {
    submitError.value = t('auth.errors.required')
    return
  }
  submitting.value = true
  try {
    await auth.login(email.value.trim(), password.value)
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : null
    await router.push(redirect ?? { name: 'folder', params: { name: 'INBOX' } })
  } catch (error) {
    submitError.value = localizedError(error)
  } finally {
    submitting.value = false
  }
}

async function submitLdap() {
  submitError.value = ''
  if (!ldapUsername.value || !ldapPassword.value) {
    submitError.value = t('auth.errors.required')
    return
  }
  submitting.value = true
  try {
    await auth.ldapLogin(ldapUsername.value, ldapPassword.value)
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : null
    await router.push(redirect ?? { name: 'folder', params: { name: 'INBOX' } })
  } catch (error) {
    submitError.value = localizedError(error)
  } finally {
    submitting.value = false
  }
}

void site.load()
</script>

<template>
  <div class="flex min-h-screen flex-col bg-page">
    <header class="px-6 py-5">
      <RouterLink
        :to="{ name: 'login' }"
        class="inline-flex items-center gap-2 text-xl font-bold text-accent"
      >
        <span class="grid h-8 w-8 place-items-center rounded-lg bg-accent p-1 text-on-primary">
          <BrandLogo />
        </span>
        <span>{{ site.site.name }}</span>
      </RouterLink>
    </header>

    <main class="flex flex-1 items-start justify-center px-4 pb-16 sm:items-center sm:pb-24">
      <div class="w-full max-w-md rounded-2xl bg-surface p-8 shadow-sm ring-1 ring-line">
        <h1 class="text-xl font-semibold">{{ t('auth.loginTitle') }}</h1>
        <p class="mt-1 text-sm text-content-3">{{ t('auth.loginSubtitle') }}</p>

        <p
          v-if="sessionExpired"
          class="mt-4 rounded-lg bg-primary/10 px-3 py-2 text-xs text-primary"
        >
          {{ t('auth.sessionExpired') }}
        </p>
        <p
          v-if="oauthError"
          class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
        >
          {{ oauthError }}
        </p>

        <form class="mt-6 space-y-4" novalidate @submit.prevent="submit">
          <div>
            <label for="email" class="mb-1.5 block text-sm text-content-2">
              {{ t('auth.email') }}
            </label>
            <input
              id="email"
              v-model="email"
              type="email"
              autocomplete="username"
              :placeholder="t('auth.emailPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors placeholder:text-content-3 focus:border-primary"
            />
          </div>
          <div>
            <label for="password" class="mb-1.5 block text-sm text-content-2">
              {{ t('auth.password') }}
            </label>
            <input
              id="password"
              v-model="password"
              type="password"
              autocomplete="current-password"
              :placeholder="t('auth.passwordPlaceholder')"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none transition-colors placeholder:text-content-3 focus:border-primary"
            />
          </div>

          <p
            v-if="submitError"
            class="rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
          >
            {{ submitError }}
          </p>

          <button
            type="submit"
            :disabled="submitting"
            class="h-10 w-full rounded-full bg-primary text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
          >
            {{ submitting ? t('auth.loggingIn') : t('auth.login') }}
          </button>
        </form>

        <template v-if="site.site.ldap_enabled || site.site.oauth2_enabled">
          <div class="my-5 flex items-center gap-3 text-xs text-content-3">
            <span class="h-px flex-1 bg-line" />
            {{ t('auth.or') }}
            <span class="h-px flex-1 bg-line" />
          </div>

          <button
            v-if="site.site.ldap_enabled"
            type="button"
            class="h-10 w-full rounded-full border border-line text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
            @click="ldapOpen = !ldapOpen"
          >
            {{ t('auth.ldapLogin') }}
          </button>

          <form
            v-if="site.site.ldap_enabled && ldapOpen"
            class="mt-4 space-y-3 rounded-xl border border-line bg-page/40 p-4"
            @submit.prevent="submitLdap"
          >
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('auth.ldapUsername') }}</label>
              <input
                v-model="ldapUsername"
                type="text"
                autocomplete="username"
                class="h-10 w-full rounded-lg border border-line bg-surface px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('auth.ldapPassword') }}</label>
              <input
                v-model="ldapPassword"
                type="password"
                autocomplete="current-password"
                class="h-10 w-full rounded-lg border border-line bg-surface px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <button
              type="submit"
              :disabled="submitting"
              class="h-10 w-full rounded-full bg-content-1 text-sm font-medium text-surface transition-opacity hover:opacity-90 disabled:opacity-60"
            >
              {{ t('auth.ldapLogin') }}
            </button>
          </form>

          <a
            v-if="site.site.oauth2_enabled"
            href="/auth/oauth2"
            class="mt-3 flex h-10 w-full items-center justify-center rounded-full border border-primary text-sm font-medium text-primary transition-colors hover:bg-primary/10"
          >
            {{ t('auth.oauthLogin', { provider: oauthProvider }) }}
          </a>
        </template>
      </div>
    </main>

    <footer
      class="flex flex-wrap items-center justify-center gap-x-5 gap-y-2 border-t border-line px-4 py-3"
    >
      <ThemeSwitcher />
      <LanguageSwitcher />
    </footer>
  </div>
</template>

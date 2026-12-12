<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { getBanStatus } from '@/api/auth'
import type { BanInfo } from '@/api/http'
import BrandLogo from '@/components/common/BrandLogo.vue'
import LanguageSwitcher from '@/components/layout/LanguageSwitcher.vue'
import ThemeSwitcher from '@/components/layout/ThemeSwitcher.vue'
import { useAuthStore } from '@/stores/auth'
import { useSiteStore } from '@/stores/site'
import { formatDateTime } from '@/utils/format'

const { t, locale } = useI18n()
const auth = useAuthStore()
const site = useSiteStore()

const ban = ref<BanInfo | null>(auth.banned)
const loading = ref(false)

const expiresText = computed(() => {
  if (!ban.value) return '—'
  return formatDateTime(ban.value.expires_at, locale.value, site.site.timezone, false)
})

onMounted(async () => {
  void site.load()
  if (!ban.value) {
    loading.value = true
    try {
      const status = await getBanStatus()
      if (status.banned && status.ban) {
        ban.value = status.ban
        auth.setBanned(status.ban)
      }
    } catch {
      // 忽略：无封禁信息时展示通用提示
    } finally {
      loading.value = false
    }
  }
})
</script>

<template>
  <div class="flex min-h-screen flex-col bg-page">
    <header class="px-6 py-5">
      <span class="inline-flex items-center gap-2 text-xl font-bold text-accent">
        <span class="grid h-8 w-8 place-items-center rounded-lg bg-accent p-1 text-on-primary">
          <BrandLogo />
        </span>
        <span>{{ site.site.name }}</span>
      </span>
    </header>

    <main class="flex flex-1 items-start justify-center px-4 pb-16 sm:items-center">
      <div class="w-full max-w-lg rounded-2xl bg-surface p-8 shadow-sm ring-1 ring-line">
        <div class="mx-auto mb-4 grid h-14 w-14 place-items-center rounded-full bg-red-500/10 text-red-500">
          <svg class="h-7 w-7" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="10" />
            <path d="m4.9 4.9 14.2 14.2" />
          </svg>
        </div>
        <h1 class="text-center text-xl font-semibold">{{ t('auth.banned.title') }}</h1>
        <p class="mt-1 text-center text-sm text-content-3">{{ t('auth.banned.subtitle') }}</p>

        <p v-if="loading" class="mt-6 text-center text-sm text-content-3">{{ t('common.loading') }}</p>

        <template v-else>
          <p class="mt-5 rounded-lg bg-page px-4 py-3 text-sm leading-relaxed text-content-2">
            {{ ban?.reason || t('auth.banned.description') }}
          </p>

          <dl v-if="ban" class="mt-4 space-y-2 text-sm">
            <div class="flex justify-between gap-4 border-b border-line py-2">
              <dt class="text-content-3">{{ t('auth.banned.ip') }}</dt>
              <dd class="font-mono text-content-1">{{ ban.ip_address }}</dd>
            </div>
            <div class="flex justify-between gap-4 border-b border-line py-2">
              <dt class="text-content-3">{{ t('auth.banned.level') }}</dt>
              <dd>{{ ban.ban_count ? t('auth.banned.levelValue', { count: ban.ban_count }) : '—' }}</dd>
            </div>
            <div class="flex justify-between gap-4 border-b border-line py-2">
              <dt class="text-content-3">{{ t('auth.banned.failCount') }}</dt>
              <dd>{{ t('auth.banned.failCountValue', { count: ban.fail_count }) }}</dd>
            </div>
            <div class="flex justify-between gap-4 py-2">
              <dt class="text-content-3">{{ t('auth.banned.expiresAt') }}</dt>
              <dd>{{ expiresText }}</dd>
            </div>
          </dl>

          <RouterLink
            :to="{ name: 'login' }"
            class="mt-6 flex h-10 items-center justify-center rounded-full bg-primary text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
          >
            {{ t('auth.banned.backToLogin') }}
          </RouterLink>
        </template>
      </div>
    </main>

    <footer class="flex items-center justify-center gap-5 border-t border-line px-4 py-3">
      <ThemeSwitcher />
      <LanguageSwitcher />
    </footer>
  </div>
</template>

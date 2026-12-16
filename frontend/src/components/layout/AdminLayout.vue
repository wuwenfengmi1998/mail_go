<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, RouterView, useRoute } from 'vue-router'

interface AdminMenuItem {
  name: string
  labelKey: string
  iconPaths: string[]
}

const { t } = useI18n()
const route = useRoute()

const menuItems: AdminMenuItem[] = [
  {
    name: 'admin-dashboard',
    labelKey: 'admin.nav.dashboard',
    iconPaths: ['M3 3h7v7H3z', 'M14 3h7v7h-7z', 'M3 14h7v7H3z', 'M14 14h7v7h-7z'],
  },
  {
    name: 'admin-domains',
    labelKey: 'admin.nav.domains',
    iconPaths: [
      'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20z',
      'M2 12h20',
      'M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z',
    ],
  },
  {
    name: 'admin-users',
    labelKey: 'admin.nav.users',
    iconPaths: [
      'M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2',
      'M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8z',
      'M22 21v-2a4 4 0 0 0-3-3.87',
      'M16 3.13a4 4 0 0 1 0 7.75',
    ],
  },
  {
    name: 'admin-mails',
    labelKey: 'admin.nav.mails',
    iconPaths: [
      'M4 4h16a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z',
      'm22 6-10 7L2 6',
    ],
  },
  {
    name: 'admin-files',
    labelKey: 'admin.nav.files',
    iconPaths: [
      'M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z',
      'M14 2v6h6',
    ],
  },
  {
    name: 'admin-outbound',
    labelKey: 'admin.nav.outbound',
    iconPaths: ['m22 2-7 20-4-9-9-4 20-7z', 'M22 2 11 13'],
  },
  {
    name: 'admin-protocol-logs',
    labelKey: 'admin.nav.protocolLogs',
    iconPaths: ['M8 6h13', 'M8 12h13', 'M8 18h13', 'M3 6h.01', 'M3 12h.01', 'M3 18h.01'],
  },
  {
    name: 'admin-unmatched-mails',
    labelKey: 'admin.nav.unmatchedMails',
    iconPaths: ['M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20z', 'M12 8v5', 'M12 16h.01'],
  },
  {
    name: 'admin-connections',
    labelKey: 'admin.nav.connections',
    iconPaths: [
      'M9 12h6',
      'M12 9v6',
      'M5 7a3 3 0 0 1 3-3h8a3 3 0 0 1 3 3v10a3 3 0 0 1-3 3H8a3 3 0 0 1-3-3z',
    ],
  },
  {
    name: 'admin-bans',
    labelKey: 'admin.nav.bans',
    iconPaths: [
      'M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z',
      'm9 9 6 6',
      'm15 9-6 6',
    ],
  },
  {
    name: 'admin-avatar-settings',
    labelKey: 'admin.nav.avatarSettings',
    iconPaths: [
      'M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2',
      'M12 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8z',
    ],
  },
]

const COLLAPSED_KEY = 'mailgo-admin-nav-collapsed'
const collapsed = ref(localStorage.getItem(COLLAPSED_KEY) === '1')

watch(collapsed, (value) => {
  localStorage.setItem(COLLAPSED_KEY, value ? '1' : '0')
})

const currentTitle = computed(() => {
  const item = menuItems.find((entry) => entry.name === route.name)
  return item ? t(item.labelKey) : t('admin.title')
})
</script>

<template>
  <div class="mx-auto w-full max-w-[1600px] px-4 py-6">
    <header class="mb-5 flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold">{{ t('admin.title') }}</h1>
        <p class="mt-1 text-sm text-content-3">{{ t('admin.subtitle') }} · {{ currentTitle }}</p>
      </div>
      <RouterLink
        :to="{ name: 'folder', params: { name: 'INBOX' } }"
        class="flex h-9 items-center rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary"
      >
        {{ t('admin.nav.backToMailbox') }}
      </RouterLink>
    </header>

    <div
      class="grid gap-5 transition-[grid-template-columns] duration-200 ease-out"
      :class="collapsed ? 'lg:grid-cols-[64px_1fr]' : 'lg:grid-cols-[220px_1fr]'"
    >
      <nav class="flex flex-wrap gap-2 lg:sticky lg:top-4 lg:flex-col lg:self-start lg:gap-1">
        <button
          type="button"
          class="hidden shrink-0 items-center gap-2.5 rounded-lg px-4 py-2 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary lg:flex lg:shrink"
          :class="collapsed ? 'lg:justify-center lg:px-0' : ''"
          :aria-label="t(collapsed ? 'admin.nav.expandNav' : 'admin.nav.collapseNav')"
          :title="t(collapsed ? 'admin.nav.expandNav' : 'admin.nav.collapseNav')"
          @click="collapsed = !collapsed"
        >
          <svg class="h-[18px] w-[18px] shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="3" width="18" height="18" rx="2" />
            <path d="M9 3v18" />
            <path :d="collapsed ? 'm14 9 3 3-3 3' : 'm17 9-3 3 3 3'" />
          </svg>
          <span class="truncate" :class="collapsed ? 'lg:hidden' : ''">
            {{ t(collapsed ? 'admin.nav.expandNav' : 'admin.nav.collapseNav') }}
          </span>
        </button>

        <div class="hidden lg:my-1 lg:block lg:h-px lg:bg-line" aria-hidden="true" />

        <RouterLink
          v-for="item in menuItems"
          :key="item.name"
          :to="{ name: item.name }"
          :title="collapsed ? t(item.labelKey) : undefined"
          :aria-label="t(item.labelKey)"
          class="flex shrink-0 items-center gap-2.5 rounded-lg px-4 py-2 text-sm transition-colors lg:shrink"
          :class="[
            route.name === item.name
              ? 'bg-primary/10 font-medium text-primary'
              : 'text-content-2 hover:bg-page hover:text-primary',
            collapsed ? 'lg:justify-center lg:px-0' : '',
          ]"
        >
          <svg class="h-[18px] w-[18px] shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path v-for="(path, index) in item.iconPaths" :key="index" :d="path" />
          </svg>
          <span class="truncate" :class="collapsed ? 'lg:hidden' : ''">
            {{ t(item.labelKey) }}
          </span>
        </RouterLink>
      </nav>

      <div class="min-w-0">
        <RouterView />
      </div>
    </div>
  </div>
</template>

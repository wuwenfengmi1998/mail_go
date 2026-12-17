<script setup lang="ts">
import { onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import FolderNav from '@/components/mail/FolderNav.vue'
import { useAuthStore } from '@/stores/auth'
import { useFoldersStore } from '@/stores/folders'

const route = useRoute()
const { t } = useI18n()
const auth = useAuthStore()
const folders = useFoldersStore()

const pimLinks = [
  {
    name: 'contacts',
    labelKey: 'contacts.title',
    iconPaths: [
      'M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2',
      'M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8z',
      'M22 21v-2a4 4 0 0 0-3-3.87',
      'M16 3.13a4 4 0 0 1 0 7.75',
    ],
  },
  {
    name: 'calendar',
    labelKey: 'calendar.title',
    iconPaths: [
      'M8 2v4',
      'M16 2v4',
      'M3 10h18',
      'M5 4h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z',
    ],
  },
  {
    name: 'todos',
    labelKey: 'todos.title',
    iconPaths: [
      'M9 11l3 3L22 4',
      'M21 12v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11',
    ],
  },
]

onMounted(() => {
  // 每次进入邮箱页面都刷新文件夹统计（未读数/总数可能已被其他客户端改变）
  void folders.load(true)
})

watch(
  () => route.params.name,
  () => {
    void folders.load(true)
  },
)
</script>

<template>
  <div class="mx-auto flex w-full max-w-[1600px] gap-5 px-3 pb-24 pt-4 sm:px-4 lg:px-5 lg:pb-6">
    <aside class="hidden w-56 shrink-0 lg:block">
      <div class="sticky top-[72px] space-y-3">
        <RouterLink
          :to="{ name: 'compose' }"
          class="flex h-10 items-center justify-center gap-2 rounded-full bg-primary text-sm font-medium text-on-primary shadow-sm transition-colors hover:bg-primary-hover"
        >
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
            <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
          </svg>
          {{ t('header.compose') }}
        </RouterLink>

        <div class="rounded-2xl border border-line bg-surface p-2.5 shadow-sm">
          <FolderNav :active-name="String(route.params.name ?? '')" />
          <div class="mt-2 space-y-0.5 border-t border-line pt-2">
            <RouterLink
              v-for="link in pimLinks"
              :key="link.name"
              :to="{ name: link.name }"
              class="flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm transition-colors"
              :class="
                route.name === link.name
                  ? 'bg-primary/10 font-medium text-primary'
                  : 'text-content-2 hover:bg-page hover:text-primary'
              "
            >
              <svg class="h-4.5 w-4.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path v-for="(path, index) in link.iconPaths" :key="index" :d="path" />
              </svg>
              {{ t(link.labelKey) }}
            </RouterLink>
          </div>
          <div v-if="auth.isAdmin" class="mt-2 border-t border-line pt-2">
            <RouterLink
              :to="{ name: 'admin-dashboard' }"
              class="flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm transition-colors"
              :class="
                route.name === 'admin-dashboard'
                  ? 'bg-primary/10 font-medium text-primary'
                  : 'text-content-2 hover:bg-page hover:text-primary'
              "
            >
              <svg class="h-4.5 w-4.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
              </svg>
              {{ t('header.admin') }}
            </RouterLink>
          </div>
        </div>
      </div>
    </aside>

    <div class="min-w-0 flex-1">
      <slot />
    </div>
  </div>

  <nav
    class="fixed inset-x-0 bottom-0 z-40 border-t border-line bg-surface px-1 pb-[env(safe-area-inset-bottom)] shadow-[0_-2px_8px_rgba(0,0,0,0.04)] lg:hidden"
  >
    <div class="flex items-center gap-1">
      <FolderNav :active-name="String(route.params.name ?? '')" mobile />
      <RouterLink
        :to="{ name: 'compose' }"
        :aria-label="t('header.compose')"
        class="mx-1 grid h-11 w-11 shrink-0 place-items-center rounded-full bg-primary text-on-primary shadow-md"
      >
        <svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
          <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z" />
        </svg>
      </RouterLink>
    </div>
  </nav>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import BrandLogo from '@/components/common/BrandLogo.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import { useAuthStore } from '@/stores/auth'
import { useFoldersStore } from '@/stores/folders'
import { useSiteStore } from '@/stores/site'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const folders = useFoldersStore()
const site = useSiteStore()

const keyword = ref('')
const menuOpen = ref(false)
const menuRef = ref<HTMLElement | null>(null)

const showSearch = () => route.name === 'folder'

watch(
  () => route.query.q,
  (value) => {
    keyword.value = typeof value === 'string' ? value : ''
  },
  { immediate: true },
)

function onSearchInput() {
  if (!showSearch()) {
    return
  }
  const value = keyword.value.trim()
  const query = { ...route.query }
  if (value) {
    query.q = value
  } else {
    delete query.q
  }
  void router.replace({ query })
}

function onDocumentClick(event: MouseEvent) {
  if (menuRef.value && !menuRef.value.contains(event.target as Node)) {
    menuOpen.value = false
  }
}

onMounted(() => document.addEventListener('click', onDocumentClick))
onUnmounted(() => document.removeEventListener('click', onDocumentClick))

function logout() {
  auth.logout()
  folders.reset()
  menuOpen.value = false
  void router.push({ name: 'login' })
}
</script>

<template>
  <header class="sticky top-0 z-50 border-b border-line bg-surface/95 backdrop-blur">
    <div class="mx-auto flex h-14 max-w-[1600px] items-center gap-4 px-4">
      <RouterLink
        :to="{ name: 'folder', params: { name: 'INBOX' } }"
        class="flex shrink-0 items-center gap-2 text-lg font-bold text-accent"
      >
        <span
          class="grid h-8 w-8 place-items-center rounded-lg bg-accent p-1 text-on-primary"
        >
          <BrandLogo />
        </span>
        <span>{{ site.site.name }}</span>
        <em class="hidden text-xs font-normal text-content-3 not-italic sm:inline">
          {{ t('app.mail') }}
        </em>
      </RouterLink>

      <div v-if="showSearch()" class="hidden min-w-0 flex-1 justify-center sm:flex">
        <div
          class="flex h-9 w-full max-w-md items-center overflow-hidden rounded-full border border-line bg-page"
        >
          <span class="pl-3 text-content-3">
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
              <circle cx="11" cy="11" r="7" />
              <path d="m20 20-3.5-3.5" />
            </svg>
          </span>
          <input
            v-model="keyword"
            type="search"
            autocomplete="off"
            :placeholder="t('header.searchPlaceholder')"
            class="h-full w-full bg-transparent px-3 text-sm outline-none placeholder:text-content-3"
            @input="onSearchInput"
          />
        </div>
      </div>

      <div class="ml-auto flex items-center gap-3">
        <RouterLink
          v-if="auth.isAdmin"
          :to="{ name: 'admin-dashboard' }"
          class="hidden rounded-full px-3 py-1.5 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary sm:inline-flex"
        >
          {{ t('header.admin') }}
        </RouterLink>
        <RouterLink
          :to="{ name: 'settings' }"
          class="hidden rounded-full px-3 py-1.5 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary sm:inline-flex"
        >
          {{ t('header.settings') }}
        </RouterLink>

        <div ref="menuRef" class="relative">
          <button
            type="button"
            :aria-label="t('header.userMenu')"
            :aria-expanded="menuOpen"
            class="flex items-center gap-2 rounded-full py-1 pl-1 pr-2 text-sm transition-colors hover:bg-page"
            @click="menuOpen = !menuOpen"
          >
            <UserAvatar :name="auth.email || auth.displayName" size-class="h-8 w-8 text-xs" />
            <span class="hidden max-w-44 truncate text-content-1 md:inline">
              {{ auth.email || auth.displayName }}
            </span>
            <svg
              class="h-3.5 w-3.5 text-content-3"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
              stroke-linecap="round"
              stroke-linejoin="round"
            >
              <path d="m6 9 6 6 6-6" />
            </svg>
          </button>

          <div
            v-if="menuOpen"
            class="absolute right-0 top-full mt-2 w-44 overflow-hidden rounded-xl border border-line bg-surface py-1 shadow-lg"
          >
            <RouterLink
              :to="{ name: 'settings' }"
              class="block px-4 py-2 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
              @click="menuOpen = false"
            >
              {{ t('header.settings') }}
            </RouterLink>
            <RouterLink
              v-if="auth.isAdmin"
              :to="{ name: 'admin-dashboard' }"
              class="block px-4 py-2 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
              @click="menuOpen = false"
            >
              {{ t('header.admin') }}
            </RouterLink>
            <button
              type="button"
              class="block w-full px-4 py-2 text-left text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
              @click="logout"
            >
              {{ t('header.logout') }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </header>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import BrandLogo from '@/components/common/BrandLogo.vue'
import SearchInput from '@/components/common/SearchInput.vue'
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

const showSearch = computed(() =>
  ['folder', 'mail', 'search'].includes(String(route.name)),
)

watch(
  () => [route.name, route.query.q] as const,
  ([name, value]) => {
    keyword.value =
      name === 'search' && typeof value === 'string' ? value : ''
  },
  { immediate: true },
)

function submitSearch() {
  const value = keyword.value.trim()
  if (!value) {
    return
  }
  const location = { name: 'search' as const, query: { q: value } }
  if (route.name === 'search') {
    void router.replace(location)
  } else {
    void router.push(location)
  }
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
    <div class="mx-auto flex h-14 max-w-[1600px] items-center gap-2 px-3 sm:gap-4 sm:px-4">
      <RouterLink
        :to="{ name: 'folder', params: { name: 'INBOX' } }"
        class="flex shrink-0 items-center gap-2 text-lg font-bold text-accent"
      >
        <span
          class="grid h-8 w-8 place-items-center rounded-lg bg-accent p-1 text-on-primary"
        >
          <BrandLogo />
        </span>
        <span class="hidden sm:inline">{{ site.site.name }}</span>
        <em class="hidden text-xs font-normal text-content-3 not-italic sm:inline">
          {{ t('app.mail') }}
        </em>
      </RouterLink>

      <form
        v-if="showSearch"
        class="flex min-w-0 flex-1 justify-center"
        role="search"
        @submit.prevent="submitSearch"
      >
        <SearchInput
          v-model="keyword"
          class="w-full max-w-md"
          :placeholder="t('header.searchPlaceholder')"
          :aria-label="t('common.search')"
          @submit="submitSearch"
        />
      </form>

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
              :to="{ name: 'contacts' }"
              class="block px-4 py-2 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
              @click="menuOpen = false"
            >
              {{ t('header.contacts') }}
            </RouterLink>
            <RouterLink
              :to="{ name: 'calendar' }"
              class="block px-4 py-2 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
              @click="menuOpen = false"
            >
              {{ t('header.calendar') }}
            </RouterLink>
            <RouterLink
              :to="{ name: 'todos' }"
              class="block px-4 py-2 text-sm text-content-2 transition-colors hover:bg-page hover:text-primary"
              @click="menuOpen = false"
            >
              {{ t('header.todos') }}
            </RouterLink>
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

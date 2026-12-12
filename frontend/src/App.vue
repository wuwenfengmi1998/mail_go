<script setup lang="ts">
import { computed, watch } from 'vue'
import { RouterView, useRoute } from 'vue-router'
import AppFooter from '@/components/layout/AppFooter.vue'
import AppHeader from '@/components/layout/AppHeader.vue'
import { useAuthStore } from '@/stores/auth'
import { useLiveStore } from '@/stores/live'

const route = useRoute()
const auth = useAuthStore()
const live = useLiveStore()
const isBlank = computed(() => route.meta.blank === true)

// 登录后建立 SSE 长连接，登出时关闭；EventSource 自身负责断线重连。
watch(
  () => auth.isAuthenticated,
  (authenticated) => {
    if (authenticated) {
      live.connect()
    } else {
      live.disconnect()
    }
  },
  { immediate: true },
)
</script>

<template>
  <div class="flex min-h-screen flex-col">
    <AppHeader v-if="!isBlank" />
    <main class="flex-1" :class="isBlank ? 'flex flex-col' : ''">
      <RouterView />
    </main>
    <AppFooter v-if="!isBlank" />
  </div>
</template>

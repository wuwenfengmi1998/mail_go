<script setup lang="ts">
import { computed } from 'vue'
import { RouterView, useRoute } from 'vue-router'
import AppFooter from '@/components/layout/AppFooter.vue'
import AppHeader from '@/components/layout/AppHeader.vue'

const route = useRoute()
const isBlank = computed(() => route.meta.blank === true)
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

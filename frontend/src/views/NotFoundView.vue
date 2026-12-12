<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'

const { t } = useI18n()
</script>

<template>
  <div class="mx-auto flex max-w-md flex-col items-center px-4 py-24 text-center">
    <p class="text-6xl font-bold text-content-3">404</p>
    <h1 class="mt-4 text-xl font-semibold">{{ t('notFound.title') }}</h1>
    <p class="mt-2 text-sm text-content-3">{{ t('notFound.subtitle') }}</p>
    <RouterLink
      :to="{ name: 'folder', params: { name: 'INBOX' } }"
      class="mt-6 flex h-10 items-center rounded-full bg-primary px-6 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
    >
      {{ t('notFound.backHome') }}
    </RouterLink>
  </div>
</template>

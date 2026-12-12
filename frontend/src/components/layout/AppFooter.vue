<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import LanguageSwitcher from '@/components/layout/LanguageSwitcher.vue'
import ThemeSwitcher from '@/components/layout/ThemeSwitcher.vue'

const { t } = useI18n()
</script>

<template>
  <footer class="border-t border-line bg-surface text-xs text-content-3">
    <div
      class="mx-auto flex max-w-[1600px] flex-wrap items-center justify-center gap-x-5 gap-y-1 px-4 py-2 lg:justify-between"
    >
      <p>{{ t('footer.copyright') }}</p>
      <div class="flex flex-wrap items-center justify-center gap-x-4 gap-y-1 lg:ml-auto">
        <ThemeSwitcher />
        <LanguageSwitcher />
      </div>
    </div>
  </footer>
</template>

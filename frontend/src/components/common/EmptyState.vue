<script setup lang="ts">
withDefaults(
  defineProps<{
    text: string
    icon?: string
  }>(),
  { icon: '📭' },
)
</script>

<template>
  <div class="pointer-events-none flex flex-col items-center justify-center px-4 py-20 text-center text-content-3">
    <span class="mb-3 text-5xl opacity-60">{{ icon }}</span>
    <p class="text-sm">{{ text }}</p>
  </div>
</template>

<script setup lang="ts">
defineProps<{
  label: string
  value: number | string
}>()
</script>

<template>
  <div class="rounded-xl border border-line bg-page/40 px-4 py-5 text-center">
    <p class="text-2xl font-semibold text-primary">{{ value }}</p>
    <p class="mt-1 text-xs text-content-3">{{ label }}</p>
  </div>
</template>

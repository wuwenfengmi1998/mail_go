<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  used: number
  quota: number
}>()

const percent = computed(() => {
  if (!props.quota) {
    return 0
  }
  return Math.min(100, Math.round((props.used / props.quota) * 100))
})

const tone = computed(() => {
  if (percent.value >= 100) {
    return 'bg-red-500'
  }
  if (percent.value >= 90) {
    return 'bg-orange-500'
  }
  return 'bg-primary'
})
</script>

<template>
  <div class="h-1.5 w-full overflow-hidden rounded-full bg-line">
    <div class="h-full rounded-full transition-all" :class="tone" :style="{ width: `${percent}%` }" />
  </div>
</template>

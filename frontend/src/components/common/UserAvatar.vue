<script setup lang="ts">
import { computed } from 'vue'
import { avatarStyle, initial } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    name: string
    sizeClass?: string
  }>(),
  {
    sizeClass: 'h-9 w-9 text-sm',
  },
)

const style = computed(() => avatarStyle(props.name))
const letter = computed(() => initial(props.name))
</script>

<template>
  <span
    class="inline-flex shrink-0 items-center justify-center rounded-full font-semibold select-none"
    :class="sizeClass"
    :style="style"
  >
    {{ letter }}
  </span>
</template>

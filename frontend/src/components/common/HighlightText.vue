<script setup lang="ts">
import { computed } from 'vue'
import { highlightParts } from '@/utils/highlight'

const props = defineProps<{
  text: string
  terms: string[]
}>()

const parts = computed(() => highlightParts(props.text, props.terms))
</script>

<template>
  <template v-for="(part, index) in parts" :key="index">
    <mark
      v-if="part.match"
      class="rounded bg-amber-200/70 px-0.5 text-inherit dark:bg-amber-500/30"
    >{{ part.text }}</mark>
    <template v-else>{{ part.text }}</template>
  </template>
</template>

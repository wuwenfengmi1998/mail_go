<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'

export interface MenuItem {
  key: string
  label: string
  danger?: boolean
  disabled?: boolean
}

const props = defineProps<{
  open: boolean
  x: number
  y: number
  items: MenuItem[]
}>()

const emit = defineEmits<{
  (event: 'select', key: string): void
  (event: 'close'): void
}>()

const style = computed(() => {
  const width = 180
  const height = Math.max(1, props.items.length) * 36 + 8
  const left = typeof window === 'undefined' ? props.x : Math.max(8, Math.min(props.x, window.innerWidth - width - 8))
  const top = typeof window === 'undefined' ? props.y : Math.max(8, Math.min(props.y, window.innerHeight - height - 8))
  return { left: `${left}px`, top: `${top}px` }
})

function select(item: MenuItem): void {
  if (item.disabled) {
    return
  }
  emit('select', item.key)
  emit('close')
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && props.open) {
    event.preventDefault()
    emit('close')
  }
}

function onWindowChange(): void {
  if (props.open) {
    emit('close')
  }
}

onMounted(() => {
  document.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', onWindowChange)
  window.addEventListener('scroll', onWindowChange, true)
})

onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', onWindowChange)
  window.removeEventListener('scroll', onWindowChange, true)
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[90]"
      @click="emit('close')"
      @contextmenu.prevent="emit('close')"
    >
      <div
        class="absolute min-w-[180px] rounded-xl border border-line bg-surface py-1 shadow-xl"
        :style="style"
        role="menu"
        @click.stop
        @contextmenu.prevent.stop
      >
        <button
          v-for="item in items"
          :key="item.key"
          type="button"
          role="menuitem"
          class="flex w-full items-center px-3 py-2 text-left text-sm transition-colors disabled:cursor-not-allowed disabled:opacity-40"
          :class="
            item.danger
              ? 'text-red-500 hover:bg-red-500/10 dark:text-red-400'
              : 'text-content-1 hover:bg-page'
          "
          :disabled="item.disabled"
          @click="select(item)"
        >
          {{ item.label }}
        </button>
      </div>
    </div>
  </Teleport>
</template>

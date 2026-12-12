<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

interface LightboxImage {
  src: string
  alt: string
}

const props = defineProps<{
  open: boolean
  images: LightboxImage[]
  index: number
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'update:index', value: number): void
}>()

const { t } = useI18n()
const closeButton = ref<HTMLButtonElement | null>(null)
const loadFailed = ref(false)
let previousOverflow = ''

const current = computed(() => props.images[props.index] ?? null)
const hasMultiple = computed(() => props.images.length > 1)
const currentAlt = computed(
  () => current.value?.alt || t('common.lightbox.imageAlt', { index: props.index + 1 }),
)

function close() {
  emit('close')
}

function go(offset: number) {
  const count = props.images.length
  if (count < 2) return
  emit('update:index', (props.index + offset + count) % count)
}

function onKeydown(event: KeyboardEvent) {
  if (!props.open) return
  if (event.key === 'Escape') {
    event.preventDefault()
    close()
  } else if (event.key === 'ArrowLeft') {
    event.preventDefault()
    go(-1)
  } else if (event.key === 'ArrowRight') {
    event.preventDefault()
    go(1)
  }
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      loadFailed.value = false
      previousOverflow = document.body.style.overflow
      document.body.style.overflow = 'hidden'
      await nextTick()
      closeButton.value?.focus()
      return
    }
    document.body.style.overflow = previousOverflow
  },
)

watch(
  () => props.index,
  () => {
    loadFailed.value = false
  },
)

onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  document.body.style.overflow = previousOverflow
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open && current"
      class="fixed inset-0 z-[120] flex items-center justify-center bg-black/90 p-4 backdrop-blur-sm"
      role="dialog"
      aria-modal="true"
      :aria-label="t('common.lightbox.title')"
      @click.self="close"
    >
      <button
        ref="closeButton"
        type="button"
        class="absolute right-4 top-4 grid h-10 w-10 place-items-center rounded-full bg-white/10 text-white transition-colors hover:bg-white/20 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-white"
        :aria-label="t('common.lightbox.close')"
        :title="t('common.lightbox.close')"
        @click="close"
      >
        <svg viewBox="0 0 24 24" class="h-5 w-5" fill="none" stroke="currentColor" stroke-width="2">
          <path d="M18 6 6 18M6 6l12 12" />
        </svg>
      </button>

      <button
        v-if="hasMultiple"
        type="button"
        class="absolute left-4 top-1/2 grid h-11 w-11 -translate-y-1/2 place-items-center rounded-full bg-white/10 text-white transition-colors hover:bg-white/20 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-white"
        :aria-label="t('common.lightbox.previous')"
        :title="t('common.lightbox.previous')"
        @click="go(-1)"
      >
        <svg viewBox="0 0 24 24" class="h-6 w-6" fill="none" stroke="currentColor" stroke-width="2">
          <path d="m15 18-6-6 6-6" />
        </svg>
      </button>

      <img
        v-if="!loadFailed"
        :src="current.src"
        :alt="currentAlt"
        class="max-h-[85vh] max-w-[90vw] select-none object-contain shadow-2xl"
        draggable="false"
        @error="loadFailed = true"
      />
      <div v-else class="flex flex-col items-center gap-2 rounded-2xl bg-white/10 px-8 py-10 text-white/80">
        <svg class="h-10 w-10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6">
          <rect x="3" y="3" width="18" height="18" rx="2" />
          <path d="m4 16 5-5 4 4 3-3 4 4" />
          <circle cx="9" cy="9" r="1.5" />
        </svg>
        <span class="text-sm">{{ t('common.lightbox.loadFailed') }}</span>
        <span class="max-w-72 truncate text-xs text-white/50">{{ current.alt }}</span>
      </div>

      <button
        v-if="hasMultiple"
        type="button"
        class="absolute right-4 top-1/2 grid h-11 w-11 -translate-y-1/2 place-items-center rounded-full bg-white/10 text-white transition-colors hover:bg-white/20 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-white"
        :aria-label="t('common.lightbox.next')"
        :title="t('common.lightbox.next')"
        @click="go(1)"
      >
        <svg viewBox="0 0 24 24" class="h-6 w-6" fill="none" stroke="currentColor" stroke-width="2">
          <path d="m9 6 6 6-6 6" />
        </svg>
      </button>

      <span
        v-if="hasMultiple"
        class="absolute bottom-5 left-1/2 -translate-x-1/2 rounded-full bg-black/60 px-3 py-1 text-xs text-white/80"
      >
        {{ index + 1 }} / {{ images.length }}
      </span>
    </div>
  </Teleport>
</template>

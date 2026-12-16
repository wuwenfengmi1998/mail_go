<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useSiteStore } from '@/stores/site'
import { renderAvatarUrl } from '@/utils/avatar'
import { avatarStyle, initial } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    name: string
    sizeClass?: string
    pixelSize?: number
  }>(),
  {
    sizeClass: 'h-9 w-9 text-sm',
    pixelSize: 96,
  },
)

const site = useSiteStore()
const failed = ref(false)

const style = computed(() => avatarStyle(props.name))
const letter = computed(() => initial(props.name))

const email = computed(() => props.name.trim())
const externalEnabled = computed(() => site.site.avatar.enabled && email.value.includes('@'))

const imageSrc = computed(() => {
  if (!externalEnabled.value) {
    return ''
  }
  if (site.site.avatar.proxy) {
    const params = new URLSearchParams({
      email: email.value,
      size: String(props.pixelSize),
      v: '2',
    })
    return `/api/avatar?${params.toString()}`
  }
  const template = site.site.avatar.url_template.trim()
  if (!template) {
    return ''
  }
  return renderAvatarUrl(template, email.value, props.pixelSize)
})

const showImage = computed(() => Boolean(imageSrc.value) && !failed.value)

watch(imageSrc, () => {
  failed.value = false
})
</script>

<template>
  <img
    v-if="showImage"
    :src="imageSrc"
    :class="['inline-block shrink-0 rounded-full object-cover select-none', sizeClass]"
    alt=""
    loading="lazy"
    decoding="async"
    referrerpolicy="no-referrer"
    draggable="false"
    @error="failed = true"
  />
  <span
    v-else
    class="inline-flex shrink-0 items-center justify-center rounded-full font-semibold select-none"
    :class="sizeClass"
    :style="style"
  >
    {{ letter }}
  </span>
</template>

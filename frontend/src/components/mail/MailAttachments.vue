<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { downloadAdminAttachment } from '@/api/admin'
import { requestBlob } from '@/api/http'
import { downloadAttachment } from '@/api/mail'
import type { Attachment } from '@/api/types'
import ImageLightbox from '@/components/common/ImageLightbox.vue'
import { saveBlob } from '@/utils/download'
import { formatBytes } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    attachments: Attachment[]
    admin?: boolean
    apiBase?: string
  }>(),
  { admin: false, apiBase: '' },
)

const { t } = useI18n()

// 与后端 isPreviewableImage 白名单保持一致：仅栅格图片可 inline 预览。
const PREVIEWABLE_TYPES = new Set([
  'image/png',
  'image/jpeg',
  'image/jpg',
  'image/gif',
  'image/webp',
  'image/bmp',
  'image/avif',
  'image/x-icon',
  'image/vnd.microsoft.icon',
])

const localError = ref('')
const thumbFailed = ref(new Set<number>())
const lightboxOpen = ref(false)
const activeIndex = ref(0)

function isPreviewableImage(attachment: Attachment): boolean {
  const contentType = attachment.content_type.split(';')[0]?.trim().toLowerCase() ?? ''
  return PREVIEWABLE_TYPES.has(contentType)
}

const imageAttachments = computed(() => props.attachments.filter(isPreviewableImage))
const fileAttachments = computed(() => props.attachments.filter((item) => !isPreviewableImage(item)))
const lightboxImages = computed(() =>
  imageAttachments.value.map((attachment) => ({
    src: previewUrl(attachment.id),
    alt: attachment.file_name,
  })),
)

function previewUrl(id: number): string {
  if (props.apiBase) {
    return `/api${props.apiBase}/${id}/preview`
  }
  return props.admin ? `/api/admin/attachments/${id}/preview` : `/api/attachments/${id}/preview`
}

function markThumbFailed(id: number) {
  thumbFailed.value.add(id)
}

function openLightbox(index: number) {
  activeIndex.value = index
  lightboxOpen.value = true
}

async function download(attachment: Attachment) {
  localError.value = ''
  try {
    let blob: Blob
    if (props.apiBase) {
      blob = await requestBlob(`${props.apiBase}/${attachment.id}`)
    } else if (props.admin) {
      blob = await downloadAdminAttachment(attachment.id)
    } else {
      blob = await downloadAttachment(attachment.id)
    }
    saveBlob(blob, attachment.file_name)
  } catch (err) {
    localError.value = err instanceof Error ? err.message : t('common.network')
  }
}
</script>

<template>
  <div class="space-y-3">
    <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
      <h2 class="text-sm font-medium">{{ t('mail.view.attachments') }}</h2>
      <span class="text-xs text-content-3">({{ attachments.length }})</span>
      <span v-if="imageAttachments.length" class="text-xs text-content-3">
        · {{ t('mail.view.previewHint') }}
      </span>
    </div>

    <div v-if="imageAttachments.length" class="flex flex-wrap gap-3">
      <div
        v-for="(image, index) in imageAttachments"
        :key="image.id"
        class="group relative h-24 w-24 overflow-hidden rounded-xl border border-line bg-page transition-colors hover:border-primary"
      >
        <button
          type="button"
          class="block h-full w-full text-left"
          :title="image.file_name"
          @click="openLightbox(index)"
        >
          <img
            v-if="!thumbFailed.has(image.id)"
            :src="previewUrl(image.id)"
            :alt="image.file_name"
            loading="lazy"
            class="h-full w-full object-cover"
            @error="markThumbFailed(image.id)"
          />
          <span
            v-else
            class="flex h-full w-full flex-col items-center justify-center gap-1.5 px-1 text-content-3"
          >
            <svg class="h-6 w-6" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6">
              <rect x="3" y="3" width="18" height="18" rx="2" />
              <path d="m4 16 5-5 4 4 3-3 4 4" />
              <circle cx="9" cy="9" r="1.5" />
            </svg>
            <span class="max-w-20 truncate text-[10px]">{{ image.file_name }}</span>
          </span>
          <span
            v-if="!thumbFailed.has(image.id)"
            class="absolute inset-x-0 bottom-0 truncate bg-black/55 px-1.5 py-1 text-[10px] text-white"
          >
            {{ image.file_name }}
          </span>
        </button>

        <button
          type="button"
          class="absolute right-1 top-1 hidden h-7 w-7 place-items-center rounded-full bg-black/50 text-white transition-colors hover:bg-black/70 group-hover:grid"
          :title="t('mail.view.download')"
          :aria-label="t('mail.view.download')"
          @click.stop="download(image)"
        >
          <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 3v12" />
            <path d="m7 10 5 5 5-5" />
            <path d="M5 21h14" />
          </svg>
        </button>
      </div>
    </div>

    <div v-if="fileAttachments.length" class="flex flex-wrap gap-2">
      <button
        v-for="attachment in fileAttachments"
        :key="attachment.id"
        type="button"
        class="flex items-center gap-2 rounded-full border border-line bg-page px-3 py-1.5 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
        :title="t('mail.view.download')"
        @click="download(attachment)"
      >
        <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48" />
        </svg>
        {{ attachment.file_name }}
        <span class="text-content-3">({{ formatBytes(attachment.file_size) }})</span>
      </button>
    </div>

    <p
      v-if="localError"
      class="rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
    >
      {{ localError }}
    </p>

    <ImageLightbox
      :open="lightboxOpen"
      :images="lightboxImages"
      :index="activeIndex"
      @close="lightboxOpen = false"
      @update:index="activeIndex = $event"
    />
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Quill from 'quill'
import { BlockEmbed } from 'quill/blots/block'
import 'quill/dist/quill.snow.css'

class DividerBlot extends BlockEmbed {
  static blotName = 'divider'
  static tagName = 'hr'

  static value() {
    return true
  }

  static formats() {
    return {}
  }
}

Quill.register(DividerBlot)

const props = withDefaults(
  defineProps<{
    modelValue: string
    placeholder?: string
    showHeaders?: boolean
    framed?: boolean
    fill?: boolean
  }>(),
  {
    placeholder: '',
    showHeaders: false,
    framed: true,
    fill: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  'update:text': [value: string]
}>()

const { t } = useI18n()
const editorRef = ref<HTMLElement | null>(null)
const imageError = ref('')
let quill: Quill | null = null
let emitting = false

const IMAGE_MIMETYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp']
const MAX_IMAGE_SOURCE_BYTES = 5 * 1024 * 1024
const MAX_IMAGE_WIDTH = 600
const MAX_IMAGE_HEIGHT = 600
// data URL 字符串均为 ASCII，字符数即字节数；单张图片控制在约 360KB 内，
// 为正文/签名中的文字和其余图片留出 512KB 总上限空间。
const MAX_IMAGE_DATA_URL_LENGTH = 360 * 1024

function readFileAsDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result ?? ''))
    reader.onerror = () => reject(new Error(t('common.imageReadFailed')))
    reader.readAsDataURL(file)
  })
}

function loadImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve(image)
    image.onerror = () => reject(new Error(t('common.imageReadFailed')))
    image.src = src
  })
}

async function processImageFile(file: File): Promise<string> {
  if (!IMAGE_MIMETYPES.includes(file.type)) {
    throw new Error(t('common.imageTypeInvalid'))
  }
  if (file.size > MAX_IMAGE_SOURCE_BYTES) {
    throw new Error(t('common.imageTooLarge'))
  }
  if (file.type === 'image/gif') {
    const dataUrl = await readFileAsDataURL(file)
    if (dataUrl.length > MAX_IMAGE_DATA_URL_LENGTH) {
      throw new Error(t('common.imageTooLarge'))
    }
    return dataUrl
  }

  // 使用 data URL 作为图片源：站点 CSP 仅允许 img-src 'self' data: https:，
  // blob: URL 会被拦截。data URL 同时与最终写入富文本的格式一致。
  const sourceUrl = await readFileAsDataURL(file)
  const image = await loadImage(sourceUrl)
  let scale = Math.min(
    1,
    MAX_IMAGE_WIDTH / Math.max(1, image.naturalWidth),
    MAX_IMAGE_HEIGHT / Math.max(1, image.naturalHeight),
  )
  let forceJpeg = false
  for (let attempt = 0; attempt < 4; attempt++) {
    const width = Math.max(1, Math.round(image.naturalWidth * scale))
    const height = Math.max(1, Math.round(image.naturalHeight * scale))
    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    const context = canvas.getContext('2d')
    if (!context) {
      throw new Error(t('common.imageReadFailed'))
    }
    const usePng = file.type === 'image/png' && !forceJpeg
    if (!usePng) {
      context.fillStyle = '#ffffff'
      context.fillRect(0, 0, width, height)
    }
    context.drawImage(image, 0, 0, width, height)
    const dataUrl = usePng ? canvas.toDataURL('image/png') : canvas.toDataURL('image/jpeg', 0.85)
    if (dataUrl.length <= MAX_IMAGE_DATA_URL_LENGTH) {
      return dataUrl
    }
    if (usePng) {
      forceJpeg = true
    } else {
      scale *= 0.7
    }
  }
  throw new Error(t('common.imageTooLarge'))
}

async function insertImageFiles(range: { index: number; length: number }, files: File[]) {
  if (!quill) {
    return
  }
  imageError.value = ''
  try {
    const urls: string[] = []
    for (const file of files) {
      urls.push(await processImageFile(file))
    }
    if (!quill || urls.length === 0) {
      return
    }
    let index = range.index
    if (range.length > 0) {
      quill.deleteText(index, range.length, 'user')
    }
    urls.forEach((url, offset) => {
      quill?.insertEmbed(index + offset, 'image', url, 'user')
    })
    index += urls.length
    quill.setSelection(index, 0, 'silent')
  } catch (err) {
    imageError.value =
      err instanceof Error && err.message ? err.message : t('common.imageReadFailed')
  }
}

function getHtml(): string {
  return quill?.root.innerHTML ?? props.modelValue ?? ''
}

function getText(): string {
  return quill?.getText() ?? ''
}

function focusStart() {
  if (!quill) {
    return
  }
  quill.setSelection(0, 0)
}

defineExpose({ getHtml, getText, focusStart })

onMounted(() => {
  if (!editorRef.value) {
    return
  }
  const toolbar: unknown[] = []
  if (props.showHeaders) {
    toolbar.push([{ header: [1, 2, 3, false] }])
  }
  toolbar.push(
    ['bold', 'italic', 'underline', 'strike'],
    [{ color: [] }, { background: [] }],
    [{ list: 'ordered' }, { list: 'bullet' }],
    ['link', 'image'],
    ['clean'],
  )
  quill = new Quill(editorRef.value, {
    theme: 'snow',
    placeholder: props.placeholder,
    modules: {
      toolbar,
      uploader: {
        mimetypes: IMAGE_MIMETYPES,
        handler: (range: { index: number; length: number }, files: File[]) => {
          void insertImageFiles(range, files)
        },
      },
    },
  })
  if (props.modelValue) {
    quill.clipboard.dangerouslyPasteHTML(props.modelValue)
  }
  quill.on('text-change', () => {
    if (!quill) {
      return
    }
    emitting = true
    imageError.value = ''
    emit('update:modelValue', quill.root.innerHTML)
    emit('update:text', quill.getText())
    emitting = false
  })
})

watch(
  () => props.modelValue,
  (value) => {
    if (!quill || emitting) {
      return
    }
    if (value !== quill.root.innerHTML) {
      quill.clipboard.dangerouslyPasteHTML(value || '')
    }
  },
)

onBeforeUnmount(() => {
  quill = null
})
</script>

<template>
  <div :class="fill ? 'flex h-full min-h-0 flex-col' : ''">
    <div
      :class="
        framed
          ? 'overflow-hidden rounded-lg border border-line bg-page'
          : fill
            ? 'flex min-h-0 flex-1 flex-col'
            : ''
      "
    >
      <div
        ref="editorRef"
        :class="fill ? 'rich-editor-fill min-h-0 flex-1' : 'min-h-32'"
      />
    </div>
    <p v-if="imageError" class="mt-1.5 text-xs text-red-500">{{ imageError }}</p>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Quill from 'quill'
import 'quill/dist/quill.snow.css'

const props = withDefaults(
  defineProps<{
    modelValue: string
    placeholder?: string
  }>(),
  {
    placeholder: '',
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  'update:text': [value: string]
}>()

const editorRef = ref<HTMLElement | null>(null)
let quill: Quill | null = null
let emitting = false

onMounted(() => {
  if (!editorRef.value) {
    return
  }
  quill = new Quill(editorRef.value, {
    theme: 'snow',
    placeholder: props.placeholder,
    modules: {
      toolbar: [
        ['bold', 'italic', 'underline', 'strike'],
        [{ list: 'ordered' }, { list: 'bullet' }],
        ['link'],
        ['clean'],
      ],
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
  <div class="overflow-hidden rounded-lg border border-line bg-page">
    <div ref="editorRef" class="min-h-32" />
  </div>
</template>

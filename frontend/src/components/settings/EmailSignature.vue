<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { updateSignature } from '@/api/auth'
import RichTextEditor from '@/components/common/RichTextEditor.vue'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const auth = useAuthStore()

const maxSignatureBytes = 512 * 1024

const signatureHtml = ref(auth.user?.signature ?? '')
const busy = ref(false)
const error = ref('')
const notice = ref('')

function normalizeSignature(value: string): string {
  const trimmed = value.trim()
  if (!trimmed) {
    return ''
  }
  const container = document.createElement('div')
  container.innerHTML = trimmed
  if (container.querySelector('img')) {
    return trimmed
  }
  const text = (container.textContent ?? '').replace(/\u00a0/g, ' ').trim()
  return text ? trimmed : ''
}

async function saveSignature() {
  error.value = ''
  notice.value = ''
  const normalized = normalizeSignature(signatureHtml.value)
  if (new TextEncoder().encode(normalized).length > maxSignatureBytes) {
    error.value = t('mail.settings.signatureTooLong', { kb: maxSignatureBytes / 1024 })
    return
  }
  busy.value = true
  try {
    await updateSignature(normalized)
    if (auth.user) {
      auth.applyProfile({ ...auth.user, signature: normalized })
    }
    if (!normalized) {
      signatureHtml.value = ''
    }
    notice.value = t('mail.settings.signatureSaved')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('mail.settings.signatureSaveFailed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line">
    <h2 class="mb-2 text-base font-semibold">{{ t('mail.settings.signature') }}</h2>
    <p class="mb-4 text-xs leading-5 text-content-3">
      {{ t('mail.settings.signatureHelp') }}
    </p>
    <RichTextEditor
      v-model="signatureHtml"
      :placeholder="t('mail.settings.signaturePlaceholder')"
      enable-images
    />
    <p v-if="error" class="mt-3 text-xs text-red-500">{{ error }}</p>
    <p v-if="notice" class="mt-3 text-xs text-primary">{{ notice }}</p>
    <button
      type="button"
      :disabled="busy"
      class="mt-4 h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
      @click="saveSignature"
    >
      {{ busy ? t('common.saving') : t('common.save') }}
    </button>
  </section>
</template>

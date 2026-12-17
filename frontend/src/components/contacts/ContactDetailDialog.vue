<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Contact } from '@/api/types'
import UserAvatar from '@/components/common/UserAvatar.vue'
import { useSiteStore } from '@/stores/site'
import { avatarStyle, formatDateTime } from '@/utils/format'

const props = defineProps<{
  open: boolean
  contact: Contact | null
  readonly?: boolean
  collected?: boolean
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'edit', contact: Contact): void
  (event: 'delete', contact: Contact): void
}>()

const { t, locale } = useI18n()
const site = useSiteStore()

const emailTypeLabel = computed(() => (type: string) => {
  switch (type) {
    case 'work':
      return t('contacts.types.work')
    case 'home':
      return t('contacts.types.home')
    default:
      return t('contacts.types.other')
  }
})

const phoneTypeLabel = computed(() => (type: string) => {
  switch (type) {
    case 'mobile':
      return t('contacts.types.mobile')
    case 'work':
      return t('contacts.types.work')
    case 'home':
      return t('contacts.types.home')
    default:
      return t('contacts.types.other')
  }
})

function primaryEmail(contact: Contact): string {
  return contact.emails.find((item) => item.value.trim())?.value.trim() ?? ''
}

function addressLines(contact: Contact): string[] {
  const a = contact.address
  if (!a) {
    return []
  }
  const lines = [
    a.street,
    [a.city, a.region, a.postal_code].filter(Boolean).join(' '),
    a.country,
  ].filter((line) => line && line.trim())
  return lines
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open && contact"
      class="fixed inset-0 z-[65] flex items-center justify-center bg-black/60 p-4"
      @click.self="emit('close')"
    >
      <div
        role="dialog"
        aria-modal="true"
        :aria-label="t('contacts.detailTitle')"
        class="flex max-h-[90vh] w-full max-w-lg flex-col overflow-hidden rounded-2xl bg-surface shadow-xl"
      >
        <div class="flex items-center justify-between border-b border-line px-5 py-4">
          <h2 class="text-base font-semibold">{{ t('contacts.detailTitle') }}</h2>
          <button
            type="button"
            class="grid h-8 w-8 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-content-1"
            :aria-label="t('common.close')"
            @click="emit('close')"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>

        <div class="min-h-0 flex-1 overflow-y-auto px-5 py-5">
          <div class="flex items-center gap-4">
            <UserAvatar
              v-if="collected"
              :name="primaryEmail(contact) || contact.fn"
              size-class="h-14 w-14 text-lg"
            />
            <img
              v-else-if="contact.photo"
              :src="contact.photo"
              :alt="contact.fn"
              class="h-14 w-14 shrink-0 rounded-full object-cover ring-1 ring-line"
            />
            <span
              v-else
              class="grid h-14 w-14 shrink-0 place-items-center rounded-full text-lg font-semibold"
              :style="avatarStyle(contact.fn || contact.uid)"
            >
              {{ (contact.fn || '?').slice(0, 1).toUpperCase() }}
            </span>
            <div class="min-w-0">
              <h3 class="truncate text-lg font-semibold">{{ contact.fn }}</h3>
              <p v-if="!collected && contact.nickname" class="mt-0.5 text-sm text-content-3">
                {{ contact.nickname }}
              </p>
              <p
                v-if="!collected && (contact.organization || contact.title)"
                class="mt-1 text-sm text-content-2"
              >
                {{ [contact.title, contact.organization].filter(Boolean).join(' · ') }}
              </p>
            </div>
          </div>

          <div class="mt-5 space-y-4 text-sm">
            <div v-if="contact.emails.length">
              <p class="mb-1.5 text-xs font-medium uppercase tracking-wide text-content-3">
                {{ t('contacts.emails') }}
              </p>
              <div class="space-y-1.5">
                <div v-for="(email, index) in contact.emails" :key="index" class="flex flex-wrap items-center gap-2">
                  <span class="rounded-full bg-page px-2 py-0.5 text-[11px] text-content-3">
                    {{ emailTypeLabel(email.type) }}
                  </span>
                  <a :href="`mailto:${email.value}`" class="break-all text-primary hover:underline">
                    {{ email.value }}
                  </a>
                </div>
              </div>
            </div>

            <div v-if="!collected && contact.phones.length">
              <p class="mb-1.5 text-xs font-medium uppercase tracking-wide text-content-3">
                {{ t('contacts.phones') }}
              </p>
              <div class="space-y-1.5">
                <div v-for="(phone, index) in contact.phones" :key="index" class="flex flex-wrap items-center gap-2">
                  <span class="rounded-full bg-page px-2 py-0.5 text-[11px] text-content-3">
                    {{ phoneTypeLabel(phone.type) }}
                  </span>
                  <a :href="`tel:${phone.value}`" class="text-content-1 hover:text-primary">
                    {{ phone.value }}
                  </a>
                </div>
              </div>
            </div>

            <div v-if="contact.address && addressLines(contact).length">
              <p class="mb-1.5 text-xs font-medium uppercase tracking-wide text-content-3">
                {{ t('contacts.address') }}
              </p>
              <p v-for="(line, index) in addressLines(contact)" :key="index" class="text-content-2">
                {{ line }}
              </p>
            </div>

            <div v-if="contact.birthday">
              <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
                {{ t('contacts.birthday') }}
              </p>
              <p class="text-content-2">{{ contact.birthday }}</p>
            </div>

            <div v-if="contact.url">
              <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
                {{ t('contacts.website') }}
              </p>
              <a :href="contact.url" target="_blank" rel="noopener noreferrer" class="break-all text-primary hover:underline">
                {{ contact.url }}
              </a>
            </div>

            <div v-if="contact.note">
              <p class="mb-1 text-xs font-medium uppercase tracking-wide text-content-3">
                {{ t('contacts.note') }}
              </p>
              <p class="whitespace-pre-wrap break-words text-content-2">{{ contact.note }}</p>
            </div>

            <p v-if="contact.updated_at" class="pt-2 text-xs text-content-3">
              {{ t('contacts.updatedAt', { time: formatDateTime(contact.updated_at, locale, site.site.timezone, false) }) }}
            </p>
          </div>
        </div>

        <div
          v-if="!readonly"
          class="flex flex-wrap justify-end gap-2 border-t border-line px-5 py-3"
        >
          <button
            type="button"
            class="h-9 rounded-full border border-line px-4 text-sm text-red-500 transition-colors hover:border-red-400 hover:bg-red-500/10"
            @click="emit('delete', contact)"
          >
            {{ t('common.delete') }}
          </button>
          <button
            type="button"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover"
            @click="emit('edit', contact)"
          >
            {{ t('common.edit') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

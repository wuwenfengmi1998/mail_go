<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { createContact, updateContact } from '@/api/contacts'
import type { Contact, ContactField, ContactInput } from '@/api/types'

const props = defineProps<{
  open: boolean
  contact: Contact | null
}>()

const emit = defineEmits<{
  (event: 'saved', contact: Contact): void
  (event: 'close'): void
}>()

const { t } = useI18n()
const saving = ref(false)
const error = ref('')
const photoInput = ref<HTMLInputElement | null>(null)

function emptyForm() {
  return {
    fn: '',
    familyName: '',
    givenName: '',
    nickname: '',
    organization: '',
    title: '',
    birthday: '',
    url: '',
    note: '',
    street: '',
    city: '',
    region: '',
    postalCode: '',
    country: '',
    emails: [] as ContactField[],
    phones: [] as ContactField[],
    photo: '',
    etag: '',
  }
}

const form = reactive(emptyForm())

function resetForm(contact: Contact | null) {
  error.value = ''
  if (!contact) {
    Object.assign(form, emptyForm())
    form.emails = [{ type: 'work', value: '' }]
    form.phones = [{ type: 'mobile', value: '' }]
    return
  }
  Object.assign(form, {
    fn: contact.fn ?? '',
    familyName: contact.family_name ?? '',
    givenName: contact.given_name ?? '',
    nickname: contact.nickname ?? '',
    organization: contact.organization ?? '',
    title: contact.title ?? '',
    birthday: contact.birthday ?? '',
    url: contact.url ?? '',
    note: contact.note ?? '',
    street: contact.address?.street ?? '',
    city: contact.address?.city ?? '',
    region: contact.address?.region ?? '',
    postalCode: contact.address?.postal_code ?? '',
    country: contact.address?.country ?? '',
    emails: contact.emails?.length
      ? contact.emails.map((item) => ({ ...item }))
      : [{ type: 'work', value: '' }],
    phones: contact.phones?.length
      ? contact.phones.map((item) => ({ ...item }))
      : [{ type: 'mobile', value: '' }],
    photo: contact.photo ?? '',
    etag: contact.etag ?? '',
  })
}

function pickPhoto() {
  photoInput.value?.click()
}

function onPhotoSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) {
    return
  }
  error.value = ''
  if (!['image/png', 'image/jpeg', 'image/gif', 'image/webp'].includes(file.type)) {
    error.value = t('contacts.errors.photoInvalid')
    return
  }
  if (file.size > 10 * 1024 * 1024) {
    error.value = t('contacts.errors.photoTooLarge')
    return
  }
  const reader = new FileReader()
  reader.onerror = () => {
    error.value = t('contacts.errors.photoReadFailed')
  }
  reader.onload = () => {
    const image = new Image()
    image.onerror = () => {
      error.value = t('contacts.errors.photoReadFailed')
    }
    image.onload = () => {
      try {
        const size = 256
        const canvas = document.createElement('canvas')
        canvas.width = size
        canvas.height = size
        const ctx = canvas.getContext('2d')
        if (!ctx) {
          error.value = t('contacts.errors.photoReadFailed')
          return
        }
        // 居中裁剪为正方形并压缩为 JPEG
        const scale = Math.max(size / image.width, size / image.height)
        const width = image.width * scale
        const height = image.height * scale
        ctx.fillStyle = '#ffffff'
        ctx.fillRect(0, 0, size, size)
        ctx.drawImage(image, (size - width) / 2, (size - height) / 2, width, height)
        const dataUrl = canvas.toDataURL('image/jpeg', 0.85)
        if (dataUrl.length > 800 * 1024) {
          error.value = t('contacts.errors.photoTooLarge')
          return
        }
        form.photo = dataUrl
      } catch {
        error.value = t('contacts.errors.photoReadFailed')
      }
    }
    image.src = String(reader.result ?? '')
  }
  reader.readAsDataURL(file)
}

watch(
  () => [props.open, props.contact] as const,
  ([open, contact]) => {
    if (open) {
      resetForm(contact)
    }
  },
  { immediate: true },
)

function addEmail() {
  form.emails.push({ type: 'work', value: '' })
}

function addPhone() {
  form.phones.push({ type: 'mobile', value: '' })
}

function removeEmail(index: number) {
  form.emails.splice(index, 1)
}

function removePhone(index: number) {
  form.phones.splice(index, 1)
}

function close() {
  if (saving.value) {
    return
  }
  emit('close')
}

async function submit() {
  error.value = ''
  if (!form.fn.trim() && !form.givenName.trim() && !form.familyName.trim()) {
    error.value = t('contacts.errors.fnRequired')
    return
  }
  const payload: ContactInput = {
    fn: form.fn.trim(),
    family_name: form.familyName.trim(),
    given_name: form.givenName.trim(),
    nickname: form.nickname.trim(),
    emails: form.emails
      .map((item) => ({ type: item.type || 'work', value: item.value.trim() }))
      .filter((item) => item.value),
    phones: form.phones
      .map((item) => ({ type: item.type || 'mobile', value: item.value.trim() }))
      .filter((item) => item.value),
    organization: form.organization.trim(),
    title: form.title.trim(),
    address: {
      street: form.street.trim(),
      city: form.city.trim(),
      region: form.region.trim(),
      postal_code: form.postalCode.trim(),
      country: form.country.trim(),
    },
    birthday: form.birthday.trim(),
    url: form.url.trim(),
    note: form.note.trim(),
    photo: form.photo,
  }
  if (props.contact) {
    payload.etag = form.etag
  }
  saving.value = true
  try {
    const result = props.contact
      ? await updateContact(props.contact.id, payload)
      : await createContact(payload)
    emit('saved', result)
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('common.network')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
      @click.self="close"
    >
      <div
        role="dialog"
        aria-modal="true"
        :aria-label="contact ? t('contacts.editTitle') : t('contacts.newTitle')"
        class="flex max-h-[92vh] w-full max-w-2xl flex-col overflow-hidden rounded-2xl bg-surface shadow-xl"
      >
        <div class="flex items-center justify-between border-b border-line px-5 py-4">
          <h2 class="text-base font-semibold">
            {{ contact ? t('contacts.editTitle') : t('contacts.newTitle') }}
          </h2>
          <button
            type="button"
            class="grid h-8 w-8 place-items-center rounded-full text-content-3 transition-colors hover:bg-page hover:text-content-1"
            :aria-label="t('common.close')"
            @click="close"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>

        <form class="min-h-0 flex-1 overflow-y-auto px-5 py-4" @submit.prevent="submit">
          <p v-if="error" class="mb-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400">
            {{ error }}
          </p>

          <div class="mb-5 flex items-center gap-4">
            <img
              v-if="form.photo"
              :src="form.photo"
              alt=""
              class="h-16 w-16 shrink-0 rounded-full object-cover ring-1 ring-line"
            />
            <span
              v-else
              class="grid h-16 w-16 shrink-0 place-items-center rounded-full bg-page text-lg font-semibold text-content-2"
            >
              {{ (form.fn || form.givenName || '?').slice(0, 1).toUpperCase() }}
            </span>
            <div class="min-w-0">
              <div class="flex flex-wrap gap-2">
                <button
                  type="button"
                  class="h-8 rounded-full border border-line px-3 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                  @click="pickPhoto"
                >
                  {{ form.photo ? t('contacts.changePhoto') : t('contacts.uploadPhoto') }}
                </button>
                <button
                  v-if="form.photo"
                  type="button"
                  class="h-8 rounded-full border border-line px-3 text-xs text-red-500 transition-colors hover:border-red-400 hover:bg-red-500/10"
                  @click="form.photo = ''"
                >
                  {{ t('contacts.removePhoto') }}
                </button>
                <input
                  ref="photoInput"
                  type="file"
                  accept="image/png,image/jpeg,image/gif,image/webp"
                  class="hidden"
                  @change="onPhotoSelected"
                />
              </div>
              <p class="mt-1.5 text-xs text-content-3">{{ t('contacts.photoHint') }}</p>
            </div>
          </div>

          <div class="grid gap-4 sm:grid-cols-2">
            <div class="sm:col-span-2">
              <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.displayName') }} *</label>
              <input
                v-model="form.fn"
                type="text"
                :placeholder="t('contacts.placeholders.fn')"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.familyName') }}</label>
              <input
                v-model="form.familyName"
                type="text"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.givenName') }}</label>
              <input
                v-model="form.givenName"
                type="text"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.nickname') }}</label>
              <input
                v-model="form.nickname"
                type="text"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.birthday') }}</label>
              <input
                v-model="form.birthday"
                type="date"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.organization') }}</label>
              <input
                v-model="form.organization"
                type="text"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
            <div>
              <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.jobTitle') }}</label>
              <input
                v-model="form.title"
                type="text"
                class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
          </div>

          <div class="mt-5">
            <div class="mb-2 flex items-center justify-between">
              <span class="text-sm text-content-2">{{ t('contacts.emails') }}</span>
              <button
                type="button"
                class="rounded-full border border-line px-3 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                @click="addEmail"
              >
                + {{ t('contacts.addEmail') }}
              </button>
            </div>
            <div class="space-y-2">
              <div v-for="(email, index) in form.emails" :key="`email-${index}`" class="flex gap-2">
                <select
                  v-model="email.type"
                  class="h-9 w-24 shrink-0 rounded-lg border border-line bg-page px-2 text-sm outline-none focus:border-primary"
                >
                  <option value="work">{{ t('contacts.types.work') }}</option>
                  <option value="home">{{ t('contacts.types.home') }}</option>
                  <option value="other">{{ t('contacts.types.other') }}</option>
                </select>
                <input
                  v-model="email.value"
                  type="email"
                  :placeholder="t('contacts.placeholders.email')"
                  class="h-9 min-w-0 flex-1 rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
                />
                <button
                  type="button"
                  class="grid h-9 w-9 shrink-0 place-items-center rounded-lg text-content-3 transition-colors hover:bg-red-500/10 hover:text-red-500"
                  :aria-label="t('common.delete')"
                  @click="removeEmail(index)"
                >
                  ×
                </button>
              </div>
            </div>
          </div>

          <div class="mt-4">
            <div class="mb-2 flex items-center justify-between">
              <span class="text-sm text-content-2">{{ t('contacts.phones') }}</span>
              <button
                type="button"
                class="rounded-full border border-line px-3 py-1 text-xs text-content-2 transition-colors hover:border-primary hover:text-primary"
                @click="addPhone"
              >
                + {{ t('contacts.addPhone') }}
              </button>
            </div>
            <div class="space-y-2">
              <div v-for="(phone, index) in form.phones" :key="`phone-${index}`" class="flex gap-2">
                <select
                  v-model="phone.type"
                  class="h-9 w-24 shrink-0 rounded-lg border border-line bg-page px-2 text-sm outline-none focus:border-primary"
                >
                  <option value="mobile">{{ t('contacts.types.mobile') }}</option>
                  <option value="work">{{ t('contacts.types.work') }}</option>
                  <option value="home">{{ t('contacts.types.home') }}</option>
                  <option value="other">{{ t('contacts.types.other') }}</option>
                </select>
                <input
                  v-model="phone.value"
                  type="text"
                  :placeholder="t('contacts.placeholders.phone')"
                  class="h-9 min-w-0 flex-1 rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
                />
                <button
                  type="button"
                  class="grid h-9 w-9 shrink-0 place-items-center rounded-lg text-content-3 transition-colors hover:bg-red-500/10 hover:text-red-500"
                  :aria-label="t('common.delete')"
                  @click="removePhone(index)"
                >
                  ×
                </button>
              </div>
            </div>
          </div>

          <div class="mt-5">
            <h3 class="mb-2 text-sm text-content-2">{{ t('contacts.address') }}</h3>
            <div class="grid gap-3 sm:grid-cols-2">
              <div class="sm:col-span-2">
                <input
                  v-model="form.street"
                  type="text"
                  :placeholder="t('contacts.placeholders.street')"
                  class="h-9 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
                />
              </div>
              <input
                v-model="form.city"
                type="text"
                :placeholder="t('contacts.placeholders.city')"
                class="h-9 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
              <input
                v-model="form.region"
                type="text"
                :placeholder="t('contacts.placeholders.region')"
                class="h-9 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
              <input
                v-model="form.postalCode"
                type="text"
                :placeholder="t('contacts.placeholders.postalCode')"
                class="h-9 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
              <input
                v-model="form.country"
                type="text"
                :placeholder="t('contacts.placeholders.country')"
                class="h-9 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
              />
            </div>
          </div>

          <div class="mt-4">
            <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.website') }}</label>
            <input
              v-model="form.url"
              type="url"
              class="h-10 w-full rounded-lg border border-line bg-page px-3 text-sm outline-none focus:border-primary"
            />
          </div>

          <div class="mt-4">
            <label class="mb-1.5 block text-sm text-content-2">{{ t('contacts.note') }}</label>
            <textarea
              v-model="form.note"
              rows="3"
              class="w-full resize-y rounded-lg border border-line bg-page px-3 py-2 text-sm outline-none focus:border-primary"
            />
          </div>
        </form>

        <div class="flex justify-end gap-2 border-t border-line px-5 py-3">
          <button
            type="button"
            :disabled="saving"
            class="h-9 rounded-full border border-line px-4 text-sm text-content-2 transition-colors hover:border-primary hover:text-primary disabled:opacity-60"
            @click="close"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            type="button"
            :disabled="saving"
            class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:opacity-60"
            @click="submit"
          >
            {{ saving ? t('common.saving') : t('common.save') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

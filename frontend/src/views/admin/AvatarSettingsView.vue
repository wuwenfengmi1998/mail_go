<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAvatarSettings, updateAvatarSettings } from '@/api/admin'
import PageHeader from '@/components/common/PageHeader.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import { useAuthStore } from '@/stores/auth'
import { useSiteStore } from '@/stores/site'
import { DEFAULT_AVATAR_URL_TEMPLATE } from '@/utils/avatar'

const { t } = useI18n()
const auth = useAuthStore()
const site = useSiteStore()

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')

const form = reactive({
  enabled: false,
  url_template: DEFAULT_AVATAR_URL_TEMPLATE,
  proxy: false,
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const settings = await getAvatarSettings()
    form.enabled = settings.enabled
    form.url_template = settings.url_template
    form.proxy = settings.proxy
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.avatarSettings.loadFailed')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function resetTemplate() {
  form.url_template = DEFAULT_AVATAR_URL_TEMPLATE
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const settings = await updateAvatarSettings({
      enabled: form.enabled,
      url_template: form.url_template,
      proxy: form.proxy,
    })
    form.enabled = settings.enabled
    form.url_template = settings.url_template
    form.proxy = settings.proxy
    site.site.avatar = {
      enabled: settings.enabled,
      proxy: settings.proxy,
      url_template: settings.url_template,
    }
    notice.value = t('admin.avatarSettings.saved')
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('admin.avatarSettings.saveFailed')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="rounded-2xl bg-surface p-6 shadow-sm ring-1 ring-line sm:p-8">
    <PageHeader
      :title="t('admin.avatarSettings.title')"
      :subtitle="t('admin.avatarSettings.subtitle')"
    />

    <p
      v-if="error"
      class="mt-4 rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-500 dark:text-red-400"
    >
      {{ error }}
    </p>
    <p v-if="notice" class="mt-4 rounded-lg bg-primary/10 px-3 py-2 text-xs text-primary">
      {{ notice }}
    </p>

    <form class="mt-6 flex flex-col gap-5" @submit.prevent="save">
      <div class="flex items-start justify-between gap-4 rounded-xl border border-line bg-page/40 p-4">
        <div>
          <p class="text-sm font-medium">{{ t('admin.avatarSettings.switchLabel') }}</p>
          <p class="mt-1 text-xs text-content-3">{{ t('admin.avatarSettings.switchHint') }}</p>
          <p class="mt-2 text-xs" :class="form.enabled ? 'text-primary' : 'text-content-3'">
            {{ form.enabled ? t('admin.avatarSettings.switchOn') : t('admin.avatarSettings.switchOff') }}
          </p>
        </div>
        <button
          type="button"
          role="switch"
          :aria-checked="form.enabled"
          :aria-label="t('admin.avatarSettings.switchLabel')"
          :disabled="loading || saving"
          class="relative mt-1 inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-60"
          :class="form.enabled ? 'bg-primary' : 'bg-line'"
          @click="form.enabled = !form.enabled"
        >
          <span
            class="inline-block h-5 w-5 rounded-full bg-white shadow transition-transform"
            :class="form.enabled ? 'translate-x-5' : 'translate-x-0.5'"
          />
        </button>
      </div>

      <div class="rounded-xl border border-line bg-page/40 p-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label for="avatar-url-template" class="text-sm font-medium">
            {{ t('admin.avatarSettings.urlLabel') }}
          </label>
          <button
            type="button"
            class="text-xs text-primary transition-colors hover:underline disabled:cursor-not-allowed disabled:opacity-60"
            :disabled="loading || saving"
            @click="resetTemplate"
          >
            {{ t('admin.avatarSettings.resetDefault') }}
          </button>
        </div>
        <input
          id="avatar-url-template"
          v-model="form.url_template"
          type="text"
          spellcheck="false"
          autocomplete="off"
          :placeholder="DEFAULT_AVATAR_URL_TEMPLATE"
          :disabled="loading || saving"
          class="mt-2 h-10 w-full rounded-lg border border-line bg-surface px-3 font-mono text-xs text-content-1 outline-none focus:border-primary disabled:cursor-not-allowed disabled:opacity-60"
        />
        <p class="mt-2 text-xs text-content-3">{{ t('admin.avatarSettings.urlHint') }}</p>
        <ul class="mt-1.5 space-y-1 text-xs text-content-3">
          <li>
            <code class="rounded bg-surface px-1 py-0.5 font-mono text-content-2" v-pre>{hash}</code>
            — {{ t('admin.avatarSettings.placeholderHash') }}
          </li>
          <li>
            <code class="rounded bg-surface px-1 py-0.5 font-mono text-content-2" v-pre>{email}</code>
            — {{ t('admin.avatarSettings.placeholderEmail') }}
          </li>
          <li>
            <code class="rounded bg-surface px-1 py-0.5 font-mono text-content-2" v-pre>{size}</code>
            — {{ t('admin.avatarSettings.placeholderSize') }}
          </li>
        </ul>
      </div>

      <div class="flex items-start justify-between gap-4 rounded-xl border border-line bg-page/40 p-4">
        <div>
          <p class="text-sm font-medium">{{ t('admin.avatarSettings.proxyLabel') }}</p>
          <p class="mt-1 text-xs text-content-3">{{ t('admin.avatarSettings.proxyHint') }}</p>
          <p class="mt-2 text-xs" :class="form.proxy ? 'text-primary' : 'text-content-3'">
            {{ form.proxy ? t('admin.avatarSettings.proxyOn') : t('admin.avatarSettings.proxyOff') }}
          </p>
        </div>
        <button
          type="button"
          role="switch"
          :aria-checked="form.proxy"
          :aria-label="t('admin.avatarSettings.proxyLabel')"
          :disabled="loading || saving"
          class="relative mt-1 inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-60"
          :class="form.proxy ? 'bg-primary' : 'bg-line'"
          @click="form.proxy = !form.proxy"
        >
          <span
            class="inline-block h-5 w-5 rounded-full bg-white shadow transition-transform"
            :class="form.proxy ? 'translate-x-5' : 'translate-x-0.5'"
          />
        </button>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-line bg-page/40 p-4">
        <div class="flex items-center gap-3">
          <UserAvatar :name="auth.email || auth.displayName" size-class="h-14 w-14 text-xl" />
          <div>
            <p class="text-sm font-medium">{{ t('admin.avatarSettings.previewLabel') }}</p>
            <p class="mt-1 text-xs text-content-3">{{ t('admin.avatarSettings.previewHint') }}</p>
          </div>
        </div>
        <button
          type="submit"
          class="h-9 rounded-full bg-primary px-5 text-sm font-medium text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="loading || saving"
        >
          {{ saving ? t('common.saving') : t('admin.avatarSettings.save') }}
        </button>
      </div>
    </form>
  </section>
</template>

import { ref } from 'vue'
import { defineStore } from 'pinia'
import { getSite } from '@/api/auth'
import type { SiteConfig } from '@/api/types'
import { DEFAULT_AVATAR_URL_TEMPLATE } from '@/utils/avatar'

const defaultSite: SiteConfig = {
  name: 'MailGo',
  timezone: 'Asia/Shanghai',
  oauth2_enabled: false,
  oauth2_provider: '',
  ldap_enabled: false,
  avatar: {
    enabled: false,
    proxy: false,
    url_template: DEFAULT_AVATAR_URL_TEMPLATE,
  },
}

function cloneDefaultSite(): SiteConfig {
  return { ...defaultSite, avatar: { ...defaultSite.avatar } }
}

export const useSiteStore = defineStore('site', () => {
  const site = ref<SiteConfig>(cloneDefaultSite())
  const loaded = ref(false)

  async function load() {
    try {
      const response = await getSite()
      site.value = {
        ...response,
        avatar: response.avatar ?? { ...defaultSite.avatar },
      }
    } catch {
      site.value = cloneDefaultSite()
    } finally {
      loaded.value = true
    }
  }

  return { site, loaded, load }
})

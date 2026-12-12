import { ref } from 'vue'
import { defineStore } from 'pinia'
import { getSite } from '@/api/auth'
import type { SiteConfig } from '@/api/types'

const defaultSite: SiteConfig = {
  name: 'MailGo',
  timezone: 'Asia/Shanghai',
  oauth2_enabled: false,
  oauth2_provider: '',
  ldap_enabled: false,
}

export const useSiteStore = defineStore('site', () => {
  const site = ref<SiteConfig>({ ...defaultSite })
  const loaded = ref(false)

  async function load() {
    try {
      site.value = await getSite()
    } catch {
      site.value = { ...defaultSite }
    } finally {
      loaded.value = true
    }
  }

  return { site, loaded, load }
})

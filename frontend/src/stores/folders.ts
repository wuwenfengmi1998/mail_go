import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getFolders } from '@/api/mail'
import type { Folder } from '@/api/types'

export const useFoldersStore = defineStore('folders', () => {
  const folders = ref<Folder[]>([])
  const loading = ref(false)
  const loaded = ref(false)

  const inboxUnread = computed(
    () => folders.value.find((folder) => folder.name === 'INBOX')?.unseen ?? 0,
  )

  async function load(force = false) {
    if (loading.value || (loaded.value && !force)) {
      return
    }
    loading.value = true
    try {
      const response = await getFolders()
      folders.value = response.items
      loaded.value = true
    } catch {
      // 侧边栏加载失败不阻塞主内容
    } finally {
      loading.value = false
    }
  }

  function reset() {
    folders.value = []
    loaded.value = false
  }

  return { folders, loading, loaded, inboxUnread, load, reset }
})

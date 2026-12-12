import { ref } from 'vue'
import { defineStore } from 'pinia'
import { useFoldersStore } from '@/stores/folders'

export interface LiveMailEvent {
  type: 'new_message' | 'flags_changed' | 'expunged'
  folder: string
  message_id?: number
  count?: number
}

// SSE 事件很密集时合并刷新，避免一次投递触发多次请求。
const REFRESH_DEBOUNCE_MS = 200

export const useLiveStore = defineStore('live', () => {
  const connected = ref(false)
  // revision 在每次事件（含重连后的 ready）时递增，页面据此静默刷新。
  const revision = ref(0)
  const lastEvent = ref<LiveMailEvent | null>(null)

  let source: EventSource | null = null
  let foldersTimer: ReturnType<typeof setTimeout> | undefined

  function scheduleFoldersRefresh() {
    if (foldersTimer) {
      clearTimeout(foldersTimer)
    }
    foldersTimer = setTimeout(() => {
      foldersTimer = undefined
      void useFoldersStore().load(true)
    }, REFRESH_DEBOUNCE_MS)
  }

  function bump(event: LiveMailEvent | null) {
    lastEvent.value = event
    revision.value += 1
  }

  function connect() {
    if (source || typeof EventSource === 'undefined') {
      return
    }
    source = new EventSource('/api/events')

    source.addEventListener('ready', () => {
      connected.value = true
      bump(null)
      // 重连后立即补拉，覆盖断线期间错过的事件。
      void useFoldersStore().load(true)
    })

    source.addEventListener('mail', (event) => {
      connected.value = true
      let parsed: LiveMailEvent | null = null
      try {
        parsed = JSON.parse((event as MessageEvent).data) as LiveMailEvent
      } catch {
        // 忽略无法解析的事件，仍触发一次页面刷新。
      }
      bump(parsed)
      scheduleFoldersRefresh()
    })

    source.onerror = () => {
      // EventSource 会自动重连，ready 事件到达后恢复为已连接。
      connected.value = false
    }
  }

  function disconnect() {
    source?.close()
    source = null
    connected.value = false
    if (foldersTimer) {
      clearTimeout(foldersTimer)
      foldersTimer = undefined
    }
  }

  return { connected, revision, lastEvent, connect, disconnect }
})

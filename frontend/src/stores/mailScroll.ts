import { ref } from 'vue'
import { defineStore } from 'pinia'

export const useMailScrollStore = defineStore('mailScroll', () => {
  const positionsByContext = ref<Record<string, number>>({})

  function get(key: string): number {
    return positionsByContext.value[key] ?? 0
  }

  function set(key: string, top: number) {
    const value = Math.round(Math.max(0, top))
    if (value > 0) {
      positionsByContext.value[key] = value
    } else {
      delete positionsByContext.value[key]
    }
  }

  function reset() {
    positionsByContext.value = {}
  }

  return { get, set, reset }
})

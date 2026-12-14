import { ref } from 'vue'
import { defineStore } from 'pinia'

export function mailSelectionKey(folder: string, query: string, page: number): string {
  return JSON.stringify([folder, query, page])
}

export const useMailSelectionStore = defineStore('mailSelection', () => {
  const selectedByContext = ref<Record<string, number[]>>({})

  function ids(key: string): number[] {
    return selectedByContext.value[key] ?? []
  }

  function write(key: string, nextIds: Iterable<number>) {
    const next = Array.from(new Set(nextIds))
    if (next.length) {
      selectedByContext.value[key] = next
    } else {
      delete selectedByContext.value[key]
    }
  }

  function add(key: string, idsToAdd: Iterable<number>) {
    const next = new Set(ids(key))
    for (const id of idsToAdd) {
      next.add(id)
    }
    write(key, next)
  }

  function toggle(key: string, id: number) {
    const current = ids(key)
    if (current.includes(id)) {
      write(
        key,
        current.filter((value) => value !== id),
      )
    } else {
      write(key, [...current, id])
    }
  }

  function prune(key: string, availableIds: Iterable<number>) {
    const current = ids(key)
    if (!current.length) {
      return
    }
    const available = new Set(availableIds)
    const next = current.filter((id) => available.has(id))
    if (next.length !== current.length) {
      write(key, next)
    }
  }

  function clear(key: string) {
    delete selectedByContext.value[key]
  }

  function removeFromAll(idsToRemove: Iterable<number>) {
    const removeSet = new Set(idsToRemove)
    if (!removeSet.size) {
      return
    }
    for (const key of Object.keys(selectedByContext.value)) {
      const current = selectedByContext.value[key] ?? []
      const next = current.filter((id) => !removeSet.has(id))
      if (next.length !== current.length) {
        write(key, next)
      }
    }
  }

  function reset() {
    selectedByContext.value = {}
  }

  return { ids, add, toggle, prune, clear, removeFromAll, reset }
})

import { computed, ref, type ComputedRef, type Ref } from 'vue'
import { ApiError } from '@/api/http'
import { createEvent, deleteEvent, getEvent, updateEvent } from '@/api/calendar'
import type { CalendarEvent, CalendarEventInput } from '@/api/types'

interface EventSnapshot {
  id: number
  title: string
  description: string
  location: string
  start: string
  end: string
  all_day: boolean
  rrule: string
}

type HistoryEntry =
  | { type: 'create'; event: EventSnapshot }
  | { type: 'update'; before: EventSnapshot; after: EventSnapshot }
  | { type: 'delete'; event: EventSnapshot }

export interface EventHistory {
  canUndo: ComputedRef<boolean>
  canRedo: ComputedRef<boolean>
  busy: Ref<boolean>
  recordCreate: (event: CalendarEvent) => void
  recordUpdate: (before: CalendarEvent, after: CalendarEvent) => void
  recordDelete: (event: CalendarEvent) => void
  undo: () => Promise<boolean>
  redo: () => Promise<boolean>
  clear: () => void
}

const MAX_HISTORY = 100

function snapshotOf(event: CalendarEvent): EventSnapshot {
  return {
    id: event.id,
    title: event.title,
    description: event.description,
    location: event.location,
    start: event.start,
    end: event.end,
    all_day: event.all_day,
    rrule: event.rrule,
  }
}

function payloadOf(snapshot: EventSnapshot): CalendarEventInput {
  return {
    title: snapshot.title,
    description: snapshot.description,
    location: snapshot.location,
    start: snapshot.start,
    end: snapshot.end,
    all_day: snapshot.all_day,
    rrule: snapshot.rrule,
  }
}

function sameContent(left: EventSnapshot, right: EventSnapshot): boolean {
  return JSON.stringify(payloadOf(left)) === JSON.stringify(payloadOf(right))
}

function isMissingRecord(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

export function useEventHistory(onApplied?: () => void | Promise<void>): EventHistory {
  const undoStack = ref<HistoryEntry[]>([])
  const redoStack = ref<HistoryEntry[]>([])
  const busy = ref(false)
  const canUndo = computed(() => undoStack.value.length > 0 && !busy.value)
  const canRedo = computed(() => redoStack.value.length > 0 && !busy.value)

  function pushUndo(entry: HistoryEntry): void {
    undoStack.value.push(entry)
    if (undoStack.value.length > MAX_HISTORY) {
      undoStack.value.splice(0, undoStack.value.length - MAX_HISTORY)
    }
    redoStack.value = []
  }

  function recordCreate(event: CalendarEvent): void {
    pushUndo({ type: 'create', event: snapshotOf(event) })
  }

  function recordUpdate(before: CalendarEvent, after: CalendarEvent): void {
    const beforeSnapshot = snapshotOf(before)
    const afterSnapshot = snapshotOf(after)
    if (sameContent(beforeSnapshot, afterSnapshot)) {
      return
    }
    pushUndo({ type: 'update', before: beforeSnapshot, after: afterSnapshot })
  }

  function recordDelete(event: CalendarEvent): void {
    pushUndo({ type: 'delete', event: snapshotOf(event) })
  }

  function remapEventId(oldId: number, newId: number): void {
    if (oldId === newId) {
      return
    }
    for (const stack of [undoStack.value, redoStack.value]) {
      for (const entry of stack) {
        if (entry.type === 'update') {
          if (entry.before.id === oldId) {
            entry.before.id = newId
          }
          if (entry.after.id === oldId) {
            entry.after.id = newId
          }
        } else if (entry.event.id === oldId) {
          entry.event.id = newId
        }
      }
    }
  }

  async function updateToSnapshot(snapshot: EventSnapshot): Promise<void> {
    // 先读取最新 ETag，避免与外部修改冲突
    const current = await getEvent(snapshot.id)
    await updateEvent(snapshot.id, {
      ...payloadOf(snapshot),
      etag: current.etag,
    })
  }

  async function applyInverse(entry: HistoryEntry): Promise<void> {
    if (entry.type === 'create') {
      await deleteEvent(entry.event.id)
      return
    }
    if (entry.type === 'update') {
      await updateToSnapshot(entry.before)
      return
    }
    const created = await createEvent(payloadOf(entry.event))
    remapEventId(entry.event.id, created.id)
  }

  async function applyForward(entry: HistoryEntry): Promise<void> {
    if (entry.type === 'create') {
      const created = await createEvent(payloadOf(entry.event))
      remapEventId(entry.event.id, created.id)
      return
    }
    if (entry.type === 'update') {
      await updateToSnapshot(entry.after)
      return
    }
    await deleteEvent(entry.event.id)
  }

  function removeEntry(stack: Ref<HistoryEntry[]>, target: HistoryEntry): void {
    const index = stack.value.indexOf(target)
    if (index >= 0) {
      stack.value.splice(index, 1)
    }
  }

  async function notifyApplied(): Promise<void> {
    if (!onApplied) {
      return
    }
    try {
      await onApplied()
    } catch {
      // 刷新失败不影响撤回/重做结果
    }
  }

  async function undo(): Promise<boolean> {
    if (busy.value || undoStack.value.length === 0) {
      return false
    }
    const entry = undoStack.value[undoStack.value.length - 1]
    if (!entry) {
      return false
    }
    busy.value = true
    try {
      await applyInverse(entry)
      removeEntry(undoStack, entry)
      redoStack.value.push(entry)
    } catch (error) {
      if (isMissingRecord(error)) {
        removeEntry(undoStack, entry)
      }
      throw error
    } finally {
      busy.value = false
    }
    await notifyApplied()
    return true
  }

  async function redo(): Promise<boolean> {
    if (busy.value || redoStack.value.length === 0) {
      return false
    }
    const entry = redoStack.value[redoStack.value.length - 1]
    if (!entry) {
      return false
    }
    busy.value = true
    try {
      await applyForward(entry)
      removeEntry(redoStack, entry)
      undoStack.value.push(entry)
    } catch (error) {
      if (isMissingRecord(error)) {
        removeEntry(redoStack, entry)
      }
      throw error
    } finally {
      busy.value = false
    }
    await notifyApplied()
    return true
  }

  function clear(): void {
    undoStack.value = []
    redoStack.value = []
  }

  return {
    canUndo,
    canRedo,
    busy,
    recordCreate,
    recordUpdate,
    recordDelete,
    undo,
    redo,
    clear,
  }
}

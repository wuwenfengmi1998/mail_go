import { request } from './http'
import type {
  CalendarEvent,
  CalendarEventInput,
  CalendarEventMutation,
  CalendarEventOccurrence,
  TodoInput,
  TodoItem,
} from './types'

export function getEventOccurrences(
  start: string,
  end: string,
): Promise<{ items: CalendarEventOccurrence[] }> {
  const params = new URLSearchParams({ start, end })
  return request<{ items: CalendarEventOccurrence[] }>(
    `/calendar/events?${params.toString()}`,
  )
}

export function getEvent(id: number): Promise<CalendarEvent> {
  return request<CalendarEvent>(`/calendar/events/${id}`)
}

export function createEvent(payload: CalendarEventInput): Promise<CalendarEventMutation> {
  return request<CalendarEventMutation>('/calendar/events', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateEvent(id: number, payload: CalendarEventInput): Promise<CalendarEventMutation> {
  return request<CalendarEventMutation>(`/calendar/events/${id}`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deleteEvent(id: number): Promise<{ invite_failed?: string[] }> {
  return request<{ invite_failed?: string[] }>(`/calendar/events/${id}`, { method: 'DELETE' })
}

export function getTodos(includeCompleted = true): Promise<{ items: TodoItem[] }> {
  const params = new URLSearchParams()
  if (includeCompleted) {
    params.set('include_completed', '1')
  }
  return request<{ items: TodoItem[] }>(`/calendar/todos?${params.toString()}`)
}

export function getTodo(id: number): Promise<TodoItem> {
  return request<TodoItem>(`/calendar/todos/${id}`)
}

export function createTodo(payload: TodoInput): Promise<TodoItem> {
  return request<TodoItem>('/calendar/todos', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateTodo(id: number, payload: TodoInput): Promise<TodoItem> {
  return request<TodoItem>(`/calendar/todos/${id}`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deleteTodo(id: number): Promise<void> {
  return request<void>(`/calendar/todos/${id}`, { method: 'DELETE' })
}

import { request } from './http'
import type { Contact, ContactBook, ContactInput, Paginated } from './types'

export function getContacts(
  page = 1,
  pageSize = 20,
  query = '',
  book: ContactBook = 'default',
): Promise<Paginated<Contact>> {
  const params = new URLSearchParams({
    page: String(page),
    page_size: String(pageSize),
    book,
  })
  const trimmed = query.trim()
  if (trimmed) {
    params.set('q', trimmed)
  }
  return request<Paginated<Contact>>(`/contacts?${params.toString()}`)
}

export function getContact(id: number, book: ContactBook = 'default'): Promise<Contact> {
  const params = new URLSearchParams({ book })
  return request<Contact>(`/contacts/${id}?${params.toString()}`)
}

export function createContact(payload: ContactInput): Promise<Contact> {
  return request<Contact>('/contacts', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateContact(id: number, payload: ContactInput): Promise<Contact> {
  return request<Contact>(`/contacts/${id}`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deleteContact(id: number): Promise<void> {
  return request<void>(`/contacts/${id}`, { method: 'DELETE' })
}

export function batchDeleteContacts(ids: number[]): Promise<{ deleted: number }> {
  return request<{ deleted: number }>('/contacts/batch-delete', {
    method: 'POST',
    body: JSON.stringify({ ids }),
  })
}

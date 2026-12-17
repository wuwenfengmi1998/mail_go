import { request } from './http'
import type { Contact, ContactInput, Paginated } from './types'

export function getContacts(
  page = 1,
  pageSize = 20,
  query = '',
): Promise<Paginated<Contact>> {
  const params = new URLSearchParams({
    page: String(page),
    page_size: String(pageSize),
  })
  const trimmed = query.trim()
  if (trimmed) {
    params.set('q', trimmed)
  }
  return request<Paginated<Contact>>(`/contacts?${params.toString()}`)
}

export function getContact(id: number): Promise<Contact> {
  return request<Contact>(`/contacts/${id}`)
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

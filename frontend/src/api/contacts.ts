import { request, requestBlob } from './http'
import type { Contact, ContactBook, ContactInput, Paginated } from './types'

export interface ContactImportResult {
  total: number
  imported: number
  merged: number
  skipped: number
  failed: number
  errors: string[]
}

export interface ContactDedupeResult {
  groups: number
  removed: number
  remaining: number
}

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

export function importContacts(file: File, book: ContactBook = 'default'): Promise<ContactImportResult> {
  const params = new URLSearchParams({ book })
  const form = new FormData()
  form.append('file', file, file.name)
  return request<ContactImportResult>(`/contacts/import?${params.toString()}`, {
    method: 'POST',
    body: form,
  })
}

export function exportContacts(format: 'vcard' | 'csv', book: ContactBook = 'default'): Promise<Blob> {
  const params = new URLSearchParams({ book, format })
  return requestBlob(`/contacts/export?${params.toString()}`)
}

export function dedupeContacts(): Promise<ContactDedupeResult> {
  return request<ContactDedupeResult>('/contacts/dedupe', { method: 'POST' })
}

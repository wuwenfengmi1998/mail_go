import { request, requestBlob } from './http'
import type {
  Folder,
  MessageDetail,
  MessageSummary,
  Paginated,
  RecipientSuggestion,
  ReplyChainPage,
  SearchMessagePage,
} from './types'

export function getFolders(): Promise<{ items: Folder[] }> {
  return request<{ items: Folder[] }>('/folders')
}

export function createFolder(name: string): Promise<{ name: string }> {
  return request<{ name: string }>('/folders', {
    method: 'POST',
    body: JSON.stringify({ name }),
  })
}

export function renameFolder(name: string, newName: string): Promise<{ name: string }> {
  return request<{ name: string }>(`/folders/${encodeURIComponent(name)}`, {
    method: 'PUT',
    body: JSON.stringify({ name: newName }),
  })
}

export function deleteFolder(name: string): Promise<void> {
  return request<void>(`/folders/${encodeURIComponent(name)}`, { method: 'DELETE' })
}

export function moveMessages(ids: number[], folder: string): Promise<{ moved: number }> {
  return request<{ moved: number }>('/messages/move', {
    method: 'PUT',
    body: JSON.stringify({ ids, folder }),
  })
}

export function getMessages(
  folder: string,
  page = 1,
  pageSize = 20,
): Promise<Paginated<MessageSummary>> {
  const params = new URLSearchParams({
    page: String(page),
    page_size: String(pageSize),
  })
  return request<Paginated<MessageSummary>>(
    `/folders/${encodeURIComponent(folder)}/messages?${params.toString()}`,
  )
}

export interface SearchMessagesParams {
  q: string
  folder?: string
  includeTrashJunk?: boolean
  page?: number
  pageSize?: number
}

export function searchMessages(
  options: SearchMessagesParams,
): Promise<SearchMessagePage> {
  const params = new URLSearchParams({
    q: options.q,
    page: String(options.page ?? 1),
    page_size: String(options.pageSize ?? 20),
  })
  if (options.folder) {
    params.set('folder', options.folder)
  }
  if (options.includeTrashJunk) {
    params.set('include_trash_junk', '1')
  }
  return request<SearchMessagePage>(`/search/messages?${params.toString()}`)
}

export function getReplyChain(
  id: number,
  offset = 0,
  limit = 20,
): Promise<ReplyChainPage> {
  const params = new URLSearchParams({
    offset: String(offset),
    limit: String(limit),
  })
  return request<ReplyChainPage>(`/messages/${id}/reply-chain?${params.toString()}`)
}

export function getMessage(id: number): Promise<MessageDetail> {
  return request<MessageDetail>(`/messages/${id}`)
}

export type CalendarInviteAction = 'accept' | 'tentative' | 'decline' | 'remove'

export function respondCalendarInvite(
  id: number,
  action: CalendarInviteAction,
  eventETag?: string,
): Promise<{ response: string; uid: string }> {
  return request<{ response: string; uid: string }>(
    `/messages/${id}/calendar-invite/respond`,
    {
      method: 'POST',
      body: JSON.stringify({ action, event_etag: eventETag }),
    },
  )
}

export function deleteMessage(id: number): Promise<{ action: 'trashed' | 'purged' }> {
  return request<{ action: 'trashed' | 'purged' }>(`/messages/${id}`, { method: 'DELETE' })
}

export function restoreMessage(id: number): Promise<void> {
  return request<void>(`/messages/${id}/restore`, { method: 'POST' })
}

export function purgeMessage(id: number): Promise<void> {
  return request<void>(`/messages/${id}/permanent`, { method: 'DELETE' })
}

export function emptyFolder(name: string): Promise<void> {
  return request<void>(`/folders/${encodeURIComponent(name)}/empty`, { method: 'POST' })
}

export function sendMessage(form: FormData): Promise<{ id: number }> {
  return request<{ id: number }>('/messages', { method: 'POST', body: form })
}

export function getRecipientSuggestions(
  query: string,
): Promise<{ items: RecipientSuggestion[] }> {
  const params = new URLSearchParams()
  const trimmed = query.trim()
  if (trimmed) {
    params.set('q', trimmed)
  }
  const suffix = params.toString()
  return request<{ items: RecipientSuggestion[] }>(
    `/recipients${suffix ? `?${suffix}` : ''}`,
  )
}

export function downloadAttachment(id: number): Promise<Blob> {
  return requestBlob(`/attachments/${id}`)
}

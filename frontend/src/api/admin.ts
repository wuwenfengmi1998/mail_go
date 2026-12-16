import { request, requestBlob } from './http'
import type {
  AdminAttachment,
  AdminDashboard,
  AvatarSettings,
  BanItem,
  ConnectionsPage,
  DnsHints,
  DomainInfo,
  MessageDetail,
  MessageSummary,
  OutboundPage,
  Paginated,
  ProtocolLogPage,
  UnmatchedMailDetail,
  UnmatchedMailPage,
  UnmatchedMailSettings,
  User,
} from './types'

export interface DomainPayload {
  name?: string
  smtp_port: number
  imap_port: number
  pop3_port: number
  tls_enabled: boolean
  tls_private_key?: string
  tls_public_cert?: string
  regenerate_dkim?: boolean
}

export interface UserPayload {
  username: string
  password?: string
  domain_id: number
  quota_gb: number
  is_active: boolean
  is_admin: boolean
  language: string
}

export function getDashboard(): Promise<AdminDashboard> {
  return request<AdminDashboard>('/admin/dashboard')
}

export function getDomains(page = 1, pageSize = 20): Promise<Paginated<DomainInfo>> {
  return request<Paginated<DomainInfo>>(`/admin/domains?page=${page}&page_size=${pageSize}`)
}

export function getDomainOptions(): Promise<{ items: DomainInfo[] }> {
  return request<{ items: DomainInfo[] }>('/admin/domain-options')
}

export function getDomain(id: number): Promise<DomainInfo> {
  return request<DomainInfo>(`/admin/domains/${id}`)
}

export function createDomain(payload: DomainPayload): Promise<DomainInfo> {
  return request<DomainInfo>('/admin/domains', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateDomain(id: number, payload: DomainPayload): Promise<DomainInfo> {
  return request<DomainInfo>(`/admin/domains/${id}`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deleteDomain(id: number): Promise<void> {
  return request<void>(`/admin/domains/${id}`, { method: 'DELETE' })
}

export function fetchCaddyCert(id: number): Promise<{ message: string }> {
  return request<{ message: string }>(`/admin/domains/${id}/fetch-caddy-cert`, {
    method: 'POST',
  })
}

export function getDnsHints(id: number): Promise<DnsHints> {
  return request<DnsHints>(`/admin/domains/${id}/dns`)
}

export function getUsers(page = 1, pageSize = 20): Promise<Paginated<User>> {
  return request<Paginated<User>>(`/admin/users?page=${page}&page_size=${pageSize}`)
}

export function getUser(id: number): Promise<User> {
  return request<User>(`/admin/users/${id}`)
}

export function createUser(payload: UserPayload): Promise<User> {
  return request<User>('/admin/users', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateUser(id: number, payload: UserPayload): Promise<User> {
  return request<User>(`/admin/users/${id}`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deleteUser(id: number): Promise<void> {
  return request<void>(`/admin/users/${id}`, { method: 'DELETE' })
}

export function getMails(
  page = 1,
  pageSize = 20,
  folder = '',
): Promise<Paginated<MessageSummary>> {
  const params = new URLSearchParams({ page: String(page), page_size: String(pageSize) })
  if (folder) {
    params.set('folder', folder)
  }
  return request<Paginated<MessageSummary>>(`/admin/mails?${params.toString()}`)
}

export function getMail(id: number): Promise<MessageDetail> {
  return request<MessageDetail>(`/admin/mails/${id}`)
}

export function downloadAdminAttachment(id: number): Promise<Blob> {
  return requestBlob(`/admin/attachments/${id}`)
}

export function getAttachments(
  page = 1,
  pageSize = 20,
  query = '',
): Promise<Paginated<AdminAttachment>> {
  const params = new URLSearchParams({ page: String(page), page_size: String(pageSize) })
  if (query) {
    params.set('q', query)
  }
  return request<Paginated<AdminAttachment>>(`/admin/attachments?${params.toString()}`)
}

export function deleteAdminAttachment(id: number): Promise<void> {
  return request<void>(`/admin/attachments/${id}`, { method: 'DELETE' })
}

export function recalculateUserUsage(): Promise<{ updated_users: number }> {
  return request<{ updated_users: number }>('/admin/users/recalculate-usage', { method: 'POST' })
}

export function getOutbound(
  page = 1,
  pageSize = 20,
  status = '',
): Promise<OutboundPage> {
  const params = new URLSearchParams({ page: String(page), page_size: String(pageSize) })
  if (status) {
    params.set('status', status)
  }
  return request<OutboundPage>(`/admin/outbound?${params.toString()}`)
}

export function retryOutbound(id: number): Promise<void> {
  return request<void>(`/admin/outbound/${id}/retry`, { method: 'POST' })
}

export function cancelOutbound(id: number): Promise<void> {
  return request<void>(`/admin/outbound/${id}/cancel`, { method: 'POST' })
}

export function getBans(page = 1, pageSize = 20): Promise<Paginated<BanItem>> {
  return request<Paginated<BanItem>>(`/admin/bans?page=${page}&page_size=${pageSize}`)
}

export function unban(id: number): Promise<void> {
  return request<void>(`/admin/bans/${id}`, { method: 'DELETE' })
}

export interface ProtocolLogFilters {
  page: number
  pageSize: number
  protocol: string
  success: string
  ip: string
  username: string
  from: string
  to: string
}

export function getProtocolLogs(filters: ProtocolLogFilters): Promise<ProtocolLogPage> {
  const params = new URLSearchParams({
    page: String(filters.page),
    page_size: String(filters.pageSize),
  })
  if (filters.protocol) params.set('protocol', filters.protocol)
  if (filters.success) params.set('success', filters.success)
  if (filters.ip) params.set('ip', filters.ip)
  if (filters.username) params.set('username', filters.username)
  if (filters.from) params.set('from', filters.from)
  if (filters.to) params.set('to', filters.to)
  return request<ProtocolLogPage>(`/admin/protocol-logs?${params.toString()}`)
}

export function cleanupProtocolLogs(): Promise<void> {
  return request<void>('/admin/protocol-logs/cleanup', { method: 'POST' })
}

export function getConnections(): Promise<ConnectionsPage> {
  return request<ConnectionsPage>('/admin/connections')
}

export function disconnectConnection(id: number): Promise<void> {
  return request<void>(`/admin/connections/${id}/disconnect`, { method: 'POST' })
}

export interface UnmatchedMailFilters {
  page: number
  pageSize: number
  q: string
  kind: string
  from: string
  to: string
}

export function getUnmatchedMails(filters: UnmatchedMailFilters): Promise<UnmatchedMailPage> {
  const params = new URLSearchParams({
    page: String(filters.page),
    page_size: String(filters.pageSize),
  })
  if (filters.q) params.set('q', filters.q)
  if (filters.kind) params.set('kind', filters.kind)
  if (filters.from) params.set('from', filters.from)
  if (filters.to) params.set('to', filters.to)
  return request<UnmatchedMailPage>(`/admin/unmatched-mails?${params.toString()}`)
}

export function getUnmatchedMail(id: number): Promise<UnmatchedMailDetail> {
  return request<UnmatchedMailDetail>(`/admin/unmatched-mails/${id}`)
}

export function deleteUnmatchedMail(id: number): Promise<void> {
  return request<void>(`/admin/unmatched-mails/${id}`, { method: 'DELETE' })
}

export function batchDeleteUnmatchedMails(
  ids: number[],
): Promise<{ deleted: number; freed_bytes: number }> {
  return request<{ deleted: number; freed_bytes: number }>('/admin/unmatched-mails/batch-delete', {
    method: 'POST',
    body: JSON.stringify({ ids }),
  })
}

export function clearUnmatchedMails(): Promise<{ deleted: number; freed_bytes: number }> {
  return request<{ deleted: number; freed_bytes: number }>('/admin/unmatched-mails/clear', {
    method: 'POST',
  })
}

export function updateUnmatchedSettings(payload: {
  enabled?: boolean
  quota_gb?: number
}): Promise<UnmatchedMailSettings> {
  return request<UnmatchedMailSettings>('/admin/unmatched-mails/settings', {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function downloadUnmatchedAttachment(id: number): Promise<Blob> {
  return requestBlob(`/admin/unmatched-mail-attachments/${id}`)
}

export function getAvatarSettings(): Promise<AvatarSettings> {
  return request<AvatarSettings>('/admin/avatar-settings')
}

export function updateAvatarSettings(payload: {
  enabled?: boolean
  url_template?: string
  proxy?: boolean
}): Promise<AvatarSettings> {
  return request<AvatarSettings>('/admin/avatar-settings', {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

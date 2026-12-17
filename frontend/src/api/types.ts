export interface AvatarConfig {
  enabled: boolean
  proxy: boolean
  url_template: string
}

export interface SiteConfig {
  name: string
  timezone: string
  oauth2_enabled: boolean
  oauth2_provider: string
  ldap_enabled: boolean
  avatar: AvatarConfig
}

export interface AvatarSettings {
  enabled: boolean
  url_template: string
  proxy: boolean
}

export interface DomainInfo {
  id: number
  name: string
  smtp_port: number
  imap_port: number
  pop3_port: number
  tls_enabled: boolean
  tls_cert_path?: string
  dkim_selector?: string
  dkim_public_key?: string
  dkim_configured?: boolean
  tls_cert_configured?: boolean
  tls_public_cert?: string
  created_at?: string
  updated_at?: string
}

export interface User {
  id: number
  username: string
  email: string
  domain: { id: number; name: string }
  quota_bytes: number
  used_bytes: number
  is_active: boolean
  is_admin: boolean
  must_change_password: boolean
  language: string
  signature: string
  created_at: string
}

export interface ForwardingRule {
  id: number
  match_subject: string
  recipients: string[]
}

export interface AutoReplyRule {
  id: number
  match_subject: string
  text_content: string
  html_content: string
  permanent: boolean
  start_date: string
  end_date: string
  expired: boolean
  not_started: boolean
  active: boolean
}

export interface AutoClassifyRule {
  id: number
  match_type: 'sender' | 'subject'
  match_subject: string
  match_senders: string[]
  target_folder: string
}

export interface Folder {
  name: string
  special_use: string
  subscribed: boolean
  total: number
  unseen: number
}

export interface Attachment {
  id: number
  file_name: string
  file_size: number
  content_type: string
}

export interface AdminAttachment {
  id: number
  message_id: number
  message_exists: boolean
  message_subject: string
  user_id: number
  owner_username: string
  owner_email: string
  file_name: string
  file_size: number
  content_type: string
  created_at: string
}

export interface RecipientSuggestion {
  name: string
  email: string
}

export interface MessageSummary {
  id: number
  user_id: number
  folder: string
  from_addr: string
  from_name: string
  from_email: string
  to_addr: string
  to_name: string
  to_email: string
  cc_addr: string
  subject: string
  snippet: string
  has_html: boolean
  auth_spf: string
  auth_dkim: string
  auth_dmarc: string
  auth_detail: string
  is_read: boolean
  is_flagged: boolean
  date: string
  owner_username?: string
}

export interface CalendarInviteAddress {
  name: string
  email: string
}

export interface CalendarInviteAttendee extends CalendarInviteAddress {
  partstat?: string
  role?: string
}

export interface CalendarInvite {
  method: string
  uid: string
  sequence: number
  summary: string
  description?: string
  location: string
  start: string
  end: string
  all_day: boolean
  organizer?: CalendarInviteAddress
  attendees?: CalendarInviteAttendee[]
  attendee?: CalendarInviteAttendee
  can_respond: boolean
  can_remove?: boolean
  event_etag?: string
  event_title?: string
  cancelled: boolean
  response?: string
}

export interface MessageDetail extends MessageSummary {
  reply_to?: string
  reply_chain?: MessageDetail[]
  reply_chain_has_more?: boolean
  reply_chain_next_offset?: number
  text_body: string
  html_body: string
  attachments: Attachment[]
  calendar_invite?: CalendarInvite
}

export interface ReplyChainPage {
  items: MessageDetail[]
  has_more: boolean
  next_offset: number
}

export type ContactBook = 'default' | 'collected'

export interface ContactField {
  type: string
  value: string
}

export interface ContactAddress {
  street: string
  city: string
  region: string
  postal_code: string
  country: string
}

export interface Contact {
  id: number
  uid: string
  etag: string
  fn: string
  family_name: string
  given_name: string
  nickname: string
  emails: ContactField[]
  phones: ContactField[]
  organization: string
  title: string
  address: ContactAddress
  birthday: string
  url: string
  note: string
  photo: string
  updated_at: string
}

export interface ContactInput {
  fn: string
  family_name: string
  given_name: string
  nickname: string
  emails: ContactField[]
  phones: ContactField[]
  organization: string
  title: string
  address: ContactAddress
  birthday: string
  url: string
  note: string
  photo?: string
  etag?: string
}

export interface CalendarEvent {
  id: number
  uid: string
  etag: string
  title: string
  description: string
  location: string
  start: string
  end: string
  all_day: boolean
  rrule: string
  recurring: boolean
  organizer?: string
  attendees: string[]
  sequence: number
  updated_at: string
}

export interface CalendarEventMutation extends CalendarEvent {
  invite_failed?: string[]
}

export interface CalendarEventInput {
  title: string
  description: string
  location: string
  start: string
  end: string
  all_day: boolean
  rrule: string
  attendees?: string[]
  etag?: string
}

export interface CalendarEventOccurrence {
  id: string
  resource_id: number
  title: string
  description: string
  location: string
  start: string
  end: string
  all_day: boolean
  rrule?: string
  recurring: boolean
  occurrence_start?: string
}

export interface TodoItem {
  id: number
  uid: string
  etag: string
  title: string
  description: string
  start: string
  due: string
  status: string
  percent_complete: number
  priority: number
  completed: boolean
  completed_at: string
  updated_at: string
}

export interface TodoInput {
  title: string
  description: string
  start: string
  due: string
  priority: number
  completed: boolean
  etag?: string
}

export interface Paginated<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export interface SearchMessagePage extends Paginated<MessageSummary> {
  query?: string
  terms?: string[]
}

export interface AdminDashboard {
  domain_count: number
  user_count: number
  total_mails: number
  inbox_count: number
  sent_count: number
  drafts_count: number
  junk_count: number
  trash_count: number
  total_size: number
  inbox_size: number
  sent_size: number
  today_received: number
  today_sent: number
  week_received: number
  week_sent: number
  ban_count: number
}

export interface DnsHints {
  domain: DomainInfo
  mx: string
  spf: string
  dkim: string
  dmarc: string
}

export interface OutboundItem {
  id: number
  message_id: string
  user_id: number
  from_addr: string
  to_addr: string
  recipient_dom: string
  status: string
  attempts: number
  next_attempt_at: string
  last_response: string
  last_error: string
  completed_at: string | null
  created_at: string
}

export interface OutboundPage extends Paginated<OutboundItem> {
  status_counts: Record<string, number>
}

export interface BanItem {
  id: number
  ip_address: string
  reason: string
  fail_count: number
  ban_count: number
  expires_at: string
  created_at: string
  updated_at: string
  active: boolean
}

export interface ProtocolLog {
  id: number
  protocol: string
  port: number
  client_ip: string
  username: string
  success: boolean
  fail_reason: string
  detail: string
  msg_count: number
  duration_ms: number
  created_at: string
}

export interface ProtocolLogPage extends Paginated<ProtocolLog> {
  keep_days: number
  today_stats: Record<string, { success: number; fail: number }>
  all_stats: Record<string, { success: number; fail: number }>
}

export interface ConnectionInfo {
  id: number
  protocol: string
  ip: string
  port: number
  user: string
  tls: boolean
  connected: string
  last_active: string
}

export interface ConnectionsPage {
  items: ConnectionInfo[]
  counts: { total: number; smtp: number; imap: number; pop3: number }
}

export interface UnmatchedMail {
  id: number
  envelope_from: string
  envelope_to: string
  kind: 'unknown_user' | 'unknown_domain' | 'sender_auth_failed' | string
  client_ip: string
  helo: string
  message_id: string
  from_addr: string
  from_name: string
  from_email: string
  to_addr: string
  subject: string
  size_bytes: number
  auth_spf: string
  auth_dkim: string
  auth_dmarc: string
  auth_detail: string
  created_at: string
  text_body?: string
  html_body?: string
  raw_data?: string
  attachments?: Attachment[]
}

export interface UnmatchedMailDetail extends UnmatchedMail {
  text_body: string
  html_body: string
  raw_data: string
  attachments: Attachment[]
}

export interface UnmatchedMailPage extends Paginated<UnmatchedMail> {
  enabled: boolean
  quota_bytes: number
  used_bytes: number
}

export interface UnmatchedMailSettings {
  enabled: boolean
  quota_bytes: number
  used_bytes: number
}

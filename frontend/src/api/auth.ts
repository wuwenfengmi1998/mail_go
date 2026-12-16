import { request, type BanInfo } from './http'
import type { AutoClassifyRule, AutoReplyRule, ForwardingRule, SiteConfig, User } from './types'

export interface LoginResponse {
  user: User
}

export interface BanStatus {
  banned: boolean
  ban?: BanInfo
}

export function getSite(): Promise<SiteConfig> {
  return request<SiteConfig>('/site')
}

export function getBanStatus(): Promise<BanStatus> {
  return request<BanStatus>('/ban-status')
}

export function login(email: string, password: string): Promise<LoginResponse> {
  return request<LoginResponse>('/auth/login', {
    method: 'POST',
    body: JSON.stringify({ email, password }),
  })
}

export function ldapLogin(username: string, password: string): Promise<LoginResponse> {
  return request<LoginResponse>('/auth/ldap', {
    method: 'POST',
    body: JSON.stringify({ username, password }),
  })
}

export function logout(): Promise<void> {
  return request<void>('/auth/logout', { method: 'POST' })
}

export function getMe(): Promise<User> {
  return request<User>('/me')
}

export function updatePassword(payload: {
  old_password: string
  new_password: string
  confirm_password: string
}): Promise<void> {
  return request<void>('/me/password', {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function updateLanguage(language: string): Promise<void> {
  return request<void>('/me/language', {
    method: 'PUT',
    body: JSON.stringify({ language }),
  })
}

export function updateSignature(signature: string): Promise<void> {
  return request<void>('/me/signature', {
    method: 'PUT',
    body: JSON.stringify({ signature }),
  })
}

export interface ForwardingRuleInput {
  match_subject: string
  recipients: string[]
}

export interface ForwardingRulesResponse {
  items: ForwardingRule[]
}

export function getForwardingRules(): Promise<ForwardingRulesResponse> {
  return request<ForwardingRulesResponse>('/me/forwarding-rules')
}

export function updateForwardingRules(
  rules: ForwardingRuleInput[],
): Promise<ForwardingRulesResponse> {
  return request<ForwardingRulesResponse>('/me/forwarding-rules', {
    method: 'PUT',
    body: JSON.stringify({ rules }),
  })
}

export interface AutoReplyRuleInput {
  match_subject: string
  text_content: string
  html_content: string
  permanent: boolean
  start_date: string
  end_date: string
}

export interface AutoReplyRulesResponse {
  items: AutoReplyRule[]
}

export function getAutoReplyRules(): Promise<AutoReplyRulesResponse> {
  return request<AutoReplyRulesResponse>('/me/auto-reply-rules')
}

export function updateAutoReplyRules(
  rules: AutoReplyRuleInput[],
): Promise<AutoReplyRulesResponse> {
  return request<AutoReplyRulesResponse>('/me/auto-reply-rules', {
    method: 'PUT',
    body: JSON.stringify({ rules }),
  })
}

export interface AutoClassifyRuleInput {
  match_type: 'sender' | 'subject'
  match_subject: string
  match_senders: string[]
  target_folder: string
}

export interface AutoClassifyRulesResponse {
  items: AutoClassifyRule[]
}

export function getAutoClassifyRules(): Promise<AutoClassifyRulesResponse> {
  return request<AutoClassifyRulesResponse>('/me/auto-classify-rules')
}

export function updateAutoClassifyRules(
  rules: AutoClassifyRuleInput[],
): Promise<AutoClassifyRulesResponse> {
  return request<AutoClassifyRulesResponse>('/me/auto-classify-rules', {
    method: 'PUT',
    body: JSON.stringify({ rules }),
  })
}

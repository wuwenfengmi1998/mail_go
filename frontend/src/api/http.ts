import { i18n } from '@/i18n'

export class ApiError extends Error {
  readonly status: number
  readonly code?: string
  readonly ban?: BanInfo

  constructor(status: number, message: string, code?: string, ban?: BanInfo) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.ban = ban
  }
}

export interface BanInfo {
  ip_address: string
  reason: string
  fail_count: number
  ban_count: number
  expires_at: string
}

let unauthorizedHandler: (() => void) | null = null
let passwordChangeHandler: (() => void) | null = null
let bannedHandler: ((ban: BanInfo | null) => void) | null = null

export function setUnauthorizedHandler(handler: (() => void) | null) {
  unauthorizedHandler = handler
}

export function setPasswordChangeHandler(handler: (() => void) | null) {
  passwordChangeHandler = handler
}

export function setBannedHandler(handler: ((ban: BanInfo | null) => void) | null) {
  bannedHandler = handler
}

async function parseError(response: Response): Promise<ApiError> {
  let message = response.statusText
  let code: string | undefined
  let ban: BanInfo | null = null
  try {
    const data = (await response.json()) as {
      error?: string
      code?: string
      ban?: BanInfo
    }
    if (data.error) {
      message = data.error
    }
    if (data.code) {
      code = data.code
    }
    if (data.ban) {
      ban = data.ban
    }
  } catch {
    // 忽略非 JSON 错误响应
  }
  if (code === 'banned') {
    bannedHandler?.(ban)
  } else if (code === 'password_change_required') {
    passwordChangeHandler?.()
  }
  return new ApiError(response.status, message, code, ban ?? undefined)
}

function buildHeaders(init?: RequestInit): Headers {
  const headers = new Headers(init?.headers)
  if (init?.body && !(init.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }
  if (!headers.has('Accept-Language')) {
    headers.set('Accept-Language', i18n.global.locale.value)
  }
  return headers
}

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response
  try {
    response = await fetch(`/api${path}`, { ...init, headers: buildHeaders(init) })
  } catch {
    throw new ApiError(0, 'network error')
  }

  const isAuthPath = path.startsWith('/auth/') || path === '/me' || path === '/site'
  if (response.status === 401 && !isAuthPath) {
    unauthorizedHandler?.()
  }

  if (!response.ok) {
    throw await parseError(response)
  }

  if (response.status === 204) {
    return undefined as T
  }
  return (await response.json()) as T
}

export async function requestBlob(path: string): Promise<Blob> {
  let response: Response
  try {
    response = await fetch(`/api${path}`, { headers: buildHeaders() })
  } catch {
    throw new ApiError(0, 'network error')
  }
  if (response.status === 401) {
    unauthorizedHandler?.()
  }
  if (!response.ok) {
    throw await parseError(response)
  }
  return response.blob()
}

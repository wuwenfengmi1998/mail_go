type Translator = (key: string, named?: Record<string, unknown>) => string

export function formatBytes(bytes: number): string {
  if (!bytes || bytes < 0) {
    return '0 B'
  }
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let value = bytes
  let index = 0
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024
    index++
  }
  const digits = index === 0 ? 0 : 1
  return `${value.toFixed(digits)} ${units[index]}`
}

function formatToParts(value: string | Date, timezone: string) {
  const date = value instanceof Date ? value : new Date(value)
  const formatter = new Intl.DateTimeFormat('en-CA', {
    timeZone: timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  })
  const parts = formatter.formatToParts(date)
  const pick = (type: string) => parts.find((part) => part.type === type)?.value ?? ''
  return {
    year: pick('year'),
    month: pick('month'),
    day: pick('day'),
    hour: pick('hour'),
    minute: pick('minute'),
  }
}

export function formatDateTime(
  value: string | Date | null | undefined,
  locale: string,
  timezone: string,
  withSeconds = true,
): string {
  if (!value) {
    return '—'
  }
  const date = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(date.getTime())) {
    return '—'
  }
  return new Intl.DateTimeFormat(locale, {
    timeZone: timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: 'numeric',
    minute: '2-digit',
    ...(withSeconds ? { second: '2-digit' as const } : {}),
    hour12: true,
  }).format(date)
}

export function formatShortDate(
  value: string | Date,
  locale: string,
  timezone: string,
): string {
  const date = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(date.getTime())) {
    return '—'
  }
  const target = formatToParts(date, timezone)
  const now = formatToParts(new Date(), timezone)

  const time = new Intl.DateTimeFormat(locale, {
    timeZone: timezone,
    hour: 'numeric',
    minute: '2-digit',
    hour12: true,
  }).format(date)

  if (target.year === now.year && target.month === now.month && target.day === now.day) {
    return time
  }
  const day = new Intl.DateTimeFormat(locale, {
    timeZone: timezone,
    month: '2-digit',
    day: '2-digit',
  }).format(date)
  if (target.year === now.year) {
    return `${day} ${time}`
  }
  const fullDay = new Intl.DateTimeFormat(locale, {
    timeZone: timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).format(date)
  return `${fullDay} ${time}`
}

export function formatDuration(milliseconds: number): string {
  if (!milliseconds || milliseconds < 0) {
    return '0s'
  }
  const seconds = Math.floor(milliseconds / 1000)
  if (seconds < 60) {
    return `${seconds}s`
  }
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) {
    return `${minutes}m ${seconds % 60}s`
  }
  const hours = Math.floor(minutes / 60)
  if (hours < 24) {
    return `${hours}h ${minutes % 60}m`
  }
  const days = Math.floor(hours / 24)
  return `${days}d ${hours % 24}h`
}

export function folderLabel(t: Translator, name: string): string {
  switch (name.toUpperCase()) {
    case 'INBOX':
      return t('folders.inbox')
    case 'SENT':
      return t('folders.sent')
    case 'DRAFTS':
      return t('folders.drafts')
    case 'JUNK':
      return t('folders.junk')
    case 'TRASH':
      return t('folders.trash')
    default:
      return name
  }
}

export function authLabel(t: Translator, result: string): string {
  switch (result) {
    case 'pass':
      return t('mail.view.authPass')
    case 'fail':
      return t('mail.view.authFail')
    case 'softfail':
      return t('mail.view.authSoftfail')
    case 'neutral':
      return t('mail.view.authNeutral')
    case 'none':
      return t('mail.view.authNone')
    case 'temperror':
      return t('mail.view.authTemperror')
    case 'permerror':
      return t('mail.view.authPermerror')
    default:
      return result
  }
}

export function initial(value: string): string {
  const trimmed = value.trim()
  if (!trimmed) {
    return '?'
  }
  return Array.from(trimmed)[0]?.toUpperCase() ?? '?'
}

export function avatarStyle(value: string): Record<string, string> {
  let hash = 0
  for (const char of value) {
    hash = (hash * 31 + (char.codePointAt(0) ?? 0)) % 360
  }
  return {
    background: `hsl(${hash}, 78%, 92%)`,
    color: `hsl(${hash}, 72%, 36%)`,
  }
}

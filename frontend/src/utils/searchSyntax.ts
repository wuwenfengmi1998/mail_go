export interface SearchOperatorDef {
  token: string
  prefix: string
  value?: string
  labelKey: string
  contacts?: boolean
}

export const SEARCH_OPERATORS: SearchOperatorDef[] = [
  { token: 'from:', prefix: 'from', labelKey: 'from', contacts: true },
  { token: 'to:', prefix: 'to', labelKey: 'to', contacts: true },
  { token: 'cc:', prefix: 'cc', labelKey: 'cc', contacts: true },
  { token: 'subject:', prefix: 'subject', labelKey: 'subject' },
  { token: 'body:', prefix: 'body', labelKey: 'body' },
  { token: 'has:attachment', prefix: 'has', value: 'attachment', labelKey: 'hasAttachment' },
  { token: 'is:unread', prefix: 'is', value: 'unread', labelKey: 'isUnread' },
  { token: 'is:read', prefix: 'is', value: 'read', labelKey: 'isRead' },
  { token: 'is:flagged', prefix: 'is', value: 'flagged', labelKey: 'isFlagged' },
  { token: 'is:unflagged', prefix: 'is', value: 'unflagged', labelKey: 'isUnflagged' },
  { token: 'is:answered', prefix: 'is', value: 'answered', labelKey: 'isAnswered' },
  { token: 'is:draft', prefix: 'is', value: 'draft', labelKey: 'isDraft' },
]

const QUERY_PREFIXES = new Set(SEARCH_OPERATORS.map((op) => op.prefix))

export interface SearchTokenContext {
  start: number
  end: number
  token: string
  prefix: string | null
  value: string
}

function tokenRangeAt(
  value: string,
  caret: number,
): { start: number; end: number; token: string } {
  let tokenStart = -1
  let inQuote = false
  for (let i = 0; i <= value.length; i++) {
    const char = i < value.length ? value.charAt(i) : ' '
    const isQuote = char === '"' || char === '“' || char === '”'
    const isSpace = !inQuote && /\s/.test(char)
    if (i === value.length || isSpace) {
      if (tokenStart >= 0) {
        const end = i
        if (caret >= tokenStart && caret <= end) {
          return { start: tokenStart, end, token: value.slice(tokenStart, end) }
        }
        tokenStart = -1
      }
      continue
    }
    if (tokenStart < 0) {
      tokenStart = i
    }
    if (isQuote) {
      inQuote = !inQuote
    }
  }
  return { start: caret, end: caret, token: '' }
}

export function analyzeSearchToken(value: string, caret: number): SearchTokenContext {
  const position = Math.max(0, Math.min(caret, value.length))
  const range = tokenRangeAt(value, position)
  let prefix: string | null = null
  let opValue = ''
  const colon = range.token.indexOf(':')
  if (colon > 0) {
    const candidate = range.token.slice(0, colon).toLowerCase()
    if (QUERY_PREFIXES.has(candidate)) {
      prefix = candidate
      opValue = range.token.slice(colon + 1)
    }
  }
  return { ...range, prefix, value: opValue }
}

function stripQuotes(value: string): string {
  let result = value.trim()
  if (
    (result.startsWith('"') && result.endsWith('"')) ||
    (result.startsWith('“') && result.endsWith('”'))
  ) {
    result = result.slice(1, -1)
  } else if (result.startsWith('"') || result.startsWith('“')) {
    result = result.slice(1)
  }
  return result.trim()
}

// 地址类操作符（from:/to:/cc:）后的查询值；非地址操作符返回 null。
export function contactQueryForToken(context: SearchTokenContext): string | null {
  if (!context.prefix) {
    return null
  }
  const def = SEARCH_OPERATORS.find(
    (op) => op.prefix === context.prefix && op.contacts,
  )
  if (!def) {
    return null
  }
  return stripQuotes(context.value)
}

// 静态操作符补全候选：未输入冒号时按前缀匹配操作符；has:/is: 后补全固定值。
export function staticOperatorSuggestions(
  context: SearchTokenContext,
): SearchOperatorDef[] {
  const lower = context.token.trim().toLowerCase()
  if (!lower) {
    return []
  }
  if (context.prefix) {
    if (context.prefix !== 'has' && context.prefix !== 'is') {
      return []
    }
    return SEARCH_OPERATORS.filter(
      (op) =>
        op.value !== undefined &&
        op.token.startsWith(lower) &&
        op.token !== lower,
    )
  }
  if (lower.includes(':')) {
    return []
  }
  return SEARCH_OPERATORS.filter(
    (op) => op.token.startsWith(lower) || op.prefix.startsWith(lower),
  )
}

const COMPLETE_OPERATOR_VALUES: Record<string, Set<string>> = {
  has: new Set(['attachment']),
  is: new Set([
    'unread',
    'read',
    'flagged',
    'unflagged',
    'starred',
    'unstarred',
    'answered',
    'unanswered',
    'draft',
    'deleted',
    'undeleted',
  ]),
}

// 输入是否处于尚未完成的已知条件中（如 from: / is:un / has:att），
// 用于文件夹页实时搜索时避免在输入过程中发送必然报错的半截语法。
export function isIncompleteSearchInput(value: string): boolean {
  const context = analyzeSearchToken(value, value.length)
  if (!context.prefix) {
    return false
  }
  const trimmed = context.value.trim().toLowerCase()
  if (!trimmed) {
    return true
  }
  if (context.prefix === 'has' || context.prefix === 'is') {
    return !COMPLETE_OPERATOR_VALUES[context.prefix]?.has(trimmed)
  }
  return false
}

export function completeSearchToken(
  value: string,
  range: { start: number; end: number },
  completedToken: string,
  appendSpace = true,
): { value: string; caret: number } {
  const before = value.slice(0, range.start)
  const after = value.slice(range.end)
  const needsSpace = appendSpace && !/^\s/.test(after)
  const replacement = completedToken + (needsSpace ? ' ' : '')
  return {
    value: `${before}${replacement}${after}`,
    caret: before.length + replacement.length,
  }
}

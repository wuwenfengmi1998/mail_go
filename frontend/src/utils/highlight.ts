export interface HighlightPart {
  text: string
  match: boolean
}

// 与后端 ParseSearchQuery 保持一致的简单分词：空白分隔，引号内保留短语，
// 大小写不敏感去重，最多 8 个关键词。
export function parseSearchTerms(query: string): string[] {
  const terms: string[] = []
  let buffer = ''
  let inQuote = false
  const seen = new Set<string>()

  const flush = () => {
    const term = buffer.trim()
    buffer = ''
    if (!term || terms.length >= 8) {
      return
    }
    const key = term.toLowerCase()
    if (seen.has(key)) {
      return
    }
    seen.add(key)
    terms.push(term)
  }

  for (const char of query) {
    if (char === '"' || char === '“' || char === '”') {
      if (inQuote) {
        flush()
        inQuote = false
      } else {
        inQuote = true
      }
    } else if (/\s/.test(char) && !inQuote) {
      flush()
    } else {
      buffer += char
    }
  }
  flush()
  return terms
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

// 把文本切分为命中/未命中片段，供模板渲染 <mark>（不使用 v-html）。
export function highlightParts(text: string, terms: string[]): HighlightPart[] {
  if (!text) {
    return []
  }
  const valid = terms.filter((term) => term.trim() !== '')
  if (!valid.length) {
    return [{ text, match: false }]
  }
  const pattern = valid
    .slice()
    .sort((a, b) => b.length - a.length)
    .map(escapeRegExp)
    .join('|')
  const regex = new RegExp(`(${pattern})`, 'gi')
  const parts: HighlightPart[] = []
  let last = 0
  for (const match of text.matchAll(regex)) {
    const index = match.index ?? 0
    if (index > last) {
      parts.push({ text: text.slice(last, index), match: false })
    }
    parts.push({ text: match[0], match: true })
    last = index + match[0].length
  }
  if (last < text.length) {
    parts.push({ text: text.slice(last), match: false })
  }
  return parts.length ? parts : [{ text, match: false }]
}

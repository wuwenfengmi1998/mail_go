export interface HighlightPart {
  text: string
  match: boolean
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

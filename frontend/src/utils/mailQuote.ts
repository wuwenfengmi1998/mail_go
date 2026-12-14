// 识别邮件正文中的历史引用内容（Outlook / Gmail / Apple Mail /
// Thunderbird 等常见格式），供查看页折叠为“历史邮件”卡片。
// 所有 HTML 解析只通过 DOMParser 完成，不执行脚本；历史 HTML 仍由
// sandbox iframe 渲染。

export interface QuoteMeta {
  from?: string
  to?: string
  date?: string
  subject?: string
  attribution?: string
}

export interface TextQuoteResult {
  body: string
  quoted: string
  meta: QuoteMeta
  hasQuote: boolean
}

export interface HtmlQuoteResult {
  bodyHtml: string
  quotedHtml: string
  meta: QuoteMeta
  hasQuote: boolean
}

const ORIGINAL_MARKER_RE =
  /^\s*-{2,}\s*(?:Original Message|原始邮件|Forwarded message|转发邮件)\s*-{2,}\s*$/i
const QUOTE_SEPARATOR_RE = /^\s*_{10,}\s*$/
const HEADER_START_RE = /^\s*(?:From|发件人)\s*[:：]\s*/i
const HEADER_FIELD_RE = /^\s*(?:Sent|Date|发送时间|日期|To|收件人|Subject|主题)\s*[:：]\s*/i
const SUBJECT_RE = /^\s*(?:Subject|主题)\s*[:：]\s*/i
const QUOTE_PREFIX_RE = /^\s*>/
const ATTRIBUTION_RE =
  /^(?:On[\s\S]*\bwrote\s*[:：]?|在[\s\S]*写道\s*[:：]?|Am[\s\S]*\bschrieb[\s\S]*[:：]?)$/i

const FIELD_RES: Array<[keyof QuoteMeta, RegExp]> = [
  ['from', /^(?:From|发件人)\s*[:：]\s*(.+)$/i],
  ['to', /^(?:To|收件人)\s*[:：]\s*(.+)$/i],
  ['date', /^(?:Sent|Date|发送时间|日期|时间)\s*[:：]\s*(.+)$/i],
  ['subject', /^(?:Subject|主题)\s*[:：]\s*(.+)$/i],
]

function cleanMeta(value: string): string {
  return value.replace(/\s+/g, ' ').trim().slice(0, 300)
}

function metaFromText(text: string): QuoteMeta {
  const meta: QuoteMeta = {}
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim()
    if (!line) {
      continue
    }
    if (!meta.attribution && ATTRIBUTION_RE.test(line)) {
      meta.attribution = cleanMeta(line)
      continue
    }
    for (const [key, re] of FIELD_RES) {
      if (meta[key]) {
        continue
      }
      const match = line.match(re)
      if (match?.[1]) {
        meta[key] = cleanMeta(match[1])
      }
    }
  }
  return meta
}

function hasOutlookHeader(lines: string[], start: number): boolean {
  let hasFrom = false
  let hasField = false
  let hasSubject = false
  const end = Math.min(lines.length, start + 30)
  for (let i = start + 1; i < end; i++) {
    const line = lines[i] ?? ''
    if (HEADER_START_RE.test(line)) {
      hasFrom = true
    }
    if (HEADER_FIELD_RE.test(line)) {
      hasField = true
    }
    if (SUBJECT_RE.test(line)) {
      hasSubject = true
    }
    if (hasFrom && hasField && hasSubject) {
      return true
    }
  }
  return false
}

function quoteStartLine(lines: string[]): number {
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? ''
    if (ORIGINAL_MARKER_RE.test(line)) {
      return i
    }
    if (QUOTE_SEPARATOR_RE.test(line) && hasOutlookHeader(lines, i)) {
      return i
    }
    if (HEADER_START_RE.test(line) && hasOutlookHeader(lines, i)) {
      return i
    }
    if (ATTRIBUTION_RE.test(line)) {
      return i
    }
    if (QUOTE_PREFIX_RE.test(line)) {
      return i
    }
  }
  return -1
}

// 纯文本：返回当前正文与历史引用部分。
export function parseQuotedText(text: string): TextQuoteResult {
  const normalized = (text || '').replace(/\r\n?/g, '\n')
  if (!normalized.trim()) {
    return { body: '', quoted: '', meta: {}, hasQuote: false }
  }
  const lines = normalized.split('\n')
  const start = quoteStartLine(lines)
  if (start < 0) {
    return { body: normalized, quoted: '', meta: {}, hasQuote: false }
  }
  const body = lines.slice(0, start).join('\n').trimEnd()
  const quoted = lines.slice(start).join('\n').trim()
  if (!quoted) {
    return { body: normalized, quoted: '', meta: {}, hasQuote: false }
  }
  return { body, quoted, meta: metaFromText(quoted), hasQuote: true }
}

function textWithBreaks(element: Element): string {
  const clone = element.cloneNode(true) as Element
  clone.querySelectorAll('br').forEach((br) => br.replaceWith('\n'))
  clone
    .querySelectorAll('p, div, tr, li, h1, h2, h3, h4, h5, h6, blockquote')
    .forEach((block) => block.append('\n'))
  return (clone.textContent ?? '').replace(/\u00a0/g, ' ')
}

function looksLikeQuoteHeader(text: string): boolean {
  return (
    /(?:From|发件人)\s*[:：]/i.test(text) &&
    /(?:Sent|Date|发送时间|日期)\s*[:：]/i.test(text) &&
    /(?:Subject|主题)\s*[:：]/i.test(text)
  )
}

function normalizeRoots(roots: Element[]): Element[] {
  const result: Element[] = []
  for (const root of roots) {
    if (result.some((item) => item === root || item.contains(root))) {
      continue
    }
    for (let i = result.length - 1; i >= 0; i--) {
      const item = result[i]
      if (item && root.contains(item)) {
        result.splice(i, 1)
      }
    }
    result.push(root)
  }
  return result
}

function takeTail(start: Element, quoted: HTMLElement): boolean {
  let current: Element | null = start
  let taken = false
  while (current) {
    const next: Element | null = current.nextElementSibling
    quoted.appendChild(current.cloneNode(true))
    current.remove()
    current = next
    taken = true
  }
  return taken
}

function followingText(start: Element): string {
  let text = ''
  let node = start.nextElementSibling
  for (let i = 0; node && i < 3; i++, node = node.nextElementSibling) {
    text += ' ' + textWithBreaks(node)
  }
  return text
}

function bareBlockquoteIsQuote(element: Element): boolean {
  const previous = element.previousElementSibling
  const prefix = previous ? textWithBreaks(previous).trim() : ''
  if (prefix && (ATTRIBUTION_RE.test(prefix) || looksLikeQuoteHeader(prefix))) {
    return true
  }
  const own = textWithBreaks(element).trim().slice(0, 500)
  return (
    ATTRIBUTION_RE.test(own) ||
    looksLikeQuoteHeader(own) ||
    own.split(/\r?\n/).some((line) => /^\s*>/.test(line))
  )
}

// HTML：移除引用容器并返回清理后的正文、历史 HTML 与可提取的元信息。
// 找不到可靠的引用结构时保持原文不变，由调用方回退为完整正文展示。
export function parseQuotedHtml(html: string): HtmlQuoteResult {
  if (!html || !html.trim()) {
    return { bodyHtml: html || '', quotedHtml: '', meta: {}, hasQuote: false }
  }
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const quoted = doc.createElement('div')

  const knownSelectors = [
    '.gmail_quote',
    '.yahoo_quoted',
    '.protonmail_quote',
    '.zmail_quote',
    '.moz-cite-prefix',
  ]
  const candidates: Element[] = []
  for (const selector of knownSelectors) {
    doc.body.querySelectorAll(selector).forEach((element) => candidates.push(element))
  }
  doc.body.querySelectorAll('blockquote').forEach((element) => {
    if (bareBlockquoteIsQuote(element)) {
      candidates.push(element)
    }
  })
  for (const root of normalizeRoots(candidates)) {
    if (root.isConnected) {
      quoted.appendChild(root.cloneNode(true))
      root.remove()
    }
  }

  // Outlook 历史头 + 后续正文：从头部标记一直取到当前父节点的末尾。
  for (const root of Array.from(
    doc.body.querySelectorAll('[id^="divRplyFwdMsg"], .OutlookMessageHeader'),
  )) {
    if (root.isConnected) {
      takeTail(root, quoted)
    }
  }

  // 通用分隔线 + 后续 Outlook 风格头部
  if (!quoted.childNodes.length) {
    for (const hr of Array.from(doc.body.querySelectorAll('hr'))) {
      if (!hr.isConnected) {
        continue
      }
      if (looksLikeQuoteHeader(followingText(hr))) {
        takeTail(hr, quoted)
        break
      }
    }
  }

  // 兜底：寻找只包含历史邮件头字段的最小块，并从该块一直取到末尾。
  if (!quoted.childNodes.length) {
    let marker: Element | null = null
    let markerLength = Number.POSITIVE_INFINITY
    for (const element of Array.from(doc.body.querySelectorAll('div, section, table, tbody, tr'))) {
      const text = textWithBreaks(element).trim()
      if (text.length > 1500 || !looksLikeQuoteHeader(text)) {
        continue
      }
      if (text.length < markerLength) {
        marker = element
        markerLength = text.length
      }
    }
    if (marker) {
      takeTail(marker, quoted)
    }
  }

  const quotedHtml = quoted.innerHTML.trim()
  if (!quotedHtml) {
    return { bodyHtml: html, quotedHtml: '', meta: {}, hasQuote: false }
  }
  return {
    bodyHtml: doc.documentElement.outerHTML,
    quotedHtml,
    meta: metaFromText(textWithBreaks(quoted)),
    hasQuote: true,
  }
}

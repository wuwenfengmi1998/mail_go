// 邮件正文在 srcdoc iframe 中渲染。注入只带 target 的 <base>，让正文里的
// 链接默认在新标签页打开：既避免 iframe 自身被导航到禁止被嵌入的站点
// （浏览器会显示“已阻止此内容”），又不影响邮件自带 <base href> 的解析。
// 这里只插入静态标记，不注入任何脚本，正文仍由 sandbox（无 allow-scripts）隔离。
const BLANK_TARGET_BASE = '<base target="_blank">'

export function emailSrcdoc(html: string): string {
  if (!html) return html

  const head = /<head(?:\s[^>]*)?>/i.exec(html)
  if (head) {
    const at = head.index + head[0].length
    return html.slice(0, at) + BLANK_TARGET_BASE + html.slice(at)
  }

  const doctype = /^\s*<!doctype[^>]*>/i.exec(html)
  if (doctype) {
    const at = doctype.index + doctype[0].length
    return html.slice(0, at) + BLANK_TARGET_BASE + html.slice(at)
  }

  return BLANK_TARGET_BASE + html
}

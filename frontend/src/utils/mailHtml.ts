// 邮件正文在 srcdoc iframe 中渲染。注入只带 target 的 <base>，让正文里的
// 链接默认在新标签页打开：既避免 iframe 自身被导航到禁止被嵌入的站点
// （浏览器会显示“已阻止此内容”），又不影响邮件自带 <base href> 的解析。
// 这里只插入静态标记，不注入任何脚本，正文仍由 sandbox（无 allow-scripts）隔离。
const BLANK_TARGET_BASE = '<base target="_blank">'

// 强制 iframe 文档使用浅色配色：暗色模式下父页面的 color-scheme 会继承进
// srcdoc，导致未指定颜色的正文变成白色。注：暗色模式正文靠下面的 filter
// 反转，因此这里仍保持 light，让默认文字在反转前为黑色、反转后为浅色。
const LIGHT_COLOR_SCHEME = '<meta name="color-scheme" content="light">'

// 暗色信纸：正文反向色相（白底→暗底、黑字→浅字），图片/视频等再反向一次
// 恢复原样。注入到 <head> 最前，允许邮件自带样式覆盖背景等细节。
const DARK_MAIL_STYLE = `<style>
html {
  color-scheme: light !important;
  background-color: #16181a !important;
}
body {
  filter: invert(1) hue-rotate(180deg) !important;
}
img, video, svg, canvas {
  filter: invert(1) hue-rotate(180deg) !important;
}
</style>`

export function emailSrcdoc(html: string, dark = false): string {
  if (!html) return html

  const injected = BLANK_TARGET_BASE + LIGHT_COLOR_SCHEME + (dark ? DARK_MAIL_STYLE : '')

  const head = /<head(?:\s[^>]*)?>/i.exec(html)
  if (head) {
    const at = head.index + head[0].length
    return html.slice(0, at) + injected + html.slice(at)
  }

  const doctype = /^\s*<!doctype[^>]*>/i.exec(html)
  if (doctype) {
    const at = doctype.index + doctype[0].length
    return html.slice(0, at) + injected + html.slice(at)
  }

  return injected + html
}

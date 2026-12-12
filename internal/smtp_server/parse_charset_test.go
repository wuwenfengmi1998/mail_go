package smtp_server

import (
	"strings"
	"testing"
)

// 回归测试：非 UTF-8 邮件（Outlook 的 gb2312、Apple/Spamhaus 的 iso-8859-1 等）
// 必须在 parseSMTPMessage 阶段正常解出正文与主题。
//
// 根因回顾：go-message 默认不支持 utf-8/us-ascii 之外的字符集；未注册
// message.CharsetReader 时，NextPart 会直接返回 "unhandled charset"，
// 解析循环提前退出，兜底逻辑把整封原文（含头部与 HTML 源码）写进 text_body。
// 修复方式：mailutil 空白导入 go-message/charset（其 init 注册 CharsetReader）。
func TestParseSMTPMessageNonUTF8Charsets(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		wantSubject  string
		wantText     string
		wantHTMLPart string
	}{
		{
			name: "gb2312",
			// 主题 =?gb2312?B?xOO6ww==?= → 你好
			raw: "From: =?gb2312?B?xOO6ww==?= <sender@outlook.com>\r\n" +
				"To: kevin <kevin@lmve.net>\r\n" +
				"Subject: =?gb2312?B?xOO6ww==?=\r\n" +
				"Date: Sat, 12 Dec 2026 17:17:02 +0000\r\n" +
				"MIME-Version: 1.0\r\n" +
				"Content-Type: multipart/alternative; boundary=\"b1\"\r\n" +
				"\r\n" +
				"--b1\r\n" +
				"Content-Type: text/plain; charset=\"gb2312\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n" +
				"\r\n" +
				"xOO6ww0K\r\n" +
				"--b1\r\n" +
				"Content-Type: text/html; charset=\"gb2312\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n" +
				"\r\n" +
				"<html><body><p>=C4=E3=BA=C3</p></body></html>\r\n" +
				"--b1--\r\n",
			wantSubject:  "你好",
			wantText:     "你好\r\n",
			wantHTMLPart: "<p>你好</p>",
		},
		{
			name: "iso-8859-1",
			// 主题 =?iso-8859-1?Q?caf=E9?= → café
			raw: "From: Cafe <sender@example.com>\r\n" +
				"To: kevin <kevin@lmve.net>\r\n" +
				"Subject: =?iso-8859-1?Q?caf=E9?=\r\n" +
				"Date: Sat, 12 Dec 2026 10:00:00 +0000\r\n" +
				"MIME-Version: 1.0\r\n" +
				"Content-Type: multipart/alternative; boundary=\"b2\"\r\n" +
				"\r\n" +
				"--b2\r\n" +
				"Content-Type: text/plain; charset=\"iso-8859-1\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n" +
				"\r\n" +
				"Y2Fm6Q==\r\n" + // café（latin-1）
				"--b2\r\n" +
				"Content-Type: text/html; charset=\"iso-8859-1\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n" +
				"\r\n" +
				"<html><body>caf=E9</body></html>\r\n" +
				"--b2--\r\n",
			wantSubject:  "café",
			wantText:     "café",
			wantHTMLPart: "café",
		},
		{
			name: "gb18030",
			// 主题 =?gb18030?B?xOO6ww==?= → 你好（GB18030 兼容 GB2312 双字节区）
			raw: "From: HP <sender@hp.com>\r\n" +
				"To: kevin <kevin@lmve.net>\r\n" +
				"Subject: =?gb18030?B?xOO6ww==?=\r\n" +
				"Date: Mon, 3 Nov 2026 10:58:03 +0000\r\n" +
				"MIME-Version: 1.0\r\n" +
				"Content-Type: multipart/alternative; boundary=\"b3\"\r\n" +
				"\r\n" +
				"--b3\r\n" +
				"Content-Type: text/plain; charset=\"GB18030\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n" +
				"\r\n" +
				"xOO6ww0K\r\n" +
				"--b3\r\n" +
				"Content-Type: text/html; charset=\"GB18030\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n" +
				"\r\n" +
				"<html><body><p>=C4=E3=BA=C3</p></body></html>\r\n" +
				"--b3--\r\n",
			wantSubject:  "你好",
			wantText:     "你好\r\n",
			wantHTMLPart: "<p>你好</p>",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseSMTPMessage([]byte(tc.raw))
			if err != nil {
				t.Fatalf("parseSMTPMessage: %v", err)
			}
			if parsed.subject != tc.wantSubject {
				t.Errorf("subject = %q, want %q", parsed.subject, tc.wantSubject)
			}
			if parsed.textBody != tc.wantText {
				t.Errorf("textBody = %q, want %q", parsed.textBody, tc.wantText)
			}
			if !strings.Contains(parsed.htmlBody, tc.wantHTMLPart) {
				t.Errorf("htmlBody = %q, want contains %q", parsed.htmlBody, tc.wantHTMLPart)
			}
			// 兜底分支会把整封原文塞进 textBody，这里显式防回归。
			if strings.Contains(parsed.textBody, "Content-Type:") || strings.Contains(parsed.textBody, "--b") {
				t.Errorf("textBody 看起来是整封原文：%q", parsed.textBody)
			}
		})
	}
}

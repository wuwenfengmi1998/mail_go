package outbound

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
)

// decodeCTE 按声明的 Content-Transfer-Encoding 解码正文（net/mail 不会自动解码）。
func decodeCTE(t *testing.T, cte string, raw []byte) []byte {
	t.Helper()
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		dec, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(raw)))
		if err != nil {
			t.Fatalf("base64 decode: %v", err)
		}
		return dec
	case "quoted-printable":
		dec, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw)))
		if err != nil {
			t.Fatalf("quoted-printable decode: %v", err)
		}
		return dec
	default:
		return raw
	}
}

// readBody 解析报文并按 CTE 解码正文。
func readBody(t *testing.T, msg []byte) (hdr mail.Header, body []byte) {
	t.Helper()
	m, err := mail.ReadMessage(bytes.NewReader(msg))
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	raw, err := io.ReadAll(m.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return m.Header, decodeCTE(t, m.Header.Get("Content-Transfer-Encoding"), raw)
}

// rawPart 是一段未解码的 MIME 部件原文。
type rawPart struct {
	hdr  []byte
	body []byte
}

// splitRawParts 用与 encodeMultipartBody 相同的行扫描方式取部件原文，
// 避免 mime/multipart 自动解码/隐藏 Content-Transfer-Encoding 影响断言。
func splitRawParts(t *testing.T, msg []byte) []rawPart {
	t.Helper()
	hdr, body, ok := splitHeaders(msg)
	if !ok {
		t.Fatalf("no header/body separator in:\n%s", msg)
	}
	mt, params, err := mime.ParseMediaType(headerValue(hdr, "Content-Type"))
	if err != nil {
		t.Fatalf("parse content-type: %v", err)
	}
	if !strings.HasPrefix(mt, "multipart/") {
		t.Fatalf("not multipart: %s", mt)
	}
	delim := "--" + params["boundary"]
	lines := splitLines(body)
	var parts []rawPart
	i := 0
	for i < len(lines) {
		if strings.TrimRight(string(lines[i]), "\r\n") != delim {
			i++
			continue
		}
		i++
		start := i
		for i < len(lines) {
			tl := strings.TrimRight(string(lines[i]), "\r\n")
			if tl == delim || tl == delim+"--" {
				break
			}
			i++
		}
		part := bytes.Join(lines[start:i], nil)
		if isBlank(part) {
			continue
		}
		ph, pb, pok := splitHeaders(part)
		if !pok {
			t.Fatalf("part without header/body separator: %q", part)
		}
		parts = append(parts, rawPart{hdr: ph, body: pb})
	}
	return parts
}

func partCTE(t *testing.T, p rawPart) string {
	t.Helper()
	return headerValue(p.hdr, "Content-Transfer-Encoding")
}

// decodePartBody 按部件 CTE 解码部件正文。
func decodePartBody(t *testing.T, p rawPart) []byte {
	t.Helper()
	return decodeCTE(t, partCTE(t, p), p.body)
}

// normEOL 把 CRLF 归一为 LF，便于跨行尾风格比较。
func normEOL(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// trimEOL 去掉尾部换行，便于比较正文。
func trimEOL(s string) string {
	return strings.TrimRight(s, "\r\n")
}

// 已是 7-bit 的报文必须原样返回，不做任何改写（避免无谓破坏既有内容与签名）。
func TestDowngradePassthrough7Bit(t *testing.T) {
	in := []byte("From: a@lmve.net\r\nTo: b@x.test\r\nSubject: hi\r\n\r\nhello world\r\n")
	out, done := DowngradeTo7Bit(in)
	if done {
		t.Fatal("7-bit message must not be rewritten")
	}
	if !bytes.Equal(out, in) {
		t.Fatal("7-bit message content changed")
	}
}

// text/plain + 裸 8-bit（Content-Transfer-Encoding: 8bit）应变为 quoted-printable。
func TestDowngradePlainText8BitToQuotedPrintable(t *testing.T) {
	in := []byte("From: a@lmve.net\r\n" +
		"To: b@x.test\r\n" +
		"Subject: test\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		"你好，世界\r\n")

	out, done := DowngradeTo7Bit(in)
	if !done {
		t.Fatal("8-bit message must be downgraded")
	}
	if is8Bit(out) {
		t.Fatalf("output still contains 8-bit bytes:\n%s", out)
	}
	hdr, body := readBody(t, out)
	if cte := hdr.Get("Content-Transfer-Encoding"); !strings.EqualFold(cte, "quoted-printable") {
		t.Fatalf("CTE = %q, want quoted-printable", cte)
	}
	if got := trimEOL(string(body)); got != "你好，世界" {
		t.Fatalf("decoded body = %q", got)
	}
}

// multipart/alternative：两个含中文的部件都要降级，且内容不丢。
func TestDowngradeMultipartAlternative(t *testing.T) {
	in := []byte("From: a@lmve.net\r\n" +
		"To: b@x.test\r\n" +
		"Subject: test\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"BOUND\"\r\n" +
		"\r\n" +
		"preamble\r\n" +
		"--BOUND\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		"纯文本中文\r\n" +
		"--BOUND\r\n" +
		"Content-Type: text/html; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		"<p>HTML 中文</p>\r\n" +
		"--BOUND--\r\n" +
		"epilogue\r\n")

	out, done := DowngradeTo7Bit(in)
	if !done {
		t.Fatal("8-bit multipart must be downgraded")
	}
	if is8Bit(out) {
		t.Fatalf("output still contains 8-bit bytes:\n%s", out)
	}
	parts := splitRawParts(t, out)
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts, got %d", len(parts))
	}
	for i, want := range []string{"纯文本中文", "<p>HTML 中文</p>"} {
		if cte := partCTE(t, parts[i]); !strings.EqualFold(cte, "quoted-printable") {
			t.Fatalf("part %d CTE = %q, want quoted-printable", i, cte)
		}
		if got := trimEOL(string(decodePartBody(t, parts[i]))); got != want {
			t.Fatalf("part %d body = %q, want %q", i, got, want)
		}
	}
}

// 已正确 base64 的二进制附件保持原样（不能二次编码）。
func TestDowngradeBase64AttachmentUntouched(t *testing.T) {
	b64 := "AAECAwQFBgcICQ=="
	in := []byte("From: a@lmve.net\r\n" +
		"To: b@x.test\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"B1\"\r\n" +
		"\r\n" +
		"--B1\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		"正文中文\r\n" +
		"--B1\r\n" +
		"Content-Type: application/octet-stream; name=\"a.bin\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		b64 + "\r\n" +
		"--B1--\r\n")

	out, done := DowngradeTo7Bit(in)
	if !done {
		t.Fatal("expected downgrade")
	}
	if is8Bit(out) {
		t.Fatal("output still 8-bit")
	}
	parts := splitRawParts(t, out)
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts, got %d", len(parts))
	}
	if got := strings.TrimSpace(string(parts[1].body)); got != b64 {
		t.Fatalf("base64 attachment was re-encoded: %q", got)
	}
	if cte := partCTE(t, parts[1]); !strings.EqualFold(cte, "base64") {
		t.Fatalf("attachment CTE = %q, want base64", cte)
	}
}

// 裸 8-bit 的二进制部件（声明 8bit）必须转成 base64，字节完全一致。
func TestDowngradeBinaryPartToBase64(t *testing.T) {
	raw := []byte{0x00, 0xff, 0x10, 0x80, 0x7f, 0xfe}
	var body bytes.Buffer
	body.WriteString("--BB\r\n")
	body.WriteString("Content-Type: application/octet-stream\r\n")
	body.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	body.Write(raw)
	body.WriteString("\r\n--BB--\r\n")

	var in bytes.Buffer
	in.WriteString("From: a@lmve.net\r\nTo: b@x.test\r\n")
	in.WriteString("MIME-Version: 1.0\r\n")
	in.WriteString("Content-Type: multipart/mixed; boundary=\"BB\"\r\n\r\n")
	in.Write(body.Bytes())

	out, done := DowngradeTo7Bit(in.Bytes())
	if !done {
		t.Fatal("expected downgrade")
	}
	if is8Bit(out) {
		t.Fatal("output still 8-bit")
	}
	parts := splitRawParts(t, out)
	if len(parts) != 1 {
		t.Fatalf("expected 1 part, got %d", len(parts))
	}
	if cte := partCTE(t, parts[0]); !strings.EqualFold(cte, "base64") {
		t.Fatalf("binary part CTE = %q, want base64", cte)
	}
	decoded := bytes.TrimRight(decodePartBody(t, parts[0]), "\r\n")
	if !bytes.Equal(decoded, raw) {
		t.Fatalf("binary payload corrupted: got % x want % x", decoded, raw)
	}
}

// 声明 quoted-printable 却混入裸 8-bit（违规报文）时按字节转 base64，保证不失真。
func TestDowngradeQuotedPrintableWithRaw8Bit(t *testing.T) {
	in := []byte("From: a@lmve.net\r\n" +
		"To: b@x.test\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"\r\n" +
		"=E4=BD=A0 raw 中文 mixed\r\n")

	out, done := DowngradeTo7Bit(in)
	if !done {
		t.Fatal("expected downgrade")
	}
	if is8Bit(out) {
		t.Fatal("output still 8-bit")
	}
	hdr, body := readBody(t, out)
	if cte := hdr.Get("Content-Transfer-Encoding"); !strings.EqualFold(cte, "base64") {
		t.Fatalf("CTE = %q, want base64", cte)
	}
	// 原始字节逐字节保留（含 "=E4=BD=A0" 这串字面量）
	if got := trimEOL(normEOL(string(body))); got != "=E4=BD=A0 raw 中文 mixed" {
		t.Fatalf("decoded = %q", got)
	}
}

// 超长单行必须被折到 76 字符以内（避免触碰 SMTP 1000 字节硬上限）。
func TestDowngradeLongLineWrapped(t *testing.T) {
	long := strings.Repeat("中文内容很长", 40)
	in := []byte("From: a@lmve.net\r\nTo: b@x.test\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + long + "\r\n")

	out, done := DowngradeTo7Bit(in)
	if !done {
		t.Fatal("expected downgrade")
	}
	for _, line := range splitLines(out) {
		if n := len(strings.TrimRight(string(line), "\r\n")); n > 76 {
			t.Fatalf("line length %d exceeds 76: %q", n, line)
		}
	}
	_, body := readBody(t, out)
	if got := trimEOL(normEOL(string(body))); got != trimEOL(normEOL(long)) {
		t.Fatalf("wrapped body lost data (len %d, want %d)", len(got), len(long))
	}
}

// 裸 LF 行尾的报文降级后必须是 CRLF 线格式。
func TestDowngradeNormalizesLineEndings(t *testing.T) {
	in := []byte("From: a@lmve.net\nTo: b@x.test\nContent-Type: text/plain; charset=UTF-8\n" +
		"Content-Transfer-Encoding: 8bit\n\n中文\n")
	out, done := DowngradeTo7Bit(in)
	if !done {
		t.Fatal("expected downgrade")
	}
	if bytes.Contains(bytes.ReplaceAll(out, []byte("\r\n"), nil), []byte("\n")) {
		t.Fatalf("bare LF left in output:\n%q", out)
	}
}

// 纯 ASCII 头部 + 8-bit 正文的典型 Thunderbird 回信（plumebyte 退信实况）。
func TestDowngradeThunderbirdStyleReply(t *testing.T) {
	in := []byte("Content-Type: multipart/alternative;\r\n" +
		" boundary=\"------------MCn6dzTgt5UR1b13ilfT0Ezh\"\r\n" +
		"Subject: Re: test\r\n" +
		"From: kevin <kevin@lmve.net>\r\n" +
		"To: kevin <kevin@plumebyte.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"\r\n" +
		"This is a multi-part message in MIME format.\r\n" +
		"--------------MCn6dzTgt5UR1b13ilfT0Ezh\r\n" +
		"Content-Type: text/plain; charset=UTF-8; format=flowed\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		"这是中文回信正文\r\n" +
		"--------------MCn6dzTgt5UR1b13ilfT0Ezh\r\n" +
		"Content-Type: text/html; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		"<html><body>这是<b>中文</b>回信正文</body></html>\r\n" +
		"--------------MCn6dzTgt5UR1b13ilfT0Ezh--\r\n")

	out, done := DowngradeTo7Bit(in)
	if !done {
		t.Fatal("expected downgrade")
	}
	if is8Bit(out) {
		t.Fatal("downgraded message still 8-bit — QQ 企业邮仍会退信")
	}
	parts := splitRawParts(t, out)
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts, got %d", len(parts))
	}
	if got := trimEOL(string(decodePartBody(t, parts[0]))); got != "这是中文回信正文" {
		t.Fatalf("text part = %q", got)
	}
	if got := string(decodePartBody(t, parts[1])); !strings.Contains(got, "这是<b>中文</b>回信正文") {
		t.Fatalf("html part lost content: %q", got)
	}
}

// 无空行（结构损坏）时不能瞎改，应原样返回并保持 8-bit 事实。
func TestDowngradeMalformedMessageUnchanged(t *testing.T) {
	in := []byte("From: a@lmve.net\r\nSubject: 中文但无空行")
	if out, done := DowngradeTo7Bit(in); done || !bytes.Equal(out, in) {
		t.Fatal("malformed message must be returned unchanged")
	}
}

// 子部件结构异常时不能产出一封半损坏的信：整封退回原文，交由既有逻辑处理。
func TestDowngradeToleratesBrokenPart(t *testing.T) {
	in := []byte("From: a@lmve.net\r\nTo: b@x.test\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"B2\"\r\n\r\n" +
		"--B2\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\n" +
		"正常部件中文\r\n" +
		"--B2\r\n" +
		"这个部件没有空行分隔的中文\r\n" +
		"--B2--\r\n")

	out, done := DowngradeTo7Bit(in)
	if is8Bit(out) {
		// 坏部件无法降级时，DowngradeTo7Bit 必须原样返回未改写的原文
		if done {
			t.Fatal("无法安全降级时 done 必须为 false")
		}
		if !bytes.Equal(out, in) {
			t.Fatal("无法安全降级时必须原样返回原文")
		}
	}
}

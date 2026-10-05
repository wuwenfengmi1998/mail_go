package outbound

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"strings"
)

// 8-bit → 7-bit 降级（RFC 6152 / RFC 2045）。
//
// 背景：部分投递端（尤其腾讯企业邮 mxbiz1.qq.com，以及多数国内邮箱）在 EHLO
// 里不宣告 8BITMIME。若此时直接投递含 8-bit 字节的报文，SMTP 层只能以
// "does not advertise 8BITMIME" 永久退信。
//
// 处理方式：把含 8-bit 字节的 MIME 部件重新编码为 quoted-printable（文本类）
// 或 base64（其余），使整封报文落在 7-bit 安全范围内 —— 任何 SMTP 服务器都能
// 接收，收件端客户端会按原 charset 正常解码。
//
// 调用时机：Manager.Enqueue 在 DKIM 签名**之前**调用（否则签名覆盖的是 8-bit
// 原文，降级后签名即失效），另外 Mailer.deliverToHost 在握手后调用一次作为
// 兜底（旧队列里已入库的 8-bit 报文）。

// quotedPrintableLineLen 限制 QP 编码后的单行长度（RFC 2045 建议 ≤76）。
const quotedPrintableLineLen = 76

// DowngradeTo7Bit 若报文含 8-bit 字节，则返回可 7-bit 安全传输的等价报文。
// 报文本身已是 7-bit 时原样返回（done=false），不做任何改动。
func DowngradeTo7Bit(data []byte) (out []byte, done bool) {
	if !is8Bit(data) {
		return data, false
	}
	enc, _, err := encodeMessage7Bit(data)
	if err != nil {
		// 解析失败时不冒险改写，交给上层按原样处理（后续可能因此永久失败）。
		return data, false
	}
	if is8Bit(enc) {
		// 头部残留 8-bit（如非 ASCII 的 Subject 原文）时无法安全降级：
		// 返回原文，由调用方按既有逻辑处理。
		return data, false
	}
	return enc, true
}

// encodeMessage7Bit 递归处理报文（或 MIME 部件）：把含 8-bit 字节的叶部件
// 重新编码。done 表示确实发生了改写（未改写时调用方应保留原文）。
func encodeMessage7Bit(msg []byte) (out []byte, done bool, err error) {
	// 统一到 CRLF 再改写：MIME/SMTP 都要求 CRLF，且 Go 的 QP 编码器会把裸 LF
	// 当作需要转义的数据字节（=0A），导致换行语义丢失。
	hdr, body, ok := splitHeaders(normalizeCRLF(msg))
	if !ok {
		return nil, false, fmt.Errorf("邮件缺少头/体分隔（空行）")
	}

	mt, params, err := mime.ParseMediaType(headerValue(hdr, "Content-Type"))
	if err != nil {
		mt, params = "", nil // 无/坏 Content-Type：按 text/plain 处理
	}
	mt = strings.ToLower(strings.TrimSpace(mt))

	// multipart/*：按分隔行切分子部件，逐个降级后重新拼装。
	if strings.HasPrefix(mt, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" || is8Bit([]byte(boundary)) {
			return nil, false, fmt.Errorf("multipart 缺少可用的 boundary")
		}
		newBody, changed, err := encodeMultipartBody(body, boundary)
		if err != nil {
			return nil, false, err
		}
		if !changed {
			return msg, false, nil
		}
		return joinMessage(hdr, newBody), true, nil
	}

	// message/rfc822：内部报文独立降级后，整体按 base64 承载。
	if mt == "message/rfc822" || mt == "message/global" {
		inner, _, err := encodeMessage7Bit(body)
		if err != nil || is8Bit(inner) {
			// 内部报文（多为其头部）无法安全降级时，整体仍是 8-bit：
			// 保持原样，让投递方按原逻辑处理，避免产出半损坏的信件。
			return msg, false, nil
		}
		newHdr := hdr
		if ct := headerValue(newHdr, "Content-Type"); ct != "" {
			if newCT, err := setParam(ct, "boundary", ""); err == nil {
				newHdr = setHeader(newHdr, "Content-Type", newCT)
			}
		}
		newHdr = rewriteCTE(newHdr, "base64")
		return joinMessage(newHdr, []byte(base64.StdEncoding.EncodeToString(wrapBase64(inner)))), true, nil
	}

	// 叶部件：仅含 8-bit 字节的部件需要重新编码。已是 7-bit 的部件原样保留
	// （既保持可读性，也避免破坏附件等内容）。
	if !is8Bit(body) {
		return msg, false, nil
	}
	newHdr := hdr
	if cte := headerValue(hdr, "Content-Transfer-Encoding"); strings.EqualFold(cte, "quoted-printable") {
		// 声明为 QP 却含裸 8-bit（违规混合编码）时，不能直接当文本再编码
		// （会把原始字节误当成 =XX 转义），按字节原样转 base64 最安全。
		return joinMessage(rewriteCTE(newHdr, "base64"),
			[]byte(base64.StdEncoding.EncodeToString(wrapBase64(body)))), true, nil
	}
	if isTextual(mt) {
		return joinMessage(rewriteCTE(newHdr, "quoted-printable"), encodeQuotedPrintable(body)), true, nil
	}
	return joinMessage(rewriteCTE(newHdr, "base64"),
		[]byte(base64.StdEncoding.EncodeToString(wrapBase64(body)))), true, nil
}

// rewriteCTE 把部件的 Content-Transfer-Encoding 头改写为指定编码。
func rewriteCTE(hdr []byte, encoding string) []byte {
	return setHeader(hdr, "Content-Transfer-Encoding", encoding)
}

// encodeMultipartBody 逐个子部件降级。返回 changed 表示正文发生了改写。
func encodeMultipartBody(body []byte, boundary string) (out []byte, changed bool, err error) {
	lines := splitLines(body)
	delim := "--" + boundary
	out = make([]byte, 0, len(body))

	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimRight(string(line), "\r\n")
		// 边界行之外的内容（preamble / epilogue）原样保留：它们不承载正文。
		if trimmed != delim && trimmed != delim+"--" {
			out = append(out, line...)
			i++
			continue
		}

		out = append(out, line...)
		i++
		partStart := i
		for i < len(lines) {
			t := strings.TrimRight(string(lines[i]), "\r\n")
			if t == delim || t == delim+"--" {
				break
			}
			i++
		}
		part := bytes.Join(lines[partStart:i], nil)
		// 结束边界（--BOUND--）之后到正文末尾的片段是 epilogue，空片段不是部件。
		if isBlank(part) {
			out = append(out, part...)
			continue
		}
		encPart, partChanged, perr := encodeMessage7Bit(part)
		if perr != nil {
			// 单个部件结构异常时不放弃整封邮件：该部件原样保留，其余部件继续降级。
			out = append(out, part...)
			continue
		}
		if partChanged {
			changed = true
		}
		if len(encPart) > 0 && !bytes.HasSuffix(encPart, []byte("\n")) {
			// 部件末尾缺少换行时补一个，保证边界行独占一行。
			encPart = append(encPart, '\r', '\n')
		}
		out = append(out, encPart...)
	}
	return out, changed, nil
}

// encodeQuotedPrintable 用 QP 编码正文，并限制行长（避免超过 SMTP 998 字节硬上限）。
func encodeQuotedPrintable(body []byte) []byte {
	var buf bytes.Buffer
	qp := quotedprintable.NewWriter(&buf)
	_, err := qp.Write(body)
	if cerr := qp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		// QP 写入理论上不会失败（只是编码）；失败时退回 base64 更安全。
		return []byte(base64.StdEncoding.EncodeToString(wrapBase64(body)))
	}
	return wrapLines(buf.Bytes(), quotedPrintableLineLen, '=')
}

// wrapBase64 按 57 字节一段预先切分，使 base64 输出每行 76 字符（base64.StdEncoding
// 本身不换行，直接编码会产出超长单行）。
func wrapBase64(data []byte) []byte {
	const chunk = 57 // 57 bytes -> 76 base64 chars
	var buf bytes.Buffer
	for len(data) > 0 {
		n := chunk
		if n > len(data) {
			n = len(data)
		}
		buf.Write(data[:n])
		buf.WriteByte('\n')
		data = data[n:]
	}
	if buf.Len() == 0 {
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// wrapLines 把行长超过 limit 的行折叠（QP 软换行：行尾补 pad 字符）。
// 输出统一使用 CRLF 行尾（MIME 与 SMTP 线格式要求）。
func wrapLines(data []byte, limit int, pad byte) []byte {
	if limit <= 0 {
		limit = 76
	}
	softLimit := limit - 1 // 软换行符本身占 1 字节
	var out bytes.Buffer
	for _, line := range splitLines(data) {
		trimmed := strings.TrimRight(string(line), "\r\n")
		rest := trimmed
		for len(rest) > softLimit {
			cut := softLimit
			// 别把 =XX 三元组从中间劈开
			if pad == '=' {
				for cut > 0 && rest[cut-1] == '=' {
					cut--
				}
				if cut == 0 {
					cut = softLimit
				}
			}
			out.WriteString(rest[:cut])
			out.WriteByte(pad)
			out.WriteString("\r\n")
			rest = rest[cut:]
		}
		out.WriteString(rest)
		out.WriteString("\r\n")
	}
	return out.Bytes()
}

// isBlank 判断片段是否只有空白（epilogue / 分隔符之间的空行）。
func isBlank(b []byte) bool {
	for _, c := range b {
		switch c {
		case ' ', '\t', '\r', '\n':
		default:
			return false
		}
	}
	return true
}

// normalizeCRLF 把裸 LF（以及裸 CR）行尾统一成 CRLF，避免线格式违规。
func normalizeCRLF(data []byte) []byte {
	if !bytes.ContainsRune(data, '\n') {
		return data
	}
	out := make([]byte, 0, len(data)+len(data)/16)
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '\r':
			if i+1 < len(data) && data[i+1] == '\n' {
				out = append(out, '\r', '\n')
				i++
			} else {
				out = append(out, '\r', '\n')
			}
		case '\n':
			out = append(out, '\r', '\n')
		default:
			out = append(out, data[i])
		}
	}
	return out
}

// isTextual 判断部件是否适合用 quoted-printable（文本类）承载。
func isTextual(mediaType string) bool {
	if mediaType == "" {
		return true // 无 Content-Type 时按 text/plain 处理（RFC 2045 默认）
	}
	return strings.HasPrefix(mediaType, "text/")
}

// splitHeaders 在第一个空行处分离头与体；返回的头部保留原换行。
// 优先识别 CRLFCRLF（裸 LFLF 仅在严格 LF 报文里才成立）。
func splitHeaders(msg []byte) (hdr, body []byte, ok bool) {
	for i := 0; i < len(msg); i++ {
		switch msg[i] {
		case '\r':
			if i+3 < len(msg) && msg[i+1] == '\n' && msg[i+2] == '\r' && msg[i+3] == '\n' {
				return msg[:i+2], msg[i+4:], true
			}
		case '\n':
			if i+1 < len(msg) && msg[i+1] == '\n' {
				return msg[:i+1], msg[i+2:], true
			}
		}
	}
	return nil, nil, false
}

// joinMessage 重新拼接头与体（头部已含换行）。
func joinMessage(hdr, body []byte) []byte {
	out := make([]byte, 0, len(hdr)+len(body)+2)
	out = append(out, hdr...)
	out = append(out, '\r', '\n')
	out = append(out, normalizeCRLF(body)...)
	return out
}

// splitLines 按 CRLF / LF 切分，返回的每一行都自带行尾（不含裸 \r）。
func splitLines(data []byte) [][]byte {
	var lines [][]byte
	start := 0
	for i := 0; i < len(data); i++ {
		if data[i] != '\n' {
			continue
		}
		lines = append(lines, data[start:i+1])
		start = i + 1
	}
	if start < len(data) {
		lines = append(lines, data[start:])
	}
	return lines
}

// splitHeaderLine 解析一行头部为名称与值（不含换行）。
func splitHeaderLine(line []byte) (name, value string, ok bool) {
	s := strings.TrimRight(string(line), "\r\n")
	if s == "" || s[0] == ' ' || s[0] == '\t' {
		return "", "", false // 折行续行，不是新头部
	}
	i := strings.IndexByte(s, ':')
	if i <= 0 {
		return "", "", false
	}
	return s[:i], strings.TrimSpace(s[i+1:]), true
}

// headerFields 把头部块解析成有序的 [名称, 值] 列表，续行按 RFC 5322 展开。
func headerFields(hdr []byte) [][2]string {
	var fields [][2]string
	for _, line := range splitLines(hdr) {
		name, value, ok := splitHeaderLine(line)
		if ok {
			fields = append(fields, [2]string{name, value})
			continue
		}
		if len(fields) == 0 {
			continue
		}
		// 折行续行：拼到上一个头部值（去掉行首空白）。
		cont := strings.TrimSpace(strings.TrimRight(string(line), "\r\n"))
		if cont == "" {
			continue
		}
		last := len(fields) - 1
		if fields[last][1] == "" {
			fields[last][1] = cont
		} else {
			fields[last][1] += " " + cont
		}
	}
	return fields
}

// headerValue 取某个头部的值（大小写不敏感，命中首个，续行已展开）。
func headerValue(hdr []byte, name string) string {
	for _, f := range headerFields(hdr) {
		if strings.EqualFold(f[0], name) {
			return f[1]
		}
	}
	return ""
}

// setHeader 替换（或追加）某个头部，保持其余头部顺序不变。
// 被替换的头部连同其续行一起移除，避免残留孤儿续行。
func setHeader(hdr []byte, name, value string) []byte {
	fields := headerFields(hdr)
	out := make([]byte, 0, len(hdr)+len(name)+len(value)+4)
	done := false
	for _, f := range fields {
		if strings.EqualFold(f[0], name) {
			if !done {
				out = append(out, name+": "+value+"\r\n"...)
				done = true
			}
			continue
		}
		out = append(out, f[0]+": "+f[1]+"\r\n"...)
	}
	if !done {
		out = append(out, name+": "+value+"\r\n"...)
	}
	return out
}

// setParam 在 Content-Type 值里设置一个参数；空值表示删除该参数。
func setParam(contentType, key, value string) (string, error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", err
	}
	if value == "" {
		delete(params, key)
	} else {
		params[key] = value
	}
	if len(params) == 0 {
		return mt, nil
	}
	return mime.FormatMediaType(mt, params), nil
}

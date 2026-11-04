package mailauth

import (
	"bytes"
	"strings"
)

const authenticationResultsHeader = "Authentication-Results"

// PrependAuthenticationResults removes any untrusted Authentication-Results and
// Received-SPF headers from the message and prepends the locally generated
// Authentication-Results header. The header value must already be formatted as
// an RFC 8601 value (without the leading "Authentication-Results:").
func PrependAuthenticationResults(raw []byte, value string) []byte {
	value = sanitizeHeaderValue(value)
	if value == "" {
		return raw
	}

	sep := detectLineSeparator(raw)
	headerEnd := bytes.Index(raw, []byte(sep+sep))
	if headerEnd < 0 {
		// Not a parseable header/body split; keep the message intact and only
		// prepend the result so no content is lost.
		out := make([]byte, 0, len(raw)+len(value)+32)
		out = append(out, authenticationResultsHeader...)
		out = append(out, ": "...)
		out = append(out, value...)
		out = append(out, sep...)
		out = append(out, raw...)
		return out
	}

	headerBlock := raw[:headerEnd]
	body := raw[headerEnd+len(sep)+len(sep):]
	kept := stripUntrustedHeaders(headerBlock, sep)

	out := make([]byte, 0, len(raw)+len(value)+32)
	out = append(out, authenticationResultsHeader...)
	out = append(out, ": "...)
	out = append(out, value...)
	out = append(out, sep...)
	if len(kept) > 0 {
		out = append(out, kept...)
		out = append(out, sep...)
	}
	out = append(out, sep...)
	out = append(out, body...)
	return out
}

func detectLineSeparator(raw []byte) string {
	if bytes.Contains(raw, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func stripUntrustedHeaders(headerBlock []byte, sep string) []byte {
	if len(headerBlock) == 0 {
		return nil
	}

	lines := bytes.Split(headerBlock, []byte(sep))
	fields := make([][]byte, 0, len(lines))
	currentStart := -1
	for i, line := range lines {
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			// Continuation of the previous header field.
			continue
		}
		if currentStart >= 0 {
			fields = append(fields, bytes.Join(lines[currentStart:i], []byte(sep)))
		}
		currentStart = i
	}
	if currentStart >= 0 {
		fields = append(fields, bytes.Join(lines[currentStart:], []byte(sep)))
	}

	kept := make([][]byte, 0, len(fields))
	for _, field := range fields {
		name := fieldName(field)
		if strings.EqualFold(name, authenticationResultsHeader) ||
			strings.EqualFold(name, "Received-SPF") {
			continue
		}
		kept = append(kept, field)
	}
	return bytes.Join(kept, []byte(sep))
}

func fieldName(field []byte) string {
	line := field
	if i := bytes.IndexByte(line, '\r'); i >= 0 {
		line = line[:i]
	}
	if i := bytes.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if i := bytes.IndexByte(line, ':'); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(string(line))
}

package mailutil

import (
	"crypto/sha256"
	"encoding/hex"
	"net/mail"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var addressLikeRe = regexp.MustCompile(`[^<>\s,;"]+@[^<>\s,;"]+`)

// SentDedupeKey 计算 Sent 副本的去重键：用户 + 规范化 Message-ID +
// 发件人/收件人地址集合（忽略显示名、大小写与地址顺序）。
// Message-ID 为空或用户无效时返回空串（表示不参与去重）。
func SentDedupeKey(userID uint, messageID, fromAddr, toAddr, ccAddr string) string {
	normalizedID := NormalizeMessageID(messageID)
	if userID == 0 || normalizedID == "" {
		return ""
	}
	from := canonicalAddressSet(fromAddr)
	recipients := canonicalAddressSet(toAddr, ccAddr)
	raw := strconv.FormatUint(uint64(userID), 10) + "\x00" +
		normalizedID + "\x00" + from + "\x00" + recipients
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// canonicalAddressSet 把地址列表规范化为排序、去重、小写的邮箱地址集合。
// 解析失败时退化为按分隔符拆分并小写，保证客户端/服务器不同头格式仍可比较。
func canonicalAddressSet(values ...string) string {
	parser := mail.AddressParser{WordDecoder: NewWordDecoder()}
	seen := make(map[string]struct{})
	add := func(address string) {
		address = strings.ToLower(strings.TrimSpace(address))
		if address == "" {
			return
		}
		seen[address] = struct{}{}
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		addresses, err := parser.ParseList(value)
		if err == nil {
			for _, addr := range addresses {
				if addr != nil {
					add(addr.Address)
				}
			}
			continue
		}
		// 显示名含逗号等导致整串解析失败时，直接提取邮箱地址，避免把
		// 显示名差异误算进去重键。
		matches := addressLikeRe.FindAllString(value, -1)
		if len(matches) > 0 {
			for _, addr := range matches {
				add(addr)
			}
			continue
		}
		for _, part := range strings.FieldsFunc(value, func(r rune) bool {
			return r == ',' || r == ';'
		}) {
			add(part)
		}
	}
	addresses := make([]string, 0, len(seen))
	for address := range seen {
		addresses = append(addresses, address)
	}
	sort.Strings(addresses)
	return strings.Join(addresses, ",")
}

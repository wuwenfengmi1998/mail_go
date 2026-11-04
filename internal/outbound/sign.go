package outbound

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"

	"mail_go/internal/db"
	dkimgen "mail_go/internal/dkim"
	"mail_go/internal/mailauth"

	"github.com/emersion/go-msgauth/dkim"
)

// SignDKIM signs a raw RFC 5322 message with the domain's DKIM private key.
// When the private key is empty the message is returned unchanged (unsigned).
// The signature covers the standard header fields present in the message.
func SignDKIM(raw []byte, domainName, selector, privateKeyPEM string) ([]byte, error) {
	if privateKeyPEM == "" {
		return raw, nil
	}
	if domainName == "" {
		return raw, fmt.Errorf("DKIM domain is empty")
	}
	if selector == "" {
		selector = "default"
	}

	block, _ := pem.Decode([]byte(privateKeyPEM))
	if block == nil {
		return raw, fmt.Errorf("invalid DKIM private key PEM for %s", domainName)
	}

	signer, err := parseSigner(block)
	if err != nil {
		return raw, fmt.Errorf("parse DKIM private key for %s: %v", domainName, err)
	}

	var out bytes.Buffer
	options := &dkim.SignOptions{
		Domain:   domainName,
		Selector: selector,
		Signer:   signer,
	}
	if err := dkim.Sign(&out, bytes.NewReader(raw), options); err != nil {
		return raw, fmt.Errorf("DKIM signing for %s failed: %v", domainName, err)
	}
	return out.Bytes(), nil
}

// parseSigner parses an RSA private key PEM block into a crypto.Signer.
// Both PKCS#1 ("RSA PRIVATE KEY") and PKCS#8 ("PRIVATE KEY") are supported.
func parseSigner(block *pem.Block) (crypto.Signer, error) {
	// PKCS#1 is what the domain management form stores.
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}

	// PKCS#8 fallback for externally generated keys.
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	signer, ok := parsed.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("unsupported private key type %T", parsed)
	}
	return signer, nil
}

// SignAndStampLocalSubmission signs a message submitted by an authenticated
// local user with the sender domain's DKIM key and prepends a trusted
// Authentication-Results header.
//
// 网页写信与 SMTP AUTH 提交的本地投递不经过入站校验，但下游消费者
// （例如要求 From 已通过认证的邮件网关）需要一条可验证的认证结论。
// 这里用域私钥现签一封、再用库里保存的公钥自验，只有自验通过才写
// dkim=pass；签名本身可被任何收件方独立验证，不是伪造的结论。
//
// 域没有完整密钥对、签名失败或公私钥不匹配时返回错误，调用方应按
// “未认证”处理：保持消息原样，绝不能降级成伪造的 pass。
func SignAndStampLocalSubmission(raw []byte, from string, domain *db.Domain, authServID string) ([]byte, error) {
	if domain == nil {
		return raw, fmt.Errorf("local submission: nil domain")
	}
	if !strings.EqualFold(domainOfAddress(from), domain.Name) {
		return raw, fmt.Errorf("local submission: sender %q does not belong to domain %q", from, domain.Name)
	}
	if domain.DkimPrivateKey == "" || domain.DkimPublicKey == "" {
		return raw, fmt.Errorf("local submission: domain %q has no DKIM key pair", domain.Name)
	}

	signed, err := SignDKIM(raw, domain.Name, domain.DkimSelector, domain.DkimPrivateKey)
	if err != nil {
		return raw, fmt.Errorf("local submission: %w", err)
	}

	// 自验：用库里的公钥构造 TXT 记录，确认公私钥匹配。否则下游拿 DNS
	// 公钥验签会失败，此时写 dkim=pass 就是假结论。
	selector := domain.DkimSelector
	if selector == "" {
		selector = "default"
	}
	record := dkimgen.GetDKIMDNSRecord(domain.DkimPublicKey)
	if record == "" {
		return raw, fmt.Errorf("local submission: invalid DKIM public key for %q", domain.Name)
	}
	wantKeyName := strings.ToLower(selector + "._domainkey." + domain.Name)
	verifications, err := dkim.VerifyWithOptions(bytes.NewReader(signed), &dkim.VerifyOptions{
		LookupTXT: func(name string) ([]string, error) {
			if strings.ToLower(strings.TrimSuffix(name, ".")) == wantKeyName {
				return []string{record}, nil
			}
			return nil, fmt.Errorf("local submission: unexpected DKIM key query %q", name)
		},
	})
	if err != nil {
		return raw, fmt.Errorf("local submission: verify signed message: %w", err)
	}
	passed := false
	for _, v := range verifications {
		if v.Err == nil && strings.EqualFold(v.Domain, domain.Name) {
			passed = true
			break
		}
	}
	if !passed {
		return raw, fmt.Errorf("local submission: DKIM self-verification failed for %q", domain.Name)
	}

	if authServID == "" {
		authServID = domain.Name
	}
	value := fmt.Sprintf("%s; dkim=pass header.d=%s header.i=@%s header.s=%s",
		authServID, domain.Name, domain.Name, selector)
	return mailauth.PrependAuthenticationResults(signed, value), nil
}

// domainOfAddress returns the lower-cased domain part of an email address.
func domainOfAddress(addr string) string {
	at := strings.LastIndex(addr, "@")
	if at < 0 || at == len(addr)-1 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(addr[at+1:]))
}

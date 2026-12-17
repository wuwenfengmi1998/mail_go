package mailauth

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"net"
	"strings"
	"testing"
	"time"

	dkimgen "mail_go/internal/dkim"

	"github.com/emersion/go-msgauth/dkim"
)

type fakeResolver struct {
	txt   map[string][]string
	mx    map[string][]*net.MX
	ips   map[string][]net.IPAddr
	addrs map[string][]string
	block bool
}

func newFakeResolver() *fakeResolver {
	return &fakeResolver{
		txt:   map[string][]string{},
		mx:    map[string][]*net.MX{},
		ips:   map[string][]net.IPAddr{},
		addrs: map[string][]string{},
	}
}

func (f *fakeResolver) key(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

func (f *fakeResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	if f.block {
		<-ctx.Done()
		return nil, &net.DNSError{Err: ctx.Err().Error(), Name: name, IsTimeout: true, IsTemporary: true}
	}
	if v, ok := f.txt[f.key(name)]; ok {
		return v, nil
	}
	return nil, notFound(name)
}

func (f *fakeResolver) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	if f.block {
		<-ctx.Done()
		return nil, &net.DNSError{Err: ctx.Err().Error(), Name: name, IsTimeout: true, IsTemporary: true}
	}
	if v, ok := f.mx[f.key(name)]; ok {
		return v, nil
	}
	return nil, notFound(name)
}

func (f *fakeResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	if f.block {
		<-ctx.Done()
		return nil, &net.DNSError{Err: ctx.Err().Error(), Name: host, IsTimeout: true, IsTemporary: true}
	}
	if v, ok := f.ips[f.key(host)]; ok {
		return v, nil
	}
	return nil, notFound(host)
}

func (f *fakeResolver) LookupAddr(ctx context.Context, addr string) ([]string, error) {
	if f.block {
		<-ctx.Done()
		return nil, &net.DNSError{Err: ctx.Err().Error(), Name: addr, IsTimeout: true, IsTemporary: true}
	}
	if v, ok := f.addrs[f.key(addr)]; ok {
		return v, nil
	}
	return nil, notFound(addr)
}

func notFound(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func testMessage(from string) []byte {
	return []byte("From: " + from + "\r\n" +
		"To: rcpt@example.com\r\n" +
		"Subject: test\r\n" +
		"Date: Mon, 04 Nov 2026 10:00:00 +0000\r\n" +
		"\r\n" +
		"hello body\r\n")
}

func signTestMessage(t *testing.T, raw []byte, domain, selector, privPEM string) []byte {
	t.Helper()
	block, _ := pem.Decode([]byte(privPEM))
	if block == nil {
		t.Fatal("decode private key PEM failed")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse private key: %v", err)
	}
	var out bytes.Buffer
	if err := dkim.Sign(&out, bytes.NewReader(raw), &dkim.SignOptions{
		Domain:   domain,
		Selector: selector,
		Signer:   key,
	}); err != nil {
		t.Fatalf("sign message: %v", err)
	}
	return out.Bytes()
}

func TestVerifySPFDKIMAndDMARCPass(t *testing.T) {
	privPEM, pubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatalf("generate DKIM key: %v", err)
	}
	raw := signTestMessage(t, testMessage("alice@example.com"), "example.com", "default", privPEM)

	resolver := newFakeResolver()
	resolver.txt["example.com"] = []string{"v=spf1 ip4:203.0.113.7 -all"}
	resolver.txt["default._domainkey.example.com"] = []string{dkimgen.GetDKIMDNSRecord(pubPEM)}
	resolver.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=reject; adkim=s; aspf=s"}

	v := New("mail.example.com", time.Second, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), raw, net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")

	if res.SPF != ResultPass {
		t.Fatalf("SPF = %q, want pass (detail=%q)", res.SPF, res.Detail)
	}
	if res.DKIM != ResultPass {
		t.Fatalf("DKIM = %q, want pass (detail=%q)", res.DKIM, res.Detail)
	}
	if res.DMARC != ResultPass {
		t.Fatalf("DMARC = %q, want pass (detail=%q)", res.DMARC, res.Detail)
	}
	if res.DMARCPolicy != "reject" {
		t.Fatalf("DMARC policy = %q, want reject", res.DMARCPolicy)
	}
	for _, want := range []string{"spf=pass", "dkim=pass", "dmarc=pass"} {
		if !strings.Contains(res.Header, want) {
			t.Fatalf("header %q missing %q", res.Header, want)
		}
	}
}

func TestVerifySPFFailAndDMARCFail(t *testing.T) {
	raw := testMessage("alice@example.com")

	resolver := newFakeResolver()
	resolver.txt["example.com"] = []string{"v=spf1 ip4:198.51.100.1 -all"}
	resolver.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=quarantine"}

	v := New("mail.example.com", time.Second, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), raw, net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")

	if res.SPF != ResultFail {
		t.Fatalf("SPF = %q, want fail (detail=%q)", res.SPF, res.Detail)
	}
	if res.DKIM != ResultNone {
		t.Fatalf("DKIM = %q, want none", res.DKIM)
	}
	if res.DMARC != ResultFail {
		t.Fatalf("DMARC = %q, want fail (detail=%q)", res.DMARC, res.Detail)
	}
	if res.DMARCPolicy != "quarantine" {
		t.Fatalf("DMARC policy = %q, want quarantine", res.DMARCPolicy)
	}
	if res.AlignedPass || res.Inconclusive {
		t.Fatalf("AlignedPass=%v Inconclusive=%v, want false/false", res.AlignedPass, res.Inconclusive)
	}
}

func TestVerifyAlignedPassWithoutDMARCPolicy(t *testing.T) {
	resolver := newFakeResolver()
	resolver.txt["example.com"] = []string{"v=spf1 ip4:203.0.113.7 -all"}

	v := New("mail.example.com", time.Second, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), testMessage("alice@example.com"), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if res.SPF != ResultPass {
		t.Fatalf("SPF = %q, want pass (detail=%q)", res.SPF, res.Detail)
	}
	if res.DMARC != ResultNone {
		t.Fatalf("DMARC = %q, want none without policy record", res.DMARC)
	}
	if !res.AlignedPass {
		t.Fatalf("AlignedPass = false, want true (detail=%q)", res.Detail)
	}
	if res.Inconclusive {
		t.Fatal("Inconclusive = true, want false")
	}
	if len(res.FromDomains) != 1 || res.FromDomains[0] != "example.com" {
		t.Fatalf("FromDomains = %v, want [example.com]", res.FromDomains)
	}
}

func TestVerifyTempErrorIsInconclusive(t *testing.T) {
	resolver := newFakeResolver()
	resolver.block = true
	v := New("mail.example.com", 20*time.Millisecond, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), testMessage("alice@example.com"), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if res.AlignedPass {
		t.Fatalf("AlignedPass = true on DNS failure: %+v", res)
	}
	if !res.Inconclusive {
		t.Fatalf("Inconclusive = false on aligned SPF temperror (detail=%q)", res.Detail)
	}
}

func TestVerifyFromHeaderDomains(t *testing.T) {
	resolver := newFakeResolver()
	v := New("mailgo", time.Second, 5)
	v.Resolver = resolver

	multiple := v.Verify(context.Background(), testMessage("alice@example.com, bob@other.test"), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if multiple.FromMalformed {
		t.Fatal("well-formed multiple From must not be marked malformed")
	}
	if len(multiple.FromDomains) != 2 || multiple.FromDomains[0] != "example.com" || multiple.FromDomains[1] != "other.test" {
		t.Fatalf("FromDomains = %v, want [example.com other.test]", multiple.FromDomains)
	}
	if multiple.DMARC != ResultPermError || multiple.AlignedPass {
		t.Fatalf("DMARC=%q AlignedPass=%v, want permerror/false", multiple.DMARC, multiple.AlignedPass)
	}

	invalid := v.Verify(context.Background(), testMessage("not an address"), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if !invalid.FromMalformed {
		t.Fatalf("malformed From not flagged (detail=%q)", invalid.Detail)
	}
	if invalid.AlignedPass || invalid.Inconclusive {
		t.Fatalf("malformed From must not be authenticated: %+v", invalid)
	}

	duplicate := []byte("From: alice@other.test\r\nFrom: alice@example.com\r\nTo: rcpt@example.com\r\n\r\nbody\r\n")
	dupRes := v.Verify(context.Background(), duplicate, net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if !dupRes.FromMalformed {
		t.Fatalf("duplicate From headers not flagged (detail=%q)", dupRes.Detail)
	}
}

func TestVerifyFromHeaderEncodedDisplayName(t *testing.T) {
	resolver := newFakeResolver()
	resolver.txt["outlook.com"] = []string{"v=spf1 ip4:203.0.113.7 -all"}
	resolver.txt["_dmarc.outlook.com"] = []string{"v=DMARC1; p=none; sp=quarantine; pct=100"}

	v := New("mailgo", time.Second, 5)
	v.Resolver = resolver
	// Outlook GB2312 编码显示名“吴 文峰”，曾因 net/mail 不支持 gb2312 被判为畸形 From。
	raw := testMessage("=?gb2312?B?zuIgzsS35Q==?= <wuwenfengmi@outlook.com>")
	res := v.Verify(context.Background(), raw, net.ParseIP("203.0.113.7"), "mx.example.com", "wuwenfengmi@outlook.com")

	if res.FromMalformed {
		t.Fatalf("GB2312 display name marked malformed (detail=%q)", res.Detail)
	}
	if len(res.FromDomains) != 1 || res.FromDomains[0] != "outlook.com" || res.FromDomain != "outlook.com" {
		t.Fatalf("FromDomains=%v FromDomain=%q, want [outlook.com]", res.FromDomains, res.FromDomain)
	}
	if res.SPF != ResultPass || res.DMARC != ResultPass || !res.AlignedPass {
		t.Fatalf("SPF=%q DMARC=%q AlignedPass=%v, want pass/pass/true (detail=%q)",
			res.SPF, res.DMARC, res.AlignedPass, res.Detail)
	}
	if res.DMARCPolicy != "none" {
		t.Fatalf("DMARCPolicy=%q, want none", res.DMARCPolicy)
	}
}

func TestVerifyFromHeaderSupportedCharsets(t *testing.T) {
	cases := []struct {
		name string
		from string
	}{
		{"gb2312", "=?gb2312?B?zuIgzsS35Q==?= <alice@example.com>"},
		{"gbk", "=?gbk?B?zuIgzsS35Q==?= <alice@example.com>"},
		{"gb18030", "=?gb18030?B?zuIgzsS35Q==?= <alice@example.com>"},
		{"big5", "=?big5?B?VGVzdCBVc2Vy?= <alice@example.com>"},
		{"shift_jis", "=?shift_jis?B?VGVzdCBVc2Vy?= <alice@example.com>"},
		{"iso-2022-jp", "=?iso-2022-jp?B?VGVzdCBVc2Vy?= <alice@example.com>"},
		{"windows-1252", "=?windows-1252?Q?Andr=E9?= <alice@example.com>"},
		{"unknown charset fallback", "=?x-unknown-charset?B?VGVzdA==?= <alice@example.com>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := New("mailgo", time.Second, 5)
			v.Resolver = newFakeResolver()
			res := v.Verify(context.Background(), testMessage(tc.from), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
			if res.FromMalformed {
				t.Fatalf("display name marked malformed (detail=%q)", res.Detail)
			}
			if len(res.FromDomains) != 1 || res.FromDomains[0] != "example.com" {
				t.Fatalf("FromDomains=%v, want [example.com]", res.FromDomains)
			}
		})
	}
}

func TestVerifyFromHeaderEncodedDisplayNameStructure(t *testing.T) {
	v := New("mailgo", time.Second, 5)
	v.Resolver = newFakeResolver()

	// 显示名解码后包含逗号或尖括号，也不能改变地址列表结构。
	for _, from := range []string{
		"=?utf-8?Q?Foo=2C_Bar?= <alice@example.com>",
		"=?utf-8?Q?=3Cbob=40other.test=3E?= <alice@example.com>",
	} {
		res := v.Verify(context.Background(), testMessage(from), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
		if res.FromMalformed {
			t.Fatalf("%q marked malformed (detail=%q)", from, res.Detail)
		}
		if len(res.FromDomains) != 1 || res.FromDomains[0] != "example.com" {
			t.Fatalf("%q: FromDomains=%v, want [example.com]", from, res.FromDomains)
		}
	}

	multiple := "=?gb2312?B?zuIgzsS35Q==?= <alice@example.com>, =?utf-8?B?5byg5LiJ?= <bob@other.test>"
	res := v.Verify(context.Background(), testMessage(multiple), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if res.FromMalformed {
		t.Fatalf("well-formed multiple From with encoded names marked malformed (detail=%q)", res.Detail)
	}
	if len(res.FromDomains) != 2 || res.FromDomains[0] != "example.com" || res.FromDomains[1] != "other.test" {
		t.Fatalf("FromDomains=%v, want [example.com other.test]", res.FromDomains)
	}
	if res.DMARC != ResultPermError || res.AlignedPass {
		t.Fatalf("DMARC=%q AlignedPass=%v, want permerror/false", res.DMARC, res.AlignedPass)
	}
}

func TestVerifyDMARCRelaxedAlignment(t *testing.T) {
	privPEM, pubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatalf("generate DKIM key: %v", err)
	}
	raw := signTestMessage(t, testMessage("alice@example.com"), "mail.example.com", "default", privPEM)

	resolver := newFakeResolver()
	resolver.txt["default._domainkey.mail.example.com"] = []string{dkimgen.GetDKIMDNSRecord(pubPEM)}
	resolver.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=none; adkim=r; aspf=r"}

	v := New("mail.example.com", time.Second, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), raw, net.ParseIP("203.0.113.7"), "mx.example.com", "bounce@mail.example.com")

	if res.SPF != ResultNone {
		t.Fatalf("SPF = %q, want none", res.SPF)
	}
	if res.DKIM != ResultPass {
		t.Fatalf("DKIM = %q, want pass (detail=%q)", res.DKIM, res.Detail)
	}
	if res.DMARC != ResultPass {
		t.Fatalf("DMARC = %q, want pass via relaxed DKIM alignment (detail=%q)", res.DMARC, res.Detail)
	}
	if !res.AlignedPass {
		t.Fatal("AlignedPass = false, want true for DMARC pass")
	}
}

func TestVerifyStrictDMARCRejectsRelaxedSPFAsProof(t *testing.T) {
	resolver := newFakeResolver()
	resolver.txt["example.com"] = []string{"v=spf1 ip4:203.0.113.7 -all"}
	resolver.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=reject; aspf=s"}

	v := New("mail.example.com", time.Second, 5)
	v.Resolver = resolver
	raw := testMessage("alice@sub.example.com")
	res := v.Verify(context.Background(), raw, net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if res.SPF != ResultPass {
		t.Fatalf("SPF = %q, want pass (detail=%q)", res.SPF, res.Detail)
	}
	if res.DMARC != ResultFail {
		t.Fatalf("DMARC = %q, want fail under strict SPF alignment (detail=%q)", res.DMARC, res.Detail)
	}
	if res.AlignedPass {
		t.Fatal("AlignedPass = true, strict DMARC failure must not count as aligned proof")
	}
}

func TestVerifyDMARCSubdomainPolicy(t *testing.T) {
	resolver := newFakeResolver()
	resolver.txt["sub.example.com"] = []string{"v=spf1 ip4:203.0.113.7 -all"}
	resolver.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=none; sp=reject; aspf=r"}

	v := New("mail.example.com", time.Second, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), testMessage("alice@sub.example.com"), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@sub.example.com")

	if res.SPF != ResultPass {
		t.Fatalf("SPF = %q, want pass", res.SPF)
	}
	if res.DMARC != ResultPass {
		t.Fatalf("DMARC = %q, want pass (detail=%q)", res.DMARC, res.Detail)
	}
	if res.DMARCPolicy != "reject" {
		t.Fatalf("DMARC policy = %q, want subdomain policy reject", res.DMARCPolicy)
	}
}

func TestVerifyTamperedDKIM(t *testing.T) {
	privPEM, pubPEM, err := dkimgen.GenerateKeyPair()
	if err != nil {
		t.Fatalf("generate DKIM key: %v", err)
	}
	raw := signTestMessage(t, testMessage("alice@example.com"), "example.com", "default", privPEM)
	raw = bytes.Replace(raw, []byte("hello body"), []byte("hello BODY"), 1)

	resolver := newFakeResolver()
	resolver.txt["default._domainkey.example.com"] = []string{dkimgen.GetDKIMDNSRecord(pubPEM)}
	resolver.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=reject"}

	v := New("mail.example.com", time.Second, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), raw, net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")

	if res.DKIM != ResultFail {
		t.Fatalf("DKIM = %q, want fail (detail=%q)", res.DKIM, res.Detail)
	}
	if res.DMARC != ResultFail {
		t.Fatalf("DMARC = %q, want fail (detail=%q)", res.DMARC, res.Detail)
	}
}

func TestVerifyDNSFailureIsTaggedNotFatal(t *testing.T) {
	resolver := newFakeResolver()
	resolver.block = true

	v := New("mail.example.com", 20*time.Millisecond, 5)
	v.Resolver = resolver

	start := time.Now()
	res := v.Verify(context.Background(), testMessage("alice@example.com"), net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Verify exceeded timeout budget: %v", elapsed)
	}
	if res.SPF != ResultTempError {
		t.Fatalf("SPF = %q, want temperror", res.SPF)
	}
	if res.DMARC != ResultTempError {
		t.Fatalf("DMARC = %q, want temperror", res.DMARC)
	}
	if res.SPF == ResultPass || res.DMARC == ResultPass {
		t.Fatalf("DNS failure must not produce pass: %+v", res)
	}
}

func TestVerifyMissingFromHeader(t *testing.T) {
	raw := []byte("To: rcpt@example.com\r\nSubject: x\r\n\r\nbody\r\n")
	resolver := newFakeResolver()

	v := New("mailgo", time.Second, 5)
	v.Resolver = resolver
	res := v.Verify(context.Background(), raw, net.ParseIP("203.0.113.7"), "mx.example.com", "alice@example.com")
	if res.DMARC != ResultPermError {
		t.Fatalf("DMARC = %q, want permerror (detail=%q)", res.DMARC, res.Detail)
	}
	if !res.FromMalformed {
		t.Fatal("missing From header must be marked malformed")
	}
}

func TestSanitizeHeaderValueStripsCRLF(t *testing.T) {
	got := sanitizeHeaderValue("alice@example.com\r\nX-Evil: 1\x00")
	if strings.ContainsAny(got, "\r\n\x00") {
		t.Fatalf("sanitizeHeaderValue left control characters: %q", got)
	}
	if got != "alice@example.comX-Evil: 1" {
		t.Fatalf("sanitizeHeaderValue = %q", got)
	}
}

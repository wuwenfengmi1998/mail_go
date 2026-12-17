// Package mailauth verifies inbound SMTP sender authentication (SPF, DKIM,
// DMARC) and renders RFC 8601 Authentication-Results headers.
package mailauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	netmail "net/mail"
	"strings"
	"time"

	"mail_go/internal/mailutil"

	"blitiri.com.ar/go/spf"
	"github.com/emersion/go-msgauth/authres"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/emersion/go-msgauth/dmarc"
	"golang.org/x/net/publicsuffix"
)

// Authentication result values used in Authentication-Results headers.
const (
	ResultNone      = "none"
	ResultPass      = "pass"
	ResultFail      = "fail"
	ResultSoftFail  = "softfail"
	ResultNeutral   = "neutral"
	ResultTempError = "temperror"
	ResultPermError = "permerror"
)

const (
	defaultTimeout = 5 * time.Second
	defaultMaxDKIM = 5
	maxDetailLen   = 500
)

// Verifier performs inbound SPF/DKIM/DMARC checks. Resolver is intentionally
// compatible with net.Resolver so tests can inject a fake DNS implementation.
type Verifier struct {
	Resolver   spf.DNSResolver
	Timeout    time.Duration
	MaxDKIM    int
	AuthServID string
}

// Result is the outcome of verifying one inbound message.
type Result struct {
	SPF         string
	DKIM        string
	DMARC       string
	SPFDomain   string
	FromDomain  string
	FromDomains []string
	// FromMalformed 表示 From 头缺失或无法解析；多地址 From 可解析，
	// 但不满足 DMARC 单发件域要求（FromDomains 会包含全部地址域）。
	FromMalformed bool
	DMARCPolicy   string
	// AlignedPass 表示存在符合 DMARC 对齐要求的 SPF 或 DKIM 通过；无
	// DMARC 记录时按默认宽松对齐判断。供本地域严格入站策略使用。
	AlignedPass bool
	// Inconclusive 表示尚无对齐认证通过，但临时 DNS/校验错误可能使其通过。
	Inconclusive bool
	Detail       string
	Header       string
}

// New creates a Verifier. Zero timeout/maxDKIM values select safe defaults.
func New(authServID string, timeout time.Duration, maxDKIM int) *Verifier {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	if maxDKIM <= 0 {
		maxDKIM = defaultMaxDKIM
	}
	return &Verifier{
		Resolver:   net.DefaultResolver,
		Timeout:    timeout,
		MaxDKIM:    maxDKIM,
		AuthServID: sanitizeAuthServID(authServID),
	}
}

// Verify checks SPF, DKIM and DMARC for a raw RFC 5322 message. DNS failures
// and malformed messages are reported as result values; Verify never rejects
// a message by itself.
func (v *Verifier) Verify(ctx context.Context, raw []byte, ip net.IP, helo, mailFrom string) Result {
	if v == nil {
		return Result{SPF: ResultNone, DKIM: ResultNone, DMARC: ResultNone}
	}
	if v.Resolver == nil {
		// 不修改共享的 Verifier，避免并发校验时产生数据竞争。
		vv := *v
		vv.Resolver = net.DefaultResolver
		v = &vv
	}

	ctx, cancel := context.WithTimeout(ctx, v.Timeout)
	defer cancel()

	res := Result{
		SPF:   ResultNone,
		DKIM:  ResultNone,
		DMARC: ResultNone,
	}
	var detail []string

	spfDomain, spfResult := v.checkSPF(ctx, ip, helo, mailFrom)
	res.SPF = spfResult
	res.SPFDomain = spfDomain
	if spfDomain != "" {
		detail = append(detail, "spf domain="+spfDomain)
	}

	fromDomains, fromParseErr := fromHeaderDomains(raw)
	res.FromDomains = fromDomains
	var (
		fromDomain string
		fromErr    error
	)
	switch {
	case fromParseErr != nil:
		res.FromMalformed = true
		fromErr = fromParseErr
	case len(fromDomains) != 1:
		fromErr = errors.New("multiple From addresses")
	default:
		fromDomain = fromDomains[0]
	}
	res.FromDomain = fromDomain
	if fromErr != nil {
		detail = append(detail, "from: "+fromErr.Error())
	}

	dkimResult, dkimDomains, dkimTempDomains, dkimAuth, dkimDetail := v.checkDKIM(ctx, raw)
	res.DKIM = dkimResult
	if dkimDetail != "" {
		detail = append(detail, dkimDetail)
	}

	dmarcResult, policy := v.checkDMARC(ctx, fromDomain, fromErr, spfDomain, res.SPF, dkimDomains)
	res.DMARC = dmarcResult
	res.DMARCPolicy = policy
	if policy != "" {
		detail = append(detail, "dmarc policy="+policy)
	}

	// 本地域策略的对齐认证证明：有 DMARC 记录时尊重其严格/宽松对齐要求
	// （DMARC=pass 即证明通过）；没有 DMARC 记录时按默认宽松对齐判断。
	// 策略查询临时失败时，只有严格与宽松都成立的同域证明可直接通过。
	if fromErr == nil && fromDomain != "" {
		relaxedSPF := res.SPF == ResultPass &&
			alignedDomain(spfDomain, fromDomain, dmarc.AlignmentRelaxed)
		relaxedDKIM := false
		for _, d := range dkimDomains {
			if alignedDomain(d, fromDomain, dmarc.AlignmentRelaxed) {
				relaxedDKIM = true
				break
			}
		}
		exactSPF := res.SPF == ResultPass &&
			normalizeDomain(spfDomain) == normalizeDomain(fromDomain)
		exactDKIM := false
		for _, d := range dkimDomains {
			if normalizeDomain(d) == normalizeDomain(fromDomain) {
				exactDKIM = true
				break
			}
		}
		switch res.DMARC {
		case ResultPass:
			res.AlignedPass = true
		case ResultNone:
			// 无 DMARC 记录：按默认宽松对齐。
			res.AlignedPass = relaxedSPF || relaxedDKIM
		case ResultTempError, ResultPermError:
			res.AlignedPass = exactSPF || exactDKIM
			if !res.AlignedPass && res.DMARC == ResultTempError && (relaxedSPF || relaxedDKIM) {
				res.Inconclusive = true
			}
		}
		if !res.AlignedPass {
			if res.SPF == ResultTempError &&
				alignedDomain(spfDomain, fromDomain, dmarc.AlignmentRelaxed) {
				res.Inconclusive = true
			}
			for _, d := range dkimTempDomains {
				if d == "" || alignedDomain(d, fromDomain, dmarc.AlignmentRelaxed) {
					res.Inconclusive = true
					break
				}
			}
		}
	}

	results := []authres.Result{
		&authres.SPFResult{
			Value: authres.ResultValue(res.SPF),
			From:  sanitizeHeaderValue(mailFrom),
			Helo:  sanitizeHeaderValue(helo),
		},
	}
	results = append(results, dkimAuth...)
	results = append(results, &authres.DMARCResult{
		Value: authres.ResultValue(res.DMARC),
		From:  sanitizeHeaderValue(fromDomain),
	})
	res.Header = authres.Format(sanitizeAuthServID(v.AuthServID), results)
	res.Detail = truncateDetail(strings.Join(detail, "; "))
	return res
}

func (v *Verifier) checkSPF(ctx context.Context, ip net.IP, helo, mailFrom string) (domain, result string) {
	mailFrom = strings.TrimSpace(mailFrom)
	helo = strings.TrimSpace(helo)
	if ip == nil {
		return "", ResultPermError
	}

	sender := mailFrom
	if sender == "" {
		if helo == "" {
			return "", ResultNone
		}
		sender = "postmaster@" + helo
	}
	domain = addressDomain(sender)
	if domain == "" {
		domain = strings.TrimSuffix(strings.ToLower(helo), ".")
	}
	if domain == "" {
		return "", ResultNone
	}

	r, _ := spf.CheckHostWithSender(
		ip,
		helo,
		sender,
		spf.WithContext(ctx),
		spf.WithResolver(v.Resolver),
	)
	if ctx.Err() != nil && r == spf.PermError {
		// The SPF library only recognizes *net.DNSError as temporary; a
		// cancelled context can surface as PermError. Treat it as temporary so
		// a DNS outage never looks like a forged sender.
		return domain, ResultTempError
	}
	return domain, string(r)
}

func (v *Verifier) checkDKIM(ctx context.Context, raw []byte) (string, []string, []string, []authres.Result, string) {
	lookupTXT := func(name string) ([]string, error) {
		return v.Resolver.LookupTXT(ctx, name)
	}
	verifs, err := dkim.VerifyWithOptions(bytes.NewReader(raw), &dkim.VerifyOptions{
		LookupTXT:        lookupTXT,
		MaxVerifications: v.MaxDKIM,
	})

	var (
		detail      string
		allDomains  []string
		passDomains []string
		tempDomains []string
		auth        []authres.Result
		hasPass     bool
		hasFail     bool
		hasTemp     bool
		hasPerm     bool
	)
	if err != nil && !errors.Is(err, dkim.ErrTooManySignatures) {
		detail = "dkim: " + err.Error()
	}
	if len(verifs) == 0 {
		return ResultNone, nil, nil, nil, detail
	}

	for _, ver := range verifs {
		if ver == nil {
			continue
		}
		value := ResultFail
		switch {
		case ver.Err == nil:
			value = ResultPass
			hasPass = true
			if ver.Domain != "" {
				passDomains = append(passDomains, sanitizeHeaderValue(ver.Domain))
			}
		case dkim.IsTempFail(ver.Err):
			value = ResultTempError
			hasTemp = true
			tempDomains = append(tempDomains, sanitizeHeaderValue(ver.Domain))
		case dkim.IsPermFail(ver.Err):
			value = ResultPermError
			hasPerm = true
		default:
			hasFail = true
		}

		if ver.Domain != "" {
			allDomains = append(allDomains, sanitizeHeaderValue(ver.Domain))
		}
		auth = append(auth, &authres.DKIMResult{
			Value:      authres.ResultValue(value),
			Domain:     sanitizeHeaderValue(ver.Domain),
			Identifier: sanitizeHeaderValue(ver.Identifier),
		})
	}
	if len(allDomains) > 0 {
		d := "dkim d=" + strings.Join(allDomains, ",")
		if detail == "" {
			detail = d
		} else {
			detail += " " + d
		}
	}

	result := ResultNone
	switch {
	case hasPass:
		result = ResultPass
	case hasFail:
		result = ResultFail
	case hasTemp:
		result = ResultTempError
	case hasPerm:
		result = ResultPermError
	}
	if ctx.Err() != nil && !hasPass {
		result = ResultTempError
	}
	return result, passDomains, tempDomains, auth, detail
}

func (v *Verifier) checkDMARC(ctx context.Context, fromDomain string, fromErr error, spfDomain, spfResult string, dkimDomains []string) (string, string) {
	if fromErr != nil || fromDomain == "" {
		return ResultPermError, ""
	}

	rec, policyDomain, err := v.lookupDMARCPolicy(ctx, fromDomain)
	if err != nil {
		switch {
		case errors.Is(err, dmarc.ErrNoPolicy):
			return ResultNone, ""
		case ctx.Err() != nil, dmarc.IsTempFail(err):
			return ResultTempError, ""
		default:
			return ResultPermError, ""
		}
	}

	policy := rec.Policy
	if !strings.EqualFold(policyDomain, fromDomain) && rec.SubdomainPolicy != "" {
		policy = rec.SubdomainPolicy
	}

	spfAligned := spfResult == ResultPass && alignedDomain(spfDomain, fromDomain, rec.SPFAlignment)
	dkimAligned := false
	for _, d := range dkimDomains {
		if alignedDomain(d, fromDomain, rec.DKIMAlignment) {
			dkimAligned = true
			break
		}
	}
	if spfAligned || dkimAligned {
		return ResultPass, string(policy)
	}
	return ResultFail, string(policy)
}

func (v *Verifier) lookupDMARCPolicy(ctx context.Context, domain string) (*dmarc.Record, string, error) {
	lookupTXT := func(name string) ([]string, error) {
		return v.Resolver.LookupTXT(ctx, name)
	}
	opts := &dmarc.LookupOptions{LookupTXT: lookupTXT}

	rec, err := dmarc.LookupWithOptions(domain, opts)
	if err == nil {
		return rec, domain, nil
	}
	if !errors.Is(err, dmarc.ErrNoPolicy) {
		return nil, "", err
	}

	org := organizationalDomain(domain)
	if org == "" || strings.EqualFold(org, domain) {
		return nil, "", err
	}
	rec, err = dmarc.LookupWithOptions(org, opts)
	if err != nil {
		return nil, "", err
	}
	return rec, org, nil
}

func alignedDomain(authDomain, fromDomain string, mode dmarc.AlignmentMode) bool {
	authDomain = normalizeDomain(authDomain)
	fromDomain = normalizeDomain(fromDomain)
	if authDomain == "" || fromDomain == "" {
		return false
	}
	if authDomain == fromDomain {
		return true
	}
	if mode == dmarc.AlignmentStrict {
		return false
	}
	authOrg := organizationalDomain(authDomain)
	fromOrg := organizationalDomain(fromDomain)
	return authOrg != "" && fromOrg != "" && authOrg == fromOrg
}

func organizationalDomain(domain string) string {
	domain = normalizeDomain(domain)
	if domain == "" {
		return ""
	}
	org, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		return domain
	}
	return org
}

// FromHeaderAddresses parses the single From field using the same RFC 2047
// decoder as inbound sender authentication.
func FromHeaderAddresses(raw []byte) ([]*netmail.Address, error) {
	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("parse message header: %w", err)
	}
	fromHeaders := msg.Header["From"]
	if len(fromHeaders) == 0 {
		return nil, errors.New("missing From header")
	}
	if len(fromHeaders) != 1 {
		return nil, errors.New("multiple From headers")
	}
	value := strings.TrimSpace(fromHeaders[0])
	if value == "" {
		return nil, errors.New("missing From header")
	}
	parser := netmail.AddressParser{WordDecoder: mailutil.NewWordDecoder()}
	addrs, err := parser.ParseList(value)
	if err != nil || len(addrs) == 0 {
		return nil, errors.New("invalid From header")
	}
	return addrs, nil
}

func fromHeaderDomains(raw []byte) ([]string, error) {
	addrs, err := FromHeaderAddresses(raw)
	if err != nil {
		return nil, err
	}
	domains := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		domain := addressDomain(addr.Address)
		if domain == "" {
			return nil, errors.New("invalid From domain")
		}
		domains = append(domains, domain)
	}
	return domains, nil
}

func addressDomain(addr string) string {
	addr = strings.TrimSpace(addr)
	if i := strings.LastIndexByte(addr, '<'); i >= 0 {
		if j := strings.IndexByte(addr[i+1:], '>'); j >= 0 {
			addr = addr[i+1 : i+1+j]
		}
	}
	at := strings.LastIndexByte(addr, '@')
	if at < 0 || at == len(addr)-1 {
		return ""
	}
	return normalizeDomain(addr[at+1:])
}

func normalizeDomain(domain string) string {
	domain = strings.TrimSpace(strings.TrimSuffix(domain, "."))
	return strings.ToLower(domain)
}

func sanitizeAuthServID(id string) string {
	id = strings.TrimSpace(id)
	var b strings.Builder
	for _, r := range id {
		if r > ' ' && r < 0x7f && r != ';' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "mailgo"
	}
	return b.String()
}

// sanitizeHeaderValue strips CR/LF and control characters from values that
// are embedded into Authentication-Results. authres.Format only quotes
// specials and does not remove CRLF, so this must run first to prevent header
// injection from crafted envelope/DKIM values.
func sanitizeHeaderValue(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\r' || r == '\n' || r == 0:
			return -1
		case r < 0x20 || r == 0x7f:
			return ' '
		default:
			return r
		}
	}, strings.TrimSpace(s))
	if len(s) > 1024 {
		s = s[:1024]
	}
	return s
}

func truncateDetail(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, s)
	runes := []rune(s)
	if len(runes) > maxDetailLen {
		return string(runes[:maxDetailLen])
	}
	return s
}

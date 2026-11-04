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
	DMARCPolicy string
	Detail      string
	Header      string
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

	fromDomain, fromErr := fromHeaderDomain(raw)
	res.FromDomain = fromDomain
	if fromErr != nil {
		detail = append(detail, "from: "+fromErr.Error())
	}

	dkimResult, dkimDomains, dkimAuth, dkimDetail := v.checkDKIM(ctx, raw)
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

func (v *Verifier) checkDKIM(ctx context.Context, raw []byte) (string, []string, []authres.Result, string) {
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
		return ResultNone, nil, nil, detail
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
	return result, passDomains, auth, detail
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

func fromHeaderDomain(raw []byte) (string, error) {
	msg, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("parse message header: %w", err)
	}
	value := strings.TrimSpace(msg.Header.Get("From"))
	if value == "" {
		return "", errors.New("missing From header")
	}
	addrs, err := netmail.ParseAddressList(value)
	if err != nil || len(addrs) == 0 {
		domain := addressDomain(value)
		if domain == "" {
			return "", errors.New("invalid From header")
		}
		return domain, nil
	}
	if len(addrs) != 1 {
		return "", errors.New("multiple From addresses")
	}
	domain := addressDomain(addrs[0].Address)
	if domain == "" {
		return "", errors.New("invalid From domain")
	}
	return domain, nil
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

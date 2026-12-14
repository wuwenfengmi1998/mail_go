package mailsearch

import (
	"slices"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
)

func TestParseSearchTermsAndWebQuery(t *testing.T) {
	got := ParseSearchTerms(`  foo "bar baz" FOO 合同  `)
	if want := []string{"foo", "bar baz", "合同"}; !slices.Equal(got, want) {
		t.Fatalf("ParseSearchTerms = %v, want %v", got, want)
	}
	if got := ParseSearchTerms(`"open phrase`); !slices.Equal(got, []string{"open phrase"}) {
		t.Fatalf("unclosed quote = %v", got)
	}
	if got := ParseSearchTerms(`""`); len(got) != 0 {
		t.Fatalf("empty quotes = %v, want empty", got)
	}

	msg := &db.Message{Subject: "Quarterly Report", TextBody: "plain needle content"}
	q := ParseWebQuery(`quarterly "plain needle"`)
	if !q.Expr.Match(NewCandidate(msg, CandidateOptions{})) {
		t.Fatal("multi-term AND + quoted phrase should match")
	}
	if ParseWebQuery("quarterly 发票").Expr.Match(NewCandidate(msg, CandidateOptions{})) {
		t.Fatal("multi-term AND should not match missing term")
	}
	// 字面通配符不再具有 SQL LIKE 语义
	percent := NewCandidate(&db.Message{Subject: "100% done"}, CandidateOptions{})
	if !ParseWebQuery("%").Expr.Match(percent) {
		t.Fatal("literal % should match subject containing %")
	}
	other := NewCandidate(&db.Message{Subject: "100 done"}, CandidateOptions{})
	if ParseWebQuery("%").Expr.Match(other) {
		t.Fatal("% must be treated literally")
	}
}

func TestCandidateFieldsHTMLAndAttachments(t *testing.T) {
	base := &db.Message{
		Subject:  "Quarterly Report",
		FromAddr: "Alice <alice@example.com>",
		ToAddr:   "bob@example.com",
		CcAddr:   "carol@example.com",
		TextBody: "plain needle content",
	}
	baseCand := NewCandidate(base, CandidateOptions{Attachments: []string{"needle-report.pdf"}})
	for _, query := range []string{"quarterly", "alice@example.com", "bob@example.com", "carol@example.com", "needle", "NEEDLE-REPORT"} {
		if !ParseWebQuery(query).Expr.Match(baseCand) {
			t.Fatalf("query %q should match candidate", query)
		}
	}

	htmlOnly := &db.Message{
		Subject:  "HTML only",
		HtmlBody: `<style>.hidden-class { color: red }</style><p>Hello <b>HiddenKeyword</b></p><script>menuNoise</script>`,
	}
	htmlCand := NewCandidate(htmlOnly, CandidateOptions{})
	if !ParseWebQuery("hiddenkeyword").Expr.Match(htmlCand) {
		t.Fatal("visible HTML text should match")
	}
	if ParseWebQuery("menuNoise").Expr.Match(htmlCand) {
		t.Fatal("script content must not match")
	}
	if ParseWebQuery("hidden-class").Expr.Match(htmlCand) {
		t.Fatal("CSS content must not match")
	}

	chinese := &db.Message{Subject: "合同审批", TextBody: "请查收附件发票"}
	if !ParseWebQuery("发票").Expr.Match(NewCandidate(chinese, CandidateOptions{})) {
		t.Fatal("Chinese substring should match")
	}
}

func TestHeadersFullTextAndFlags(t *testing.T) {
	raw := "From: Alice <alice@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Cc: Carol <cc-only-target@example.com>\r\n" +
		"Bcc: hidden@example.com\r\n" +
		"Subject: =?UTF-8?B?5rWL6K+V5Li76aKY?=\r\n" + // 测试主题
		"X-Custom: SecretToken123\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\nbody\r\n"
	msg := &db.Message{
		FromAddr: "Alice <alice@example.com>", ToAddr: "alice@example.com",
		CcAddr: "Carol <cc-only-target@example.com>", Subject: "测试主题",
		TextBody: "body", RawData: raw,
	}
	cand := NewCandidate(msg, CandidateOptions{})
	cases := []struct {
		name string
		expr Expr
		want bool
	}{
		{"Bcc value", Header("Bcc", "hidden@"), true},
		{"X-Custom case-insensitive", Header("X-Custom", "secrettoken"), true},
		{"X-Custom exists empty", Header("X-Custom", ""), true},
		{"missing header", Header("X-Missing", ""), false},
		{"encoded subject", Header("Subject", "测试主题"), true},
		{"TEXT arbitrary header", Term(FieldText, "secrettoken123"), true},
		{"TEXT cc", Term(FieldText, "cc-only-target@example.com"), true},
	}
	for _, tc := range cases {
		if got := tc.expr.Match(cand); got != tc.want {
			t.Fatalf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}

	// 无 RawData 时标准字段仍可兜底检索
	legacy := NewCandidate(&db.Message{
		Subject: "Legacy", FromAddr: "Legacy Sender <legacy@example.com>",
		CcAddr: "legacy-cc@example.com", TextBody: "legacy body",
	}, CandidateOptions{})
	if !Header("From", "legacy@").Match(legacy) || !Term(FieldText, "legacy-cc").Match(legacy) {
		t.Fatal("DB field fallback should work without RawData")
	}

	// Flags
	flagged := &db.Message{IsRead: true, IsFlagged: true, IsAnswered: true, IsDraft: true}
	flagCand := NewCandidate(flagged, CandidateOptions{})
	for _, name := range []string{`\Seen`, `\Flagged`, `\Answered`, `\Draft`} {
		if !Flag(name).Match(flagCand) {
			t.Fatalf("flag %s should match", name)
		}
	}
	if Flag(`\Deleted`).Match(flagCand) {
		t.Fatal("\\Deleted should not match")
	}
	if Flag("customkeyword").Match(flagCand) || Flag(`\Recent`).Match(flagCand) {
		t.Fatal("unsupported keyword/\\Recent must be treated as unset")
	}
	if !Not(Flag("customkeyword")).Match(flagCand) {
		t.Fatal("UNKEYWORD should match when keyword unset")
	}
}

func TestDatesSizesAndNumberSets(t *testing.T) {
	day := func(y int, m time.Month, d, h int) time.Time {
		return time.Date(y, m, d, h, 0, 0, 0, time.UTC)
	}
	msg := &db.Message{
		Date:      day(2025, 1, 1, 23),
		CreatedAt: day(2025, 3, 10, 23),
	}
	cand := NewCandidate(msg, CandidateOptions{RawSize: 200, RawSizeKnown: true})
	cand.Seq, cand.UID, cand.MaxSeq, cand.MaxUID = 2, 10, 5, 50

	if !Date(false, day(2025, 3, 10, 0), day(2025, 3, 11, 0)).Match(cand) {
		t.Fatal("internal date ON 3/10 should match")
	}
	if Date(false, day(2025, 3, 11, 0), time.Time{}).Match(cand) {
		t.Fatal("internal date SINCE 3/11 should not match")
	}
	if !Date(true, day(2025, 1, 1, 0), day(2025, 1, 2, 0)).Match(cand) {
		t.Fatal("sent date ON 1/1 should match")
	}
	if Date(true, day(2025, 2, 1, 0), time.Time{}).Match(cand) {
		t.Fatal("sent date SINCE 2/1 should not match")
	}

	if !Size(100, 0).Match(cand) || Size(300, 0).Match(cand) {
		t.Fatal("LARGER size matching failed")
	}
	if !Size(0, 300).Match(cand) || Size(0, 100).Match(cand) {
		t.Fatal("SMALLER size matching failed")
	}

	if !UIDSet([]NumRange{{Start: 10, Stop: 20}}).Match(cand) {
		t.Fatal("UID range should match")
	}
	if UIDSet([]NumRange{{Start: 11, Stop: 20}}).Match(cand) {
		t.Fatal("UID range should not match")
	}
	if !UIDSet([]NumRange{{Start: 5, Stop: 0}}).Match(cand) {
		t.Fatal("UID 5:* should match UID 10 within MaxUID")
	}
	if UIDSet([]NumRange{{Start: 11, Stop: 0}}).Match(cand) {
		t.Fatal("UID 11:* should not match UID 10")
	}
	if !SeqSet([]NumRange{{Start: 1, Stop: 2}}).Match(cand) {
		t.Fatal("seq range should match")
	}
	// 嵌套 NOT/OR 组合
	expr := And(
		Not(UIDSet([]NumRange{{Start: 10, Stop: 10}})),
		Or(SeqSet([]NumRange{{Start: 2, Stop: 2}}), Flag(`\Seen`)),
	)
	if expr.Match(cand) {
		t.Fatal("NOT UID should reject candidate")
	}
}

func TestHTMLToTextAndSnippet(t *testing.T) {
	raw := `<style>.hidden-class{color:red}</style><p>Hello &amp; <b>World</b></p><script>x()</script>`
	if got, want := HTMLToText(raw), "Hello & World"; got != want {
		t.Fatalf("HTMLToText = %q, want %q", got, want)
	}

	body := strings.Repeat("x", 200) + "深山关键词" + strings.Repeat("y", 200)
	msg := &db.Message{TextBody: body, HtmlBody: "<p>html</p>"}
	snippet := Snippet(msg, []string{"深山关键词"})
	if !strings.Contains(snippet, "深山关键词") || !strings.HasPrefix(snippet, "…") || !strings.HasSuffix(snippet, "…") {
		t.Fatalf("snippet = %q, want context around keyword", snippet)
	}

	htmlMsg := &db.Message{HtmlBody: `<p>Visible HTMLToken</p>`}
	if got := Snippet(htmlMsg, []string{"htmltoken"}); !strings.Contains(got, "HTMLToken") {
		t.Fatalf("HTML-only snippet = %q, want contain token", got)
	}
	if got := Snippet(&db.Message{Subject: "only subject"}, []string{"subject"}); got != "" {
		t.Fatalf("snippet without body = %q, want empty", got)
	}
}

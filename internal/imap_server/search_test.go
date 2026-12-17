package imap_server

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"mail_go/internal/db"
	"mail_go/internal/store"

	"github.com/emersion/go-imap/v2"
)

func seedSearchMessage(t *testing.T, stores *store.Stores, msg *db.Message) *db.Message {
	t.Helper()
	if msg.UserID == 0 {
		msg.UserID = 1
	}
	if msg.Folder == "" {
		msg.Folder = "INBOX"
	}
	if err := stores.Mails.Create(msg); err != nil {
		t.Fatalf("create search message: %v", err)
	}
	return msg
}

func uint32IDs(ids []uint) []uint32 {
	out := make([]uint32, 0, len(ids))
	for _, id := range ids {
		out = append(out, uint32(id))
	}
	slices.Sort(out)
	return out
}

// 回归：NOT / OR 嵌套内的 UID 与序号条件不能被忽略。
func TestSearchNestedUIDAndSeqCriteria(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	ids := seedMailbox(t, stores, 1, 5)
	c := loginAndSelect(t, addr)

	// NOT UID ids[1]:ids[2] → 其余 3 封
	got := searchUIDs(t, c, &imap.SearchCriteria{
		Not: []imap.SearchCriteria{{UID: uidSets(imap.UID(ids[1]), imap.UID(ids[2]))}},
	})
	want := uint32IDs([]uint{ids[0], ids[3], ids[4]})
	if !slices.Equal(got, want) {
		t.Fatalf("NOT UID 结果 = %v, want %v", got, want)
	}

	// OR UID ids[0] UID ids[3]
	got = searchUIDs(t, c, &imap.SearchCriteria{
		Or: [][2]imap.SearchCriteria{
			{
				imap.SearchCriteria{UID: uidSets(imap.UID(ids[0]), imap.UID(ids[0]))},
				imap.SearchCriteria{UID: uidSets(imap.UID(ids[3]), imap.UID(ids[3]))},
			},
		},
	})
	want = uint32IDs([]uint{ids[0], ids[3]})
	if !slices.Equal(got, want) {
		t.Fatalf("OR UID 结果 = %v, want %v", got, want)
	}

	// OR 序号 1 或 4
	got = searchSeqs(t, c, &imap.SearchCriteria{
		Or: [][2]imap.SearchCriteria{
			{
				imap.SearchCriteria{SeqNum: seqSets(1, 1)},
				imap.SearchCriteria{SeqNum: seqSets(4, 4)},
			},
		},
	})
	if wantSeq := []uint32{1, 4}; !slices.Equal(got, wantSeq) {
		t.Fatalf("OR 序号结果 = %v, want %v", got, wantSeq)
	}

	// NOT (UID 区间) 与顶层 UNSEEN 组合：把 ids[4] 标为已读后只剩 ids[0], ids[3]
	if _, err := c.Store(imap.UIDSetNum(imap.UID(ids[4])), &imap.StoreFlags{
		Op:    imap.StoreFlagsAdd,
		Flags: []imap.Flag{imap.FlagSeen},
	}, nil).Collect(); err != nil {
		t.Fatalf("store seen: %v", err)
	}
	combined := &imap.SearchCriteria{
		Not:     []imap.SearchCriteria{{UID: uidSets(imap.UID(ids[1]), imap.UID(ids[2]))}},
		NotFlag: []imap.Flag{imap.FlagSeen},
	}
	got = searchUIDs(t, c, combined)
	want = uint32IDs([]uint{ids[0], ids[3]})
	if !slices.Equal(got, want) {
		t.Fatalf("复合嵌套结果 = %v, want %v", got, want)
	}
}

// \Answered / \Draft 持久化与搜索；未实现的关键字与 \Recent 必须按未设置处理。
func TestSearchFlagsAnsweredDraftAndUnsupported(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	ids := seedMailbox(t, stores, 1, 3)
	c := loginAndSelect(t, addr)

	if _, err := c.Store(imap.UIDSetNum(imap.UID(ids[1])), &imap.StoreFlags{
		Op:    imap.StoreFlagsAdd,
		Flags: []imap.Flag{imap.FlagAnswered},
	}, nil).Collect(); err != nil {
		t.Fatalf("store answered: %v", err)
	}
	if _, err := c.Store(imap.UIDSetNum(imap.UID(ids[2])), &imap.StoreFlags{
		Op:    imap.StoreFlagsAdd,
		Flags: []imap.Flag{imap.FlagDraft},
	}, nil).Collect(); err != nil {
		t.Fatalf("store draft: %v", err)
	}

	// FETCH 返回 \Answered
	msgs, err := c.Fetch(imap.UIDSetNum(imap.UID(ids[1])), &imap.FetchOptions{
		UID:   true,
		Flags: true,
	}).Collect()
	if err != nil || len(msgs) != 1 {
		t.Fatalf("fetch answered msg = %v err=%v", msgs, err)
	}
	if !slices.Contains(msgs[0].Flags, imap.FlagAnswered) {
		t.Fatalf("fetch flags = %v, want include \\Answered", msgs[0].Flags)
	}

	if got, want := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagAnswered}}), []uint32{uint32(ids[1])}; !slices.Equal(got, want) {
		t.Fatalf("ANSWERED = %v, want %v", got, want)
	}
	if got, want := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDraft}}), []uint32{uint32(ids[2])}; !slices.Equal(got, want) {
		t.Fatalf("DRAFT = %v, want %v", got, want)
	}
	if got, want := searchUIDs(t, c, &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagAnswered}}), uint32IDs([]uint{ids[0], ids[2]}); !slices.Equal(got, want) {
		t.Fatalf("UNANSWERED = %v, want %v", got, want)
	}
	if got, want := searchUIDs(t, c, &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagDraft}}), uint32IDs([]uint{ids[0], ids[1]}); !slices.Equal(got, want) {
		t.Fatalf("UNDRAFT = %v, want %v", got, want)
	}

	// 未支持的关键字与 \Recent 不能错误匹配全部邮件
	if got := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.Flag("customkeyword")}}); len(got) != 0 {
		t.Fatalf("KEYWORD 结果 = %v, want 空集", got)
	}
	all := uint32IDs(ids)
	if got := searchUIDs(t, c, &imap.SearchCriteria{NotFlag: []imap.Flag{imap.Flag("customkeyword")}}); !slices.Equal(got, all) {
		t.Fatalf("UNKEYWORD 结果 = %v, want %v", got, all)
	}
	if got := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.Flag(`\Recent`)}}); len(got) != 0 {
		t.Fatalf("RECENT 结果 = %v, want 空集", got)
	}
	if got := searchUIDs(t, c, &imap.SearchCriteria{NotFlag: []imap.Flag{imap.Flag(`\Recent`)}}); !slices.Equal(got, all) {
		t.Fatalf("UNRECENT 结果 = %v, want %v", got, all)
	}

	// STORE SET 必须清除未列出的 \Answered
	if _, err := c.Store(imap.UIDSetNum(imap.UID(ids[1])), &imap.StoreFlags{
		Op:    imap.StoreFlagsSet,
		Flags: []imap.Flag{imap.FlagSeen},
	}, nil).Collect(); err != nil {
		t.Fatalf("store set seen: %v", err)
	}
	if got := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagAnswered}}); len(got) != 0 {
		t.Fatalf("after SET, ANSWERED = %v, want 空集", got)
	}
	if got, want := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagSeen}}), []uint32{uint32(ids[1])}; !slices.Equal(got, want) {
		t.Fatalf("after SET, SEEN = %v, want %v", got, want)
	}
}

// SINCE/BEFORE 按 INTERNALDATE（到达时间）且仅比较日期；SENTSINCE/SENTBEFORE
// 按 Date 头且仅比较日期。
func TestSearchDatesInternalVsSent(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	day := func(y int, m time.Month, d, h int) time.Time {
		return time.Date(y, m, d, h, 0, 0, 0, time.UTC)
	}
	a := seedSearchMessage(t, stores, &db.Message{
		Subject:   "a",
		Date:      day(2025, 1, 1, 10),
		CreatedAt: day(2025, 3, 10, 10),
	})
	b := seedSearchMessage(t, stores, &db.Message{
		Subject:   "b",
		Date:      day(2025, 2, 15, 10),
		CreatedAt: day(2025, 1, 5, 10),
	})
	cMsg := seedSearchMessage(t, stores, &db.Message{
		Subject:   "c",
		Date:      day(2025, 3, 10, 23),
		CreatedAt: day(2025, 3, 10, 23),
	})
	ids := []uint{a.ID, b.ID, cMsg.ID}
	client := loginAndSelect(t, addr)

	if got, want := searchUIDs(t, client, &imap.SearchCriteria{Since: day(2025, 3, 1, 0)}), uint32IDs([]uint{ids[0], ids[2]}); !slices.Equal(got, want) {
		t.Fatalf("SINCE = %v, want %v", got, want)
	}
	// BEFORE 3/10：仅 CreatedAt 在 3/10 之前（b）命中；日期按整天比较
	before := &imap.SearchCriteria{Before: day(2025, 3, 10, 0)}
	if got, want := searchUIDs(t, client, before), []uint32{uint32(ids[1])}; !slices.Equal(got, want) {
		t.Fatalf("BEFORE = %v, want %v", got, want)
	}
	// ON 3/10：Since=3/10 Before=3/11
	on := &imap.SearchCriteria{Since: day(2025, 3, 10, 0), Before: day(2025, 3, 11, 0)}
	if got, want := searchUIDs(t, client, on), uint32IDs([]uint{ids[0], ids[2]}); !slices.Equal(got, want) {
		t.Fatalf("ON = %v, want %v", got, want)
	}
	// SENTSINCE 2/1：按 Date 头，b、c 命中（a 的 Date 在 1/1）
	if got, want := searchUIDs(t, client, &imap.SearchCriteria{SentSince: day(2025, 2, 1, 0)}), uint32IDs([]uint{ids[1], ids[2]}); !slices.Equal(got, want) {
		t.Fatalf("SENTSINCE = %v, want %v", got, want)
	}
	if got, want := searchUIDs(t, client, &imap.SearchCriteria{SentBefore: day(2025, 2, 1, 0)}), []uint32{uint32(ids[0])}; !slices.Equal(got, want) {
		t.Fatalf("SENTBEFORE = %v, want %v", got, want)
	}
	// SENTON 2/15 = SentSince 2/15 + SentBefore 2/16
	sentOn := &imap.SearchCriteria{SentSince: day(2025, 2, 15, 0), SentBefore: day(2025, 2, 16, 0)}
	if got, want := searchUIDs(t, client, sentOn), []uint32{uint32(ids[1])}; !slices.Equal(got, want) {
		t.Fatalf("SENTON = %v, want %v", got, want)
	}
}

// 任意 HEADER / BCC 搜索（含 RFC 2047 解码与无 RawData 兜底）、TEXT 包含 Cc
// 与任意头、BODY 忽略 HTML 标签与样式。
func TestSearchHeadersTextAndBody(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	rawM1 := "From: Alice <alice@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Cc: Carol <cc-only-target@example.com>\r\n" +
		"Bcc: hidden@example.com\r\n" +
		"Subject: =?UTF-8?B?5rWL6K+V5Li76aKY?=\r\n" + // 测试主题
		"X-Custom: SecretToken123\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"first message body\r\n"
	m1 := seedSearchMessage(t, stores, &db.Message{
		FromAddr: "Alice <alice@example.com>",
		ToAddr:   "alice@example.com",
		CcAddr:   "Carol <cc-only-target@example.com>",
		Subject:  "测试主题",
		TextBody: "first message body",
		RawData:  rawM1,
	})
	rawM2 := "From: Bob <bob@example.com>\r\n" +
		"To: alice@example.com\r\n" +
		"Subject: Plain Subject\r\n" +
		"X-Custom: OtherValue\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"second message body\r\n"
	m2 := seedSearchMessage(t, stores, &db.Message{
		FromAddr: "Bob <bob@example.com>",
		ToAddr:   "alice@example.com",
		Subject:  "Plain Subject",
		TextBody: "second message body",
		RawData:  rawM2,
	})
	m3 := seedSearchMessage(t, stores, &db.Message{
		FromAddr: "Legacy Sender <legacy@example.com>",
		ToAddr:   "alice@example.com",
		CcAddr:   "legacy-cc@example.com",
		Subject:  "Legacy",
		TextBody: "legacy body",
	})
	m4 := seedSearchMessage(t, stores, &db.Message{
		FromAddr: "html@example.com",
		ToAddr:   "alice@example.com",
		Subject:  "HTML",
		HtmlBody: `<style>.hidden-class { color: red }</style><p>Visible <b>HTMLToken</b></p>`,
	})
	client := loginAndSelect(t, addr)

	check := func(name string, criteria *imap.SearchCriteria, wantIDs ...uint) {
		t.Helper()
		got := searchUIDs(t, client, criteria)
		want := uint32IDs(wantIDs)
		if !slices.Equal(got, want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}
	check("HEADER Bcc", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Bcc", Value: "hidden@"}}}, m1.ID)
	check("HEADER X-Custom 大小写", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "X-Custom", Value: "secrettoken"}}}, m1.ID)
	check("HEADER X-Custom 存在", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "X-Custom", Value: ""}}}, m1.ID, m2.ID)
	check("HEADER 不存在", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "X-Missing", Value: ""}}})
	check("HEADER Subject 解码", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "测试主题"}}}, m1.ID)
	check("HEADER From 兜底", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "From", Value: "legacy@"}}}, m3.ID)
	check("TEXT Cc", &imap.SearchCriteria{Text: []string{"legacy-cc@example.com"}}, m3.ID)
	check("TEXT 任意头", &imap.SearchCriteria{Text: []string{"secrettoken123"}}, m1.ID)
	check("BODY HTML 可见文本", &imap.SearchCriteria{Body: []string{"htmltoken"}}, m4.ID)
	check("BODY 忽略 style", &imap.SearchCriteria{Body: []string{"hidden-class"}})
}

func TestSearchLargerSmaller(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	small := seedSearchMessage(t, stores, &db.Message{
		Subject: "small",
		RawData: "From: a@b\r\nSubject: small\r\n\r\nshort",
	})
	large := seedSearchMessage(t, stores, &db.Message{
		Subject: "large",
		RawData: "From: a@b\r\nSubject: large\r\n\r\n" + strings.Repeat("x", 300),
	})
	client := loginAndSelect(t, addr)
	if got, want := searchUIDs(t, client, &imap.SearchCriteria{Larger: 100}), []uint32{uint32(large.ID)}; !slices.Equal(got, want) {
		t.Fatalf("LARGER = %v, want %v", got, want)
	}
	if got, want := searchUIDs(t, client, &imap.SearchCriteria{Smaller: 100}), []uint32{uint32(small.ID)}; !slices.Equal(got, want) {
		t.Fatalf("SMALLER = %v, want %v", got, want)
	}
}

// APPEND/COPY 保留 \Answered 与 \Draft，并能在目标文件夹检索到。
func TestAppendAndCopyPersistAnsweredDraft(t *testing.T) {
	_, addr := startIntegrationServer(t)
	c := loginAndSelect(t, addr)

	raw := "From: alice@example.com\r\nTo: alice@example.com\r\nSubject: draft\r\n\r\nbody\r\n"
	appendCmd := c.Append("INBOX", int64(len(raw)), &imap.AppendOptions{
		Flags: []imap.Flag{imap.FlagAnswered, imap.FlagDraft},
	})
	if _, err := appendCmd.Write([]byte(raw)); err != nil {
		t.Fatalf("append write: %v", err)
	}
	if err := appendCmd.Close(); err != nil {
		t.Fatalf("append close: %v", err)
	}
	appended, err := appendCmd.Wait()
	if err != nil {
		t.Fatalf("append wait: %v", err)
	}

	// 重新 SELECT 让新邮件进入当前视图
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatalf("reselect: %v", err)
	}
	if got, want := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagAnswered}}), []uint32{uint32(appended.UID)}; !slices.Equal(got, want) {
		t.Fatalf("APPEND ANSWERED = %v, want %v", got, want)
	}
	if got, want := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDraft}}), []uint32{uint32(appended.UID)}; !slices.Equal(got, want) {
		t.Fatalf("APPEND DRAFT = %v, want %v", got, want)
	}

	if _, err := c.Copy(imap.UIDSetNum(appended.UID), "Drafts").Wait(); err != nil {
		t.Fatalf("copy: %v", err)
	}
	if _, err := c.Select("Drafts", nil).Wait(); err != nil {
		t.Fatalf("select Drafts: %v", err)
	}
	answered := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagAnswered}})
	draft := searchUIDs(t, c, &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDraft}})
	if len(answered) != 1 || !slices.Equal(answered, draft) {
		t.Fatalf("COPY flags: answered=%v draft=%v, want 同一封且保留两个标志", answered, draft)
	}
}

func TestAppendAndCopyEnforceQuota(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	user, err := stores.Users.GetByID(1)
	if err != nil {
		t.Fatal(err)
	}
	raw := "From: alice@example.com\r\nSubject: draft\r\n\r\nbody\r\n"
	size := int64(len(raw) + len("body\r\n"))
	user.QuotaBytes = 3 * size
	if err := stores.Users.Update(user); err != nil {
		t.Fatal(err)
	}

	c := loginAndSelect(t, addr)
	appendMessage := func() (*imap.AppendData, error) {
		t.Helper()
		cmd := c.Append("INBOX", int64(len(raw)), nil)
		if _, err := cmd.Write([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Close(); err != nil {
			t.Fatal(err)
		}
		return cmd.Wait()
	}
	first, err := appendMessage()
	if err != nil {
		t.Fatal(err)
	}
	second, err := appendMessage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	assertOverQuota := func(err error) {
		t.Helper()
		var imapErr *imap.Error
		if !errors.As(err, &imapErr) || imapErr.Code != imap.ResponseCodeOverQuota {
			t.Fatalf("got %v, want OVERQUOTA", err)
		}
	}
	_, err = c.Copy(imap.UIDSetNum(first.UID, second.UID), "Drafts").Wait()
	assertOverQuota(err)
	if count, err := stores.Mails.CountByUserAndFolder(user.ID, "Drafts"); err != nil || count != 0 {
		t.Fatalf("Drafts count = %d, err = %v, want zero", count, err)
	}
	if _, err := appendMessage(); err != nil {
		t.Fatalf("append after rolled-back COPY: %v", err)
	}
	_, err = appendMessage()
	assertOverQuota(err)
	if updated, err := stores.Users.GetByID(user.ID); err != nil || updated.UsedBytes != 3*size {
		t.Fatalf("user = %+v, err = %v, want used_bytes = %d", updated, err, 3*size)
	}
}

// ESEARCH: 广告 ESEARCH（不广告 SEARCHRES），RETURN MIN/MAX/COUNT/ALL 正确。
func TestSearchESearchAndSelectCapabilities(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	ids := seedMailbox(t, stores, 1, 5)
	c := loginAndSelect(t, addr)

	if !c.Caps().Has(imap.CapESearch) {
		t.Fatal("server should advertise ESEARCH")
	}
	if c.Caps().Has(imap.CapSearchRes) {
		t.Fatal("server must not advertise SEARCHRES without implementing SAVE")
	}
	sel, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		t.Fatalf("reselect: %v", err)
	}
	if slices.Contains(sel.PermanentFlags, imap.FlagWildcard) {
		t.Fatalf("PermanentFlags = %v, must not include \\* without keyword persistence", sel.PermanentFlags)
	}
	for _, flag := range []imap.Flag{imap.FlagAnswered, imap.FlagDraft, imap.FlagSeen, imap.FlagFlagged, imap.FlagDeleted} {
		if !slices.Contains(sel.PermanentFlags, flag) {
			t.Fatalf("PermanentFlags = %v, missing %v", sel.PermanentFlags, flag)
		}
	}

	data, err := c.Search(&imap.SearchCriteria{}, &imap.SearchOptions{
		ReturnMin:   true,
		ReturnMax:   true,
		ReturnCount: true,
		ReturnAll:   true,
	}).Wait()
	if err != nil {
		t.Fatalf("ESEARCH seq: %v", err)
	}
	if data.Count != 5 || data.Min != 1 || data.Max != 5 {
		t.Fatalf("ESEARCH seq = count:%d min:%d max:%d, want 5/1/5", data.Count, data.Min, data.Max)
	}
	seqSet, ok := data.All.(imap.SeqSet)
	if !ok {
		t.Fatalf("ESEARCH seq All = %T, want SeqSet", data.All)
	}
	if nums, _ := seqSet.Nums(); !slices.Equal(nums, []uint32{1, 2, 3, 4, 5}) {
		t.Fatalf("ESEARCH seq All nums = %v", nums)
	}

	uidData, err := c.UIDSearch(&imap.SearchCriteria{
		UID: uidSets(imap.UID(ids[1]), imap.UID(ids[3])),
	}, &imap.SearchOptions{
		ReturnMin:   true,
		ReturnMax:   true,
		ReturnCount: true,
		ReturnAll:   true,
	}).Wait()
	if err != nil {
		t.Fatalf("ESEARCH uid: %v", err)
	}
	wantMin, wantMax := uint32(ids[1]), uint32(ids[3])
	if uidData.Count != 3 || uidData.Min != wantMin || uidData.Max != wantMax {
		t.Fatalf("ESEARCH uid = count:%d min:%d max:%d, want 3/%d/%d",
			uidData.Count, uidData.Min, uidData.Max, wantMin, wantMax)
	}
	uidSet, ok := uidData.All.(imap.UIDSet)
	if !ok {
		t.Fatalf("ESEARCH uid All = %T, want UIDSet", uidData.All)
	}
	uids, _ := uidSet.Nums()
	wantUIDs := []imap.UID{imap.UID(ids[1]), imap.UID(ids[2]), imap.UID(ids[3])}
	if !slices.Equal(uids, wantUIDs) {
		t.Fatalf("ESEARCH uid All = %v, want %v", uids, wantUIDs)
	}
}

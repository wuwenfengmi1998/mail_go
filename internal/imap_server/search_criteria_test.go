package imap_server

import (
	"slices"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// 回归测试：SEARCH 必须应用 UID / 序号范围条件。
//
// 移动端增量同步依赖 "UID SEARCH UID <last+1>:*" 只返回新邮件；
// 此前 matchesCriteria 完全没有处理 criteria.UID / criteria.SeqNum，
// 任何范围查询都会返回整个邮箱（例如对最新 UID 989:* 返回全部 567 封），
// 与客户端的水位/缓存逻辑冲突。
func TestSearchUIDAndSeqCriteria(t *testing.T) {
	stores, addr := startIntegrationServer(t)
	ids := seedMailbox(t, stores, 1, 5)
	c := loginAndSelect(t, addr)

	// UID 区间：只返回区间内的邮件。
	uidRange := &imap.SearchCriteria{UID: uidSets(imap.UID(ids[1]), imap.UID(ids[3]))}
	if got, want := searchUIDs(t, c, uidRange), []uint32{uint32(ids[1]), uint32(ids[2]), uint32(ids[3])}; !slices.Equal(got, want) {
		t.Fatalf("UID 区间搜索结果 = %v, want %v", got, want)
	}

	// "UID <max+1>:*"（下限超出邮箱最大 UID）：必须为空集，而不是全部。
	beyond := &imap.SearchCriteria{UID: uidSets(imap.UID(ids[4]+100), 0)}
	if got := searchUIDs(t, c, beyond); len(got) != 0 {
		t.Fatalf("UID <max+1>:* 结果 = %v, want 空集", got)
	}

	// "UID 1:*"：全部邮件。
	wantAll := make([]uint32, 0, len(ids))
	for _, id := range ids {
		wantAll = append(wantAll, uint32(id))
	}
	slices.Sort(wantAll)
	if got := searchUIDs(t, c, &imap.SearchCriteria{UID: uidSets(1, 0)}); !slices.Equal(got, wantAll) {
		t.Fatalf("UID 1:* 结果 = %v, want %v", got, wantAll)
	}

	// 序号范围 2:3 与 4:*。
	if got, want := searchSeqs(t, c, &imap.SearchCriteria{SeqNum: seqSets(2, 3)}), []uint32{2, 3}; !slices.Equal(got, want) {
		t.Fatalf("序号 2:3 结果 = %v, want %v", got, want)
	}
	if got, want := searchSeqs(t, c, &imap.SearchCriteria{SeqNum: seqSets(4, 0)}), []uint32{4, 5}; !slices.Equal(got, want) {
		t.Fatalf("序号 4:* 结果 = %v, want %v", got, want)
	}

	// UID 条件与 UNSEEN 组合（两条件 AND）。
	if _, err := c.Store(imap.UIDSetNum(imap.UID(ids[2])), &imap.StoreFlags{
		Op:    imap.StoreFlagsAdd,
		Flags: []imap.Flag{imap.FlagSeen},
	}, nil).Collect(); err != nil {
		t.Fatalf("store seen: %v", err)
	}
	combined := &imap.SearchCriteria{
		UID:     uidSets(imap.UID(ids[1]), imap.UID(ids[3])),
		NotFlag: []imap.Flag{imap.FlagSeen},
	}
	if got, want := searchUIDs(t, c, combined), []uint32{uint32(ids[1]), uint32(ids[3])}; !slices.Equal(got, want) {
		t.Fatalf("UID+UNSEEN 结果 = %v, want %v", got, want)
	}
}

// uidSets 构造 IMAP UID 范围（stop=0 表示 "*"）。
func uidSets(start, stop imap.UID) []imap.UIDSet {
	return []imap.UIDSet{{imap.UIDRange{Start: start, Stop: stop}}}
}

// seqSets 构造 IMAP 序号范围（stop=0 表示 "*"）。
func seqSets(start, stop uint32) []imap.SeqSet {
	return []imap.SeqSet{{imap.SeqRange{Start: start, Stop: stop}}}
}

func searchUIDs(t *testing.T, c *imapclient.Client, criteria *imap.SearchCriteria) []uint32 {
	t.Helper()
	data, err := c.UIDSearch(criteria, nil).Wait()
	if err != nil {
		t.Fatalf("uid search: %v", err)
	}
	set, ok := data.All.(imap.UIDSet)
	if !ok {
		t.Fatalf("UID SEARCH 结果类型 = %T, want imap.UIDSet", data.All)
	}
	nums, _ := set.Nums()
	out := make([]uint32, 0, len(nums))
	for _, uid := range nums {
		out = append(out, uint32(uid))
	}
	slices.Sort(out)
	return out
}

func searchSeqs(t *testing.T, c *imapclient.Client, criteria *imap.SearchCriteria) []uint32 {
	t.Helper()
	data, err := c.Search(criteria, nil).Wait()
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	set, ok := data.All.(imap.SeqSet)
	if !ok {
		t.Fatalf("SEARCH 序号结果类型 = %T, want imap.SeqSet", data.All)
	}
	nums, _ := set.Nums()
	slices.Sort(nums)
	return nums
}

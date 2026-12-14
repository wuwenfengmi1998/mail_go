package imap_server

// IMAP SEARCH 适配层：只负责把 RFC 搜索条件翻译为共享 mailsearch 表达式、
// 加载当前文件夹消息并组装 UID/序号结果集与 ESEARCH 统计。真正的字段
// 提取与匹配逻辑位于 internal/mailsearch，与 Web 搜索共用。

import (
	"mail_go/internal/mailsearch"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
)

// Search 按条件返回匹配消息的序号/UID 集合。
func (s *imapSession) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	if options != nil && options.ReturnSave {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Text: "SEARCHRES is not supported"}
	}
	if criteria == nil {
		criteria = &imap.SearchCriteria{}
	}
	if criteriaUsesSearchRes(criteria) {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Text: "SEARCHRES is not supported"}
	}

	userID := s.currentUserID()
	msgs, err := s.srv.stores.Mails.ListAllByUserAndFolder(userID, s.currentMailbox())
	if err != nil {
		return nil, err
	}

	maxSeq := uint32(len(msgs))
	var maxUID uint32
	for i := range msgs {
		if uint32(msgs[i].ID) > maxUID {
			maxUID = uint32(msgs[i].ID)
		}
	}

	expr := translateSearchCriteria(criteria)
	data := &imap.SearchData{}
	var seqSet imap.SeqSet
	var uidSet imap.UIDSet
	for i := range msgs {
		msg := &msgs[i]
		seq := uint32(i + 1)
		uid := imap.UID(msg.ID)
		rawSize := int64(len(msg.RawData))
		if msg.RawData == "" {
			rawSize = int64(len(buildRawMessage(msg)))
		}
		cand := mailsearch.NewCandidate(msg, mailsearch.CandidateOptions{
			RawSize:      rawSize,
			RawSizeKnown: true,
		})
		cand.Seq = seq
		cand.UID = uint32(uid)
		cand.MaxSeq = maxSeq
		cand.MaxUID = maxUID
		if !expr.Match(cand) {
			continue
		}
		var num uint32
		if kind == imapserver.NumKindSeq {
			seqSet.AddNum(seq)
			num = seq
		} else {
			uidSet.AddNum(uid)
			num = uint32(uid)
		}
		data.Count++
		if data.Min == 0 || num < data.Min {
			data.Min = num
		}
		if num > data.Max {
			data.Max = num
		}
	}
	if kind == imapserver.NumKindSeq {
		data.All = seqSet
	} else {
		data.All = uidSet
	}
	return data, nil
}

// translateSearchCriteria 把 go-imap 的搜索条件递归翻译为共享表达式。
func translateSearchCriteria(criteria *imap.SearchCriteria) mailsearch.Expr {
	if criteria == nil {
		return mailsearch.And()
	}
	var conds []mailsearch.Expr

	for _, set := range criteria.UID {
		ranges := make([]mailsearch.NumRange, 0, len(set))
		for _, r := range set {
			ranges = append(ranges, mailsearch.NumRange{Start: uint32(r.Start), Stop: uint32(r.Stop)})
		}
		conds = append(conds, mailsearch.UIDSet(ranges))
	}
	for _, set := range criteria.SeqNum {
		ranges := make([]mailsearch.NumRange, 0, len(set))
		for _, r := range set {
			ranges = append(ranges, mailsearch.NumRange{Start: r.Start, Stop: r.Stop})
		}
		conds = append(conds, mailsearch.SeqSet(ranges))
	}

	if !criteria.Since.IsZero() || !criteria.Before.IsZero() {
		conds = append(conds, mailsearch.Date(false, criteria.Since, criteria.Before))
	}
	if !criteria.SentSince.IsZero() || !criteria.SentBefore.IsZero() {
		conds = append(conds, mailsearch.Date(true, criteria.SentSince, criteria.SentBefore))
	}

	for _, flag := range criteria.Flag {
		conds = append(conds, mailsearch.Flag(string(flag)))
	}
	for _, flag := range criteria.NotFlag {
		conds = append(conds, mailsearch.Not(mailsearch.Flag(string(flag))))
	}

	for _, field := range criteria.Header {
		conds = append(conds, mailsearch.Header(field.Key, field.Value))
	}

	if criteria.Larger > 0 || criteria.Smaller > 0 {
		conds = append(conds, mailsearch.Size(criteria.Larger, criteria.Smaller))
	}

	for _, text := range criteria.Body {
		conds = append(conds, mailsearch.Term(mailsearch.FieldBody, text))
	}
	for _, text := range criteria.Text {
		conds = append(conds, mailsearch.Term(mailsearch.FieldText, text))
	}

	for i := range criteria.Not {
		conds = append(conds, mailsearch.Not(translateSearchCriteria(&criteria.Not[i])))
	}
	for i := range criteria.Or {
		conds = append(conds, mailsearch.Or(
			translateSearchCriteria(&criteria.Or[i][0]),
			translateSearchCriteria(&criteria.Or[i][1]),
		))
	}

	return mailsearch.And(conds...)
}

// criteriaUsesSearchRes 递归检查是否使用了 SEARCHRES 的 `$` 结果引用。
func criteriaUsesSearchRes(criteria *imap.SearchCriteria) bool {
	if criteria == nil {
		return false
	}
	for _, set := range criteria.UID {
		if imap.IsSearchRes(set) {
			return true
		}
	}
	for i := range criteria.Not {
		if criteriaUsesSearchRes(&criteria.Not[i]) {
			return true
		}
	}
	for i := range criteria.Or {
		if criteriaUsesSearchRes(&criteria.Or[i][0]) || criteriaUsesSearchRes(&criteria.Or[i][1]) {
			return true
		}
	}
	return false
}

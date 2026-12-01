package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"tellurion-risk/internal/rule"
)

// 本文件是 V-31 复核面（I-V31.P6 / E-V31-4）的传输层：
//
//	POST /api/risk/blacklist/{symbol}/appeals                    提交申诉（理由必填）
//	POST /api/risk/blacklist/{symbol}/appeals/{seq}/approve      审批申诉（四眼：审批人 ≠ 申诉人）
//	POST /api/risk/blacklist/{symbol}/removals                   移除（理由必填 + 已批准申诉）
//	GET  /api/risk/blacklist/{symbol}/reviews                    复核历史（append-only）
//
// 身份一律取自鉴权 claims（actorOf），不由请求体自报；「无审批移除」由领域层拒（409），
// 这里不做二次放行。

type appealBody struct {
	Reason string `json:"reason"`
}

type removalBody struct {
	Reason      string `json:"reason"`
	ApprovalSeq int64  `json:"approval_seq"`
}

type reviewsBody struct {
	Symbol  string                     `json:"symbol"`
	Reviews []rule.BlacklistReviewView `json:"reviews"`
	Count   int                        `json:"count"`
}

func (s *Server) submitAppeal(w http.ResponseWriter, r *http.Request) {
	var body appealBody
	if err := decodeBody(w, r, &body); err != nil {
		writeInvalidParams(w, err)
		return
	}
	rec, err := s.blacklist.SubmitAppeal(r.Context(), rule.AppealRequest{
		Symbol: r.PathValue("symbol"),
		Reason: body.Reason,
		Actor:  actorOf(r),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) approveAppeal(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if err := decodeBody(w, r, &body); err != nil {
		writeInvalidParams(w, err)
		return
	}
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil || seq <= 0 {
		writeInvalidParams(w, errors.New("appeal seq must be a positive integer"))
		return
	}
	rec, err := s.blacklist.ApproveAppeal(r.Context(), rule.ApproveAppealRequest{
		Symbol: r.PathValue("symbol"),
		Seq:    seq,
		Actor:  actorOf(r),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) removeBlacklistEntry(w http.ResponseWriter, r *http.Request) {
	var body removalBody
	if err := decodeBody(w, r, &body); err != nil {
		writeInvalidParams(w, err)
		return
	}
	rec, err := s.blacklist.Remove(r.Context(), rule.RemovalRequest{
		Symbol:      r.PathValue("symbol"),
		Reason:      body.Reason,
		ApprovalSeq: body.ApprovalSeq,
		Actor:       actorOf(r),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) listBlacklistReviews(w http.ResponseWriter, r *http.Request) {
	symbol := r.PathValue("symbol")
	// 复核面今天只寻址默认名单：URL 里没有名单维度，命中哪份名单由领域常量钉死
	// （多名单复核随 I-V31.P3/P5 扩 URL 时再从这里拆出）。
	reviews, err := s.blacklist.History(r.Context(), rule.DefaultBlacklistListID, symbol)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reviewsBody{Symbol: symbol, Reviews: reviews, Count: len(reviews)})
}

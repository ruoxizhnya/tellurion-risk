package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tellurion-risk/internal/rule"
)

// TestBlacklistReview 是 E-V31-4（I-V31.P6）的判据：复核面必须做到
// 「申诉/移除须理由 + 审批 + 历史」——
//
//   - 缺理由：400，且不落库；
//   - 未审批就移除：409，且条目仍是 active、历史不多一条；
//   - 自批（审批人 = 申诉人）：409；
//   - 移除成功后条目 removed，申诉与移除两条历史都在（append-only）；
//   - 同一审批只能消费一次。
func TestBlacklistReview(t *testing.T) {
	h := newBlacklistHarness(t)
	const symbol = "600000.SH"

	// 名单条目由盘前扫描 / 事件源写入（本切片走领域入口）。
	now := blacklistHTTPNow()
	if _, err := h.svc.UpsertEntry(context.Background(), rule.DefaultBlacklistListID, rule.BlacklistEntry{
		Symbol:        symbol,
		Reason:        "立案调查（公告 2026-11-29）",
		Source:        "sse.announcement",
		AnnounceTime:  now.Add(-48 * time.Hour),
		EffectiveFrom: now.Add(-24 * time.Hour),
		ExpiresAt:     now.Add(30 * 24 * time.Hour),
		Severity:      "veto",
		Status:        rule.BlacklistStatusActive,
	}); err != nil {
		t.Fatalf("seed entry: %v", err)
	}

	// 1. 缺理由的申诉：拒收，且历史为空。
	resp, body := h.doAs("alice", http.MethodPost, "/api/risk/blacklist/"+symbol+"/appeals", `{"reason":"  "}`)
	wantCode(t, resp.StatusCode, body, http.StatusBadRequest, "invalid_params")
	if got := h.history(t, symbol); got.Count != 0 {
		t.Fatalf("rejected appeal must not be stored, history=%s", got.Raw)
	}

	// 2. 正常申诉。
	resp, body = h.doAs("alice", http.MethodPost, "/api/risk/blacklist/"+symbol+"/appeals",
		`{"reason":"公告主体与本公司无关"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("appeal: %d %s", resp.StatusCode, body)
	}
	appeal := decode[reviewWire](t, body)
	if appeal.Kind != rule.ReviewKindAppeal || appeal.Status != rule.ReviewStatusPending ||
		appeal.Seq == 0 || appeal.Actor != "alice" {
		t.Fatalf("appeal body: %s", body)
	}

	// 3. 未审批直接移除：409，条目仍 active，历史里只有申诉。
	resp, body = h.doAs("carol", http.MethodPost, "/api/risk/blacklist/"+symbol+"/removals",
		`{"reason":"复核后撤销","approval_seq":`+itoa(appeal.Seq)+`}`)
	wantCode(t, resp.StatusCode, body, http.StatusConflict, "blacklist_review_conflict")
	if got := h.history(t, symbol); got.Count != 1 {
		t.Fatalf("rejected removal must not be recorded: %s", got.Raw)
	}
	if entry := h.entry(t, symbol); entry.Status != rule.BlacklistStatusActive {
		t.Fatalf("entry must stay active, got %q", entry.Status)
	}

	// 4. 自批：409。
	resp, body = h.doAs("alice", http.MethodPost,
		"/api/risk/blacklist/"+symbol+"/appeals/"+itoa(appeal.Seq)+"/approve", `{}`)
	wantCode(t, resp.StatusCode, body, http.StatusConflict, "blacklist_review_conflict")

	// 5. 他人审批：approved。
	resp, body = h.doAs("carol", http.MethodPost,
		"/api/risk/blacklist/"+symbol+"/appeals/"+itoa(appeal.Seq)+"/approve", `{}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve: %d %s", resp.StatusCode, body)
	}
	approved := decode[reviewWire](t, body)
	if approved.Status != rule.ReviewStatusApproved || approved.DecidedBy != "carol" {
		t.Fatalf("approved body: %s", body)
	}

	// 6. 移除缺理由：即使审批齐备也 400，且不落库。
	resp, body = h.doAs("carol", http.MethodPost, "/api/risk/blacklist/"+symbol+"/removals",
		`{"reason":"","approval_seq":`+itoa(appeal.Seq)+`}`)
	wantCode(t, resp.StatusCode, body, http.StatusBadRequest, "invalid_params")
	if got := h.history(t, symbol); got.Count != 1 {
		t.Fatalf("reasonless removal must not be recorded: %s", got.Raw)
	}

	// 7. 带理由 + 已批准审批的移除：200 applied，条目 removed。
	resp, body = h.doAs("carol", http.MethodPost, "/api/risk/blacklist/"+symbol+"/removals",
		`{"reason":"复核成立：公告主体非本公司","approval_seq":`+itoa(appeal.Seq)+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove: %d %s", resp.StatusCode, body)
	}
	removal := decode[reviewWire](t, body)
	if removal.Kind != rule.ReviewKindRemoval || removal.Status != rule.ReviewStatusApplied ||
		removal.ApprovalSeq != appeal.Seq || removal.Seq <= appeal.Seq {
		t.Fatalf("removal body: %s", body)
	}
	if entry := h.entry(t, symbol); entry.Status != rule.BlacklistStatusRemoved {
		t.Fatalf("entry must be removed, got %q", entry.Status)
	}

	// 8. 历史 append-only：申诉（已批准）+ 移除，按 seq 升序。
	hist := h.history(t, symbol)
	if hist.Count != 2 || len(hist.Reviews) != 2 {
		t.Fatalf("history: %s", hist.Raw)
	}
	if hist.Reviews[0].Kind != rule.ReviewKindAppeal ||
		hist.Reviews[0].Status != rule.ReviewStatusApproved ||
		hist.Reviews[1].Kind != rule.ReviewKindRemoval ||
		hist.Reviews[1].Status != rule.ReviewStatusApplied {
		t.Fatalf("history order/content: %s", hist.Raw)
	}

	// 9. 同一审批不能消费第二次。
	resp, body = h.doAs("dave", http.MethodPost, "/api/risk/blacklist/"+symbol+"/removals",
		`{"reason":"再次撤销","approval_seq":`+itoa(appeal.Seq)+`}`)
	wantCode(t, resp.StatusCode, body, http.StatusConflict, "blacklist_review_conflict")

	// 10. 未知条目的申诉：404。
	resp, body = h.doAs("alice", http.MethodPost, "/api/risk/blacklist/000001.SZ/appeals", `{"reason":"误杀"}`)
	wantCode(t, resp.StatusCode, body, http.StatusNotFound, "blacklist_entry_not_found")

	// 11. 严格解码 / 路径参数校验：未知字段与非法 seq 都 400，不落库。
	resp, body = h.doAs("alice", http.MethodPost, "/api/risk/blacklist/"+symbol+"/appeals",
		`{"reason":"误杀","actor":"mallory"}`)
	wantCode(t, resp.StatusCode, body, http.StatusBadRequest, "invalid_params")
	resp, body = h.doAs("carol", http.MethodPost,
		"/api/risk/blacklist/"+symbol+"/appeals/abc/approve", `{}`)
	wantCode(t, resp.StatusCode, body, http.StatusBadRequest, "invalid_params")
	resp, body = h.doAs("carol", http.MethodPost, "/api/risk/blacklist/"+symbol+"/removals",
		`{"reason":"撤销","approval_seq":"1"}`)
	wantCode(t, resp.StatusCode, body, http.StatusBadRequest, "invalid_params")

	// 12. 没有复核记录的标的：200 + 空列表（空集不是 404，历史本来就可以为空）。
	resp, body = h.doAs("viewer", http.MethodGet, "/api/risk/blacklist/000001.SZ/reviews", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("empty history: %d %s", resp.StatusCode, body)
	}
	if got := decode[reviewsWire](t, body); got.Count != 0 || got.Reviews == nil {
		t.Fatalf("empty history must encode as []: %s", body)
	}
}

func blacklistHTTPNow() time.Time {
	return time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
}

type reviewWire struct {
	Seq         int64  `json:"seq"`
	Symbol      string `json:"symbol"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	ApprovalSeq int64  `json:"approval_seq,omitempty"`
	Actor       string `json:"actor,omitempty"`
	DecidedBy   string `json:"decided_by,omitempty"`
	Error       string `json:"error"`
	Code        string `json:"code"`
}

type reviewsWire struct {
	Symbol  string       `json:"symbol"`
	Reviews []reviewWire `json:"reviews"`
	Count   int          `json:"count"`
	Raw     string       `json:"-"`
}

// blacklistHarness 不走 allowAll：四眼原则需要「谁在调用」可区分，
// 因此按请求头 X-Actor 注入身份（缺省退 open-access）。
type blacklistHarness struct {
	srv *Server
	svc *rule.BlacklistService
}

type actorHeaderAuthorizer struct{}

func (actorHeaderAuthorizer) Authorize(r *http.Request) (Principal, error) {
	return Principal{Username: r.Header.Get("X-Actor"), Role: "admin"}, nil
}

func newBlacklistHarness(t *testing.T) *blacklistHarness {
	t.Helper()
	rules, err := rule.New(rule.Options{Store: rule.NewMemory(), Now: blacklistHTTPNow})
	if err != nil {
		t.Fatalf("rule.New: %v", err)
	}
	svc, err := rule.NewBlacklistService(rule.BlacklistOptions{
		Store: rule.NewMemoryBlacklistStore(),
		Now:   blacklistHTTPNow,
	})
	if err != nil {
		t.Fatalf("rule.NewBlacklistService: %v", err)
	}
	srv := New(rules, WithBlacklist(svc), WithAuthorizer(actorHeaderAuthorizer{}))
	return &blacklistHarness{srv: srv, svc: svc}
}

func (h *blacklistHarness) doAs(actor, method, path, body string) (*http.Response, string) {
	var rdr *bytes.Reader
	if body == "" {
		rdr = bytes.NewReader(nil)
	} else {
		rdr = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	if actor != "" {
		req.Header.Set("X-Actor", actor)
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return rec.Result(), rec.Body.String()
}

func (h *blacklistHarness) history(t *testing.T, symbol string) reviewsWire {
	t.Helper()
	resp, body := h.doAs("viewer", http.MethodGet, "/api/risk/blacklist/"+symbol+"/reviews", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("history: %d %s", resp.StatusCode, body)
	}
	out := decode[reviewsWire](t, body)
	out.Raw = body
	return out
}

func (h *blacklistHarness) entry(t *testing.T, symbol string) rule.BlacklistEntry {
	t.Helper()
	entry, err := h.svc.Entry(context.Background(), rule.DefaultBlacklistListID, symbol)
	if err != nil {
		t.Fatalf("Entry(%s): %v", symbol, err)
	}
	return entry
}

func itoa(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

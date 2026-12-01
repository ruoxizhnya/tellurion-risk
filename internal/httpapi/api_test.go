package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tellurion-risk/internal/breaker"
	"tellurion-risk/internal/event"
	"tellurion-risk/internal/rule"
)

type harness struct {
	srv    *Server
	client *http.Client
}

func newHarness(t *testing.T) *harness {
	return newHarnessWithAuthorizer(t, authFunc(allowAll))
}

func newHarnessWithAuthorizer(t *testing.T, authorizer Authorizer) *harness {
	t.Helper()
	svc, err := rule.New(rule.Options{
		Store: rule.NewMemory(),
		Now:   func() time.Time { return time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("rule.New: %v", err)
	}
	events, err := event.New(event.Options{
		Store: event.NewMemory(),
		Now:   func() time.Time { return time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("event.New: %v", err)
	}
	breakers, err := breaker.New(breaker.Options{
		Store: breaker.NewMemory(),
		Now:   func() time.Time { return time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("breaker.New: %v", err)
	}
	// 全量装配：黑名单复核面也开，路由表才是完整面（TestRouteTableEqualsPolicyTable 对拍）。
	blacklist, err := rule.NewBlacklistService(rule.BlacklistOptions{
		Store: rule.NewMemoryBlacklistStore(),
		Now:   func() time.Time { return time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("rule.NewBlacklistService: %v", err)
	}
	srv := New(svc, WithEvents(events), WithBreakers(breakers), WithBlacklist(blacklist), WithAuthorizer(authorizer))
	return &harness{srv: srv, client: &http.Client{}}
}

func (h *harness) doAuth(t *testing.T, method, path, body, token string) (*http.Response, string) {
	t.Helper()
	var rdr *bytes.Reader
	if body == "" {
		rdr = bytes.NewReader(nil)
	} else {
		rdr = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return rec.Result(), rec.Body.String()
}

func (h *harness) do(t *testing.T, method, path, body string) (*http.Response, string) {
	t.Helper()
	var rdr *bytes.Reader
	if body == "" {
		rdr = bytes.NewReader(nil)
	} else {
		rdr = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, req)
	return rec.Result(), rec.Body.String()
}

type wire struct {
	RuleID      string `json:"rule_id"`
	Revision    int    `json:"revision"`
	Status      string `json:"status"`
	VersionHash string `json:"version_hash"`
	Error       string `json:"error"`
	Code        string `json:"code"`
}

type listWire struct {
	Rules []wire `json:"rules"`
	Count int    `json:"count"`
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return out
}

func wantCode(t *testing.T, status int, body string, wantStatus int, wantCodeName string) {
	t.Helper()
	if status != wantStatus {
		t.Fatalf("status = %d, want %d (body %s)", status, wantStatus, body)
	}
	got := decode[wire](t, body)
	if got.Code != wantCodeName {
		t.Fatalf("code = %q, want %q (body %s)", got.Code, wantCodeName, body)
	}
	if got.Error == "" {
		t.Fatalf("error message must not be empty (body %s)", body)
	}
}

// 词典合法夹具（QT-74）：键名与 docs/db-schema.md §7 同字，权重一律小数。
const (
	stopLossParamsA = `{"atr_period":14,"base_multiplier":2.5,"bear_multiplier":3.5,"bull_multiplier":2.0,"sideways_multiplier":2.5}`
	stopLossParamsB = `{"atr_period":14,"base_multiplier":3.0,"bear_multiplier":3.5,"bull_multiplier":2.0,"sideways_multiplier":2.5}`
	stopLossParamsC = `{"atr_period":21,"base_multiplier":2.5,"bear_multiplier":3.5,"bull_multiplier":2.0,"sideways_multiplier":2.5}`
	regimeParams    = `{"fast_ma_period":10,"slow_ma_period":20,"vol_lookback":60}`
)

const createBody = `{"rule_id":"r-sl","scope":"strategy","type":"stop_loss","params":` + stopLossParamsA + `,"description":"d"}`

func TestAPI_RuleLifecycle(t *testing.T) {
	h := newHarness(t)

	resp, body := h.do(t, http.MethodPost, "/api/risk/rules", createBody)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: status %d body %s", resp.StatusCode, body)
	}
	created := decode[wire](t, body)
	if created.RuleID != "r-sl" || created.Revision != 1 || created.Status != "draft" || len(created.VersionHash) != 64 {
		t.Fatalf("create body: %+v", created)
	}

	// 同内容重放 = 200 + 同一 hash。
	resp, body = h.do(t, http.MethodPost, "/api/risk/rules", createBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replay: status %d body %s", resp.StatusCode, body)
	}
	replayed := decode[wire](t, body)
	if replayed.VersionHash != created.VersionHash || replayed.Revision != 1 {
		t.Fatalf("replay must be identical: %+v vs %+v", replayed, created)
	}

	// 列表：head revision 摘要。
	resp, body = h.do(t, http.MethodGet, "/api/risk/rules", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: status %d body %s", resp.StatusCode, body)
	}
	list := decode[listWire](t, body)
	if list.Count != 1 || len(list.Rules) != 1 || list.Rules[0].VersionHash != created.VersionHash {
		t.Fatalf("list body: %+v", list)
	}

	// 改规则 → revision 2 draft。
	resp, body = h.do(t, http.MethodPut, "/api/risk/rules/r-sl", `{"base_revision":1,"params":`+stopLossParamsB+`}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update: status %d body %s", resp.StatusCode, body)
	}
	updated := decode[wire](t, body)
	if updated.Revision != 2 || updated.Status != "draft" || updated.VersionHash == created.VersionHash {
		t.Fatalf("update body: %+v", updated)
	}

	// 审批激活。
	resp, body = h.do(t, http.MethodPost, "/api/risk/rules/r-sl/approve", `{"revision":2}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve: status %d body %s", resp.StatusCode, body)
	}
	approved := decode[wire](t, body)
	if approved.Revision != 2 || approved.Status != "active" || approved.VersionHash != updated.VersionHash {
		t.Fatalf("approve body: %+v", approved)
	}

	// 审批重放幂等。
	resp, body = h.do(t, http.MethodPost, "/api/risk/rules/r-sl/approve", `{"revision":2}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve replay: status %d body %s", resp.StatusCode, body)
	}
	if decode[wire](t, body).VersionHash != approved.VersionHash {
		t.Fatalf("approve replay must keep hash: %s", body)
	}

	// active=true 命中；scope 过滤命中。
	resp, body = h.do(t, http.MethodGet, "/api/risk/rules?active=true&scope=strategy", "")
	if resp.StatusCode != http.StatusOK || decode[listWire](t, body).Count != 1 {
		t.Fatalf("active list: status %d body %s", resp.StatusCode, body)
	}
	resp, body = h.do(t, http.MethodGet, "/api/risk/rules?scope=global", "")
	if resp.StatusCode != http.StatusOK || decode[listWire](t, body).Count != 0 {
		t.Fatalf("scope list must drop others: status %d body %s", resp.StatusCode, body)
	}
}

func TestAPI_EmptyListIsArrayNotNull(t *testing.T) {
	h := newHarness(t)
	resp, body := h.do(t, http.MethodGet, "/api/risk/rules", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if !bytes.Contains([]byte(body), []byte(`"rules":[]`)) {
		t.Fatalf("empty list must encode as [], got %s", body)
	}
	if decode[listWire](t, body).Count != 0 {
		t.Fatalf("count must be 0: %s", body)
	}
}

func TestAPI_WireCodes(t *testing.T) {
	setup := func(t *testing.T) *harness {
		h := newHarness(t)
		if resp, body := h.do(t, http.MethodPost, "/api/risk/rules", createBody); resp.StatusCode != http.StatusCreated {
			t.Fatalf("setup create: %d %s", resp.StatusCode, body)
		}
		// 让 r-sl 有一个已激活的 v1 与一个 draft v2（用于废弃后审批的用例）。
		if resp, body := h.do(t, http.MethodPost, "/api/risk/rules/r-sl/approve", `{"revision":1}`); resp.StatusCode != http.StatusOK {
			t.Fatalf("setup approve: %d %s", resp.StatusCode, body)
		}
		if resp, body := h.do(t, http.MethodPut, "/api/risk/rules/r-sl", `{"base_revision":1,"params":`+stopLossParamsC+`}`); resp.StatusCode != http.StatusOK {
			t.Fatalf("setup update: %d %s", resp.StatusCode, body)
		}
		if resp, body := h.do(t, http.MethodPost, "/api/risk/rules/r-sl/approve", `{"revision":2}`); resp.StatusCode != http.StatusOK {
			t.Fatalf("setup approve v2: %d %s", resp.StatusCode, body)
		}
		return h
	}

	cases := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"unknown type", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"global","type":"magic","params":{}}`, 400, "invalid_rule_type"},
		{"unknown scope", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"planet","type":"regime","params":{}}`, 400, "invalid_params"},
		{"params missing", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"global","type":"regime"}`, 400, "invalid_params"},
		{"params not object", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"global","type":"regime","params":[1]}`, 400, "invalid_params"},
		{"unknown field", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"global","type":"regime","params":{},"oops":1}`, 400, "invalid_params"},
		{"trailing object", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"global","type":"regime","params":{}}{"a":1}`, 400, "invalid_params"},
		{"empty body", http.MethodPost, "/api/risk/rules", "", 400, "invalid_params"},
		{"same id different content", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"r-sl","scope":"strategy","type":"stop_loss","params":` + stopLossParamsB + `}`, 409, "idempotency_conflict"},
		{"unknown param key", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"global","type":"stop_loss","params":{"max_pct":10}}`, 400, "invalid_params"},
		{"param out of domain", http.MethodPost, "/api/risk/rules",
			`{"rule_id":"x","scope":"global","type":"position_sizing","params":{"annualization_factor":16.0,"lookback_days":20,"max_position_weight":10,"min_position_weight":0.01,"target_volatility":0.15}}`, 400, "invalid_params"},
		{"update unknown rule", http.MethodPut, "/api/risk/rules/nope",
			`{"base_revision":1,"params":` + stopLossParamsA + `}`, 404, "rule_not_found"},
		{"update stale base", http.MethodPut, "/api/risk/rules/r-sl",
			`{"base_revision":1,"params":` + stopLossParamsB + `}`, 409, "revision_conflict"},
		{"update body id mismatch", http.MethodPut, "/api/risk/rules/r-sl",
			`{"rule_id":"other","base_revision":2,"params":` + stopLossParamsB + `}`, 400, "invalid_params"},
		{"approve unknown rule", http.MethodPost, "/api/risk/rules/nope/approve", `{"revision":1}`, 404, "rule_not_found"},
		{"approve unknown revision", http.MethodPost, "/api/risk/rules/r-sl/approve", `{"revision":99}`, 404, "revision_not_found"},
		{"approve deprecated", http.MethodPost, "/api/risk/rules/r-sl/approve", `{"revision":1}`, 409, "revision_not_draft"},
		{"approve body id mismatch", http.MethodPost, "/api/risk/rules/r-sl/approve",
			`{"rule_id":"other","revision":2}`, 400, "invalid_params"},
		{"bad active flag", http.MethodGet, "/api/risk/rules?active=maybe", "", 400, "invalid_params"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := setup(t)
			resp, body := h.do(t, tc.method, tc.path, tc.body)
			wantCode(t, resp.StatusCode, body, tc.wantStatus, tc.wantCode)
		})
	}
}

func TestAPI_RejectsUnsupportedMethod(t *testing.T) {
	h := newHarness(t)
	resp, _ := h.do(t, http.MethodDelete, "/api/risk/rules", "")
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /api/risk/rules = %d, want 405", resp.StatusCode)
	}
}

func TestAPI_ApproveAndListAcrossRules(t *testing.T) {
	h := newHarness(t)
	other := `{"rule_id":"r-regime","scope":"global","type":"regime","params":` + regimeParams + `}`
	if resp, body := h.do(t, http.MethodPost, "/api/risk/rules", other); resp.StatusCode != http.StatusCreated {
		t.Fatalf("create other: %d %s", resp.StatusCode, body)
	}
	if resp, body := h.do(t, http.MethodPost, "/api/risk/rules", createBody); resp.StatusCode != http.StatusCreated {
		t.Fatalf("create base: %d %s", resp.StatusCode, body)
	}

	resp, body := h.do(t, http.MethodGet, "/api/risk/rules?active=false", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	list := decode[listWire](t, body)
	if list.Count != 2 || list.Rules[0].RuleID != "r-regime" || list.Rules[1].RuleID != "r-sl" {
		t.Fatalf("list must be stable and sorted: %+v", list)
	}
}

// TestAPI_WiresFamilyGates 两处闸门必须出现在 HTTP 线上（不是只在 Service 里躺着）：
// 未来 as_of 与未校准阈值集都要以 400 invalid_params 返回可读原因，且被拒后不留状态。
func TestAPI_WiresFamilyGates(t *testing.T) {
	h := newHarness(t)
	const hash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	futureBody := `{"rule_id":"gov-api","scope":"global","type":"governance_blacklist","params":{` +
		`"list_id":"gov","list_version_hash":"` + hash + `","as_of":"2026-10-24T00:00:00Z","source_policy":"fail_closed"}}`
	resp, body := h.do(t, http.MethodPost, "/api/risk/rules", futureBody)
	wantCode(t, resp.StatusCode, body, http.StatusBadRequest, "invalid_params")
	if !strings.Contains(body, "as_of") {
		t.Fatalf("未来 as_of 的错误文本要点名 as_of: %s", body)
	}
	resp, body = h.do(t, http.MethodGet, "/api/risk/rules", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: status %d body %s", resp.StatusCode, body)
	}
	if list := decode[listWire](t, body); list.Count != 0 {
		t.Fatalf("被拒的写入不该留规则: %s", body)
	}

	// overnight_budget：能存（draft），approve 被启用闸门拒。
	overnightBody := `{"rule_id":"on-api","scope":"global","type":"overnight_budget","params":{` +
		`"threshold_set_version":"ts-api","exposure_cap_multiplier":0.5,"leverage_cap":1.2}}`
	if resp, body := h.do(t, http.MethodPost, "/api/risk/rules", overnightBody); resp.StatusCode != http.StatusCreated {
		t.Fatalf("create overnight: status %d body %s", resp.StatusCode, body)
	}
	resp, body = h.do(t, http.MethodPost, "/api/risk/rules/on-api/approve", `{"revision":1}`)
	wantCode(t, resp.StatusCode, body, http.StatusBadRequest, "invalid_params")
	for _, want := range []string{"ts-api", "exposure_cap_multiplier", "calibratedOvernightThresholdSets"} {
		if !strings.Contains(body, want) {
			t.Fatalf("approve 错误文本缺 %q（operator 要能照它补）: %s", want, body)
		}
	}
	resp, body = h.do(t, http.MethodGet, "/api/risk/rules", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list: status %d body %s", resp.StatusCode, body)
	}
	list := decode[listWire](t, body)
	if list.Count != 1 || list.Rules[0].Status != "draft" {
		t.Fatalf("被拒的 approve 不该改动状态: %s", body)
	}
}

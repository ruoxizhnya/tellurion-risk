package event

// V-35.P6（I-V35.P6 的 risk 侧腿）：冷静期冻结 / 解除 / 换手预算的审计事件落库。
//
// 判据入口：`go test ./internal/event -run TestCooldownAudit -v`。
//
// 这条用例要证明的不是「能存 JSON」——那是已有能力；而是**审计形状在入口就把住**：
// 冻结没有解冻时刻、解除没有理由、预算没有裁决，都必须被拒且 0 行落库。
// 否则线上会多出一批「看着像审计、读的人得自己猜」的行，比没有更糟。
//
// 本仓不引入 testify（go.mod 里没有），断言用手写小工具，保持依赖面不变。

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

const (
	auditRunID = "run-v35-p6"
	auditOrder = "ord-0001"
)

// auditRaw 拼一条最小合法事件（去重键 + ts + payload）。
func auditRaw(t *testing.T, runID, order string, seq int64, payload string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"run_id":    runID,
		"order_id":  order,
		"event_seq": seq,
		"ts":        "2026-12-01T09:30:00Z",
		"payload":   json.RawMessage(payload),
	})
	if err != nil {
		t.Fatalf("拼装事件失败: %v", err)
	}
	return raw
}

func newAuditService(t *testing.T) (*Service, *Memory) {
	t.Helper()
	mem := NewMemory()
	svc, err := New(Options{Store: mem, Now: func() time.Time {
		return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	}})
	if err != nil {
		t.Fatalf("构造 Service 失败: %v", err)
	}
	return svc, mem
}

// assertJSONSame 按语义比对两段 JSON（不允许被改写，但键序无意义）。
func assertJSONSame(t *testing.T, want, got, what string) {
	t.Helper()
	var w, g any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want 不是合法 JSON: %v", what, err)
	}
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("%s: got 不是合法 JSON: %v", what, err)
	}
	if !reflect.DeepEqual(w, g) {
		t.Fatalf("%s: 审计原文被改写\nwant: %s\ngot : %s", what, want, got)
	}
}

func TestCooldownAudit(t *testing.T) {
	ctx := context.Background()

	t.Run("三类审计事件都能落库，payload 原样保留", func(t *testing.T) {
		svc, mem := newAuditService(t)
		payloads := []string{
			`{"kind":"cooldown_freeze","key":"600000.SH","until":105,"window":5,"trigger":"consecutive_stoploss"}`,
			`{"kind":"cooldown_release","key":"600000.SH","reason":"人工复核：错杀，恢复交易"}`,
			`{"kind":"turnover_budget","as_of":"2026-12-01","budget":0.2,"used":0.18,"decision":"degrade"}`,
		}
		raws := make([]json.RawMessage, 0, len(payloads))
		for i, p := range payloads {
			raws = append(raws, auditRaw(t, auditRunID, auditOrder, int64(i), p))
		}

		res, err := svc.Ingest(ctx, raws, "audit-test")
		if err != nil {
			t.Fatalf("Ingest 失败: %v", err)
		}
		if len(res.Failed) != 0 {
			t.Fatalf("合法审计事件不该失败: %+v", res.Failed)
		}
		if res.Accepted != 3 {
			t.Fatalf("Accepted = %d, want 3", res.Accepted)
		}

		stored := mem.stored()
		if len(stored) != 3 {
			t.Fatalf("落库 %d 行, want 3", len(stored))
		}
		for i, p := range payloads {
			assertJSONSame(t, p, string(stored[i].Payload), "payload")
		}
		if stored[0].Actor != "audit-test" {
			t.Fatalf("调用方身份未留痕: %q", stored[0].Actor)
		}
	})

	t.Run("缺关键字段的审计事件一律拒收，且 0 行落库", func(t *testing.T) {
		svc, mem := newAuditService(t)
		cases := map[string]string{
			"冻结缺 key":      `{"kind":"cooldown_freeze","until":105,"window":5,"trigger":"consecutive_stoploss"}`,
			"冻结缺 until":    `{"kind":"cooldown_freeze","key":"600000.SH","window":5,"trigger":"consecutive_stoploss"}`,
			"冻结窗口为 0":      `{"kind":"cooldown_freeze","key":"600000.SH","until":105,"window":0,"trigger":"consecutive_stoploss"}`,
			"冻结缺触发来源":      `{"kind":"cooldown_freeze","key":"600000.SH","until":105,"window":5}`,
			"解除缺理由":        `{"kind":"cooldown_release","key":"600000.SH","reason":"  "}`,
			"解除缺 key":      `{"kind":"cooldown_release","reason":"人工复核"}`,
			"预算 as_of 非日期": `{"kind":"turnover_budget","as_of":"12/01","budget":0.2,"used":0.1,"decision":"allow"}`,
			"预算缺额度":        `{"kind":"turnover_budget","as_of":"2026-12-01","used":0.1,"decision":"allow"}`,
			"预算缺裁决":        `{"kind":"turnover_budget","as_of":"2026-12-01","budget":0.2,"used":0.1}`,
			"未知 kind":      `{"kind":"cooldown_pause","key":"600000.SH"}`,
		}
		raws := make([]json.RawMessage, 0, len(cases))
		seq := int64(0)
		for _, p := range cases {
			raws = append(raws, auditRaw(t, auditRunID, auditOrder, seq, p))
			seq++
		}

		res, err := svc.Ingest(ctx, raws, "audit-test")
		if err != nil {
			t.Fatalf("Ingest 失败: %v", err)
		}
		if res.Accepted != 0 {
			t.Fatalf("Accepted = %d, want 0（没有一条该被收下）", res.Accepted)
		}
		if len(res.Failed) != len(cases) {
			t.Fatalf("Failed = %d, want %d", len(res.Failed), len(cases))
		}
		for _, f := range res.Failed {
			if f.Code != "invalid_params" {
				t.Fatalf("失败码 = %q, want invalid_params", f.Code)
			}
			if f.Message == "" {
				t.Fatalf("失败项必须带原因（index=%d）", f.Index)
			}
		}
		if got := len(mem.stored()); got != 0 {
			t.Fatalf("被拒的事件留下了 %d 行", got)
		}
	})

	t.Run("预算超支是事实，不是校验错误（照常落库留痕）", func(t *testing.T) {
		svc, mem := newAuditService(t)
		p := `{"kind":"turnover_budget","as_of":"2026-12-01","budget":0.1,"used":0.14,"decision":"reject"}`
		res, err := svc.Ingest(ctx, []json.RawMessage{auditRaw(t, auditRunID, auditOrder, 0, p)}, "audit-test")
		if err != nil {
			t.Fatalf("Ingest 失败: %v", err)
		}
		if len(res.Failed) != 0 {
			t.Fatalf("超支事实不该被校验挡掉: %+v", res.Failed)
		}
		if res.Accepted != 1 || len(mem.stored()) != 1 {
			t.Fatalf("超支必须留证：Accepted=%d stored=%d", res.Accepted, len(mem.stored()))
		}
	})

	t.Run("去重键仍按 (run_id, order_id, event_seq)：同一条重投只算 duplicate", func(t *testing.T) {
		svc, mem := newAuditService(t)
		p := `{"kind":"cooldown_freeze","key":"600000.SH","until":105,"window":5,"trigger":"consecutive_stoploss"}`
		raw := auditRaw(t, auditRunID, auditOrder, 0, p)

		first, err := svc.Ingest(ctx, []json.RawMessage{raw}, "audit-test")
		if err != nil {
			t.Fatalf("首次 Ingest 失败: %v", err)
		}
		if first.Accepted != 1 {
			t.Fatalf("首次 Accepted = %d, want 1", first.Accepted)
		}

		second, err := svc.Ingest(ctx, []json.RawMessage{raw}, "audit-test")
		if err != nil {
			t.Fatalf("重投 Ingest 失败: %v", err)
		}
		if second.Accepted != 0 || second.Duplicates != 1 {
			t.Fatalf("重投 Accepted=%d Duplicates=%d, want 0/1", second.Accepted, second.Duplicates)
		}
		if len(mem.stored()) != 1 {
			t.Fatalf("重投不得新增行: %d", len(mem.stored()))
		}
	})

	t.Run("没有 kind 的旧事件不受影响（向后兼容）", func(t *testing.T) {
		svc, mem := newAuditService(t)
		p := `{"verdict":"reject","reason":"weight cap"}`
		raw, err := json.Marshal(map[string]any{
			"run_id": auditRunID, "order_id": auditOrder, "event_seq": 7,
			"ts": "2026-12-01T09:30:00Z", "verdict": "reject", "payload": json.RawMessage(p),
		})
		if err != nil {
			t.Fatalf("拼装事件失败: %v", err)
		}

		res, err := svc.Ingest(ctx, []json.RawMessage{raw}, "audit-test")
		if err != nil {
			t.Fatalf("Ingest 失败: %v", err)
		}
		if len(res.Failed) != 0 {
			t.Fatalf("旧事件不该被新校验拦住: %+v", res.Failed)
		}
		if len(mem.stored()) != 1 {
			t.Fatalf("落库 %d 行, want 1", len(mem.stored()))
		}
	})
}

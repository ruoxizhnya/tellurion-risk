package event

// I-V38.P6（E-V38-3 的 risk 腿）：必亏环境识别 / 休眠 / 唤醒 / 成本门槛的审计判据。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func regimeAuditEvent(kind, payload string) Event {
	return Event{
		RunID:    "run-v38",
		OrderID:  "order-v38-1",
		EventSeq: 1,
		Payload:  json.RawMessage(`{"kind":"` + kind + `",` + payload + `}`),
		Ts:       time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
}

func TestRegimeAudit(t *testing.T) {
	// ① 识别：必须点名阈值集版本与命中的特征。
	identified := regimeAuditEvent(AuditKindRegimeIdentified,
		`"period":12,"threshold_set_version":"failure.cn.fixture.v1","features":["volatility","cost"]`)
	if err := identified.Validate(); err != nil {
		t.Fatalf("合法识别审计被判非法: %v", err)
	}
	cases := []struct {
		name    string
		event   Event
		wantSub string
	}{
		{"识别缺特征",
			regimeAuditEvent(AuditKindRegimeIdentified,
				`"period":12,"threshold_set_version":"failure.cn.fixture.v1","features":[]`),
			"features"},
		{"识别缺阈值版本",
			regimeAuditEvent(AuditKindRegimeIdentified, `"period":12,"features":["volatility"]`),
			"threshold_set_version"},
		{"识别期号为负",
			regimeAuditEvent(AuditKindRegimeIdentified,
				`"period":-1,"threshold_set_version":"failure.cn.fixture.v1","features":["volatility"]`),
			"period"},
		{"切换前后相同",
			regimeAuditEvent(AuditKindRegimeSwitch,
				`"period":12,"from":"dormant","to":"dormant","confirmed_periods":3,"reason":"x"`),
			"没有切换"},
		{"切换缺确认期数",
			regimeAuditEvent(AuditKindRegimeSwitch,
				`"period":12,"from":"normal","to":"dormant","reason":"x"`),
			"confirmed_periods"},
		{"切换到未知状态",
			regimeAuditEvent(AuditKindRegimeSwitch,
				`"period":12,"from":"normal","to":"paused","confirmed_periods":3,"reason":"x"`),
			"dormant"},
		{"成本门槛为 0",
			regimeAuditEvent(AuditKindRegimeCostThreshold,
				`"period":12,"cost":0.005,"threshold":0,"decision":"reject_new_entries"`),
			"threshold"},
		{"成本缺裁决",
			regimeAuditEvent(AuditKindRegimeCostThreshold, `"period":12,"cost":0.005,"threshold":0.003`),
			"decision"},
		{"未知 kind",
			regimeAuditEvent("regime_panic", `"period":12`),
			"未知审计事件"},
	}
	for _, tc := range cases {
		err := tc.event.Validate()
		if err == nil {
			t.Fatalf("%s：必须拒收", tc.name)
		}
		if !strings.Contains(err.Error(), tc.wantSub) {
			t.Fatalf("%s：拒绝文本未点名 %q：%v", tc.name, tc.wantSub, err)
		}
	}

	// ② 休眠 / 唤醒：两条切换审计都必须能被同一份校验接受，且入库后逐条可读。
	store := NewMemory()
	service, err := New(Options{
		Store: store,
		Now:   func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	raws := []json.RawMessage{
		regimeRawEvent(t, AuditKindRegimeIdentified,
			`"period":12,"threshold_set_version":"failure.cn.fixture.v1","features":["volatility","correlation","liquidity","trend","cost"]`, 1),
		regimeRawEvent(t, AuditKindRegimeSwitch,
			`"period":12,"from":"normal","to":"dormant","confirmed_periods":3,"reason":"连续 3 期识别为失败环境"`, 2),
		regimeRawEvent(t, AuditKindRegimeSwitch,
			`"period":14,"from":"dormant","to":"normal","confirmed_periods":2,"reason":"连续 2 期不再识别"`, 3),
		regimeRawEvent(t, AuditKindRegimeCostThreshold,
			`"period":14,"cost":0.005,"threshold":0.003,"decision":"reject_new_entries"`, 4),
	}
	result, err := service.Ingest(context.Background(), raws, "test")
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if result.Accepted != len(raws) || len(result.Failed) != 0 {
		t.Fatalf("四条审计应全部入库：accepted=%d failed=%v", result.Accepted, result.Failed)
	}
	stored := store.stored()
	if len(stored) != len(raws) {
		t.Fatalf("落库条数 = %d, want %d", len(stored), len(raws))
	}
	for _, record := range stored {
		if err := ValidateAuditPayload(record.Payload); err != nil {
			t.Fatalf("入库后的审计 payload 复验失败: %v", err)
		}
	}
}

// regimeRawEvent 造一条完整的 wire 事件（run/order/seq/ts 齐备），只替换审计 payload。
func regimeRawEvent(t *testing.T, kind, payload string, seq int64) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"run_id":    "run-v38",
		"order_id":  "order-v38-1",
		"event_seq": seq,
		"ts":        "2026-12-01T00:00:00Z",
		"payload":   json.RawMessage(`{"kind":"` + kind + `",` + payload + `}`),
	})
	if err != nil {
		t.Fatalf("构造事件失败: %v", err)
	}
	return raw
}

package rule

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// TestOvernightBudgetParams 覆盖隔夜预算阈值族（I-V32.P2 / E-V32-1）：
//
//   - 阈值集未校准时**拒绝启用**（fail-closed，不是放行）；
//   - `conservative_default` 缺省时取最保守姿态并标「未校准」；
//   - 词典口径：取值域、枚举、必填、未知键。
func TestOvernightBudgetParams(t *testing.T) {
	t.Run("absent conservative_default defaults to halt and stays uncalibrated", func(t *testing.T) {
		p, err := ParseOvernightBudgetParams(json.RawMessage(overnightParams))
		if err != nil {
			t.Fatalf("ParseOvernightBudgetParams: %v", err)
		}
		if p.ConservativeDefault != OvernightConservativeHalt {
			t.Fatalf("conservative_default: got %q, want %q（缺省取保守值）", p.ConservativeDefault, OvernightConservativeHalt)
		}
		if p.Calibrated {
			t.Fatal("threshold set ts-v1 has no calibration record yet, must be marked uncalibrated")
		}
		if err := p.ValidateForActivation(); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("uncalibrated thresholds must refuse activation, got %v", err)
		}
	})

	t.Run("conservative cap multiplier never means full exposure", func(t *testing.T) {
		halt, err := ParseOvernightBudgetParams(json.RawMessage(overnightParams))
		if err != nil {
			t.Fatalf("ParseOvernightBudgetParams: %v", err)
		}
		if got := halt.ConservativeCapMultiplier(); got != 0 {
			t.Fatalf("halt multiplier: got %v, want 0（不给新增隔夜敞口）", got)
		}
		degrade, err := ParseOvernightBudgetParams(json.RawMessage(
			`{"conservative_default":"degrade","exposure_cap_multiplier":0.5,` +
				`"leverage_cap":1.0,"threshold_set_version":"ts-v1"}`))
		if err != nil {
			t.Fatalf("ParseOvernightBudgetParams: %v", err)
		}
		if got := degrade.ConservativeCapMultiplier(); got != 0.5 {
			t.Fatalf("degrade multiplier: got %v, want 0.5", got)
		}
		if !strings.Contains(halt.DegradeReason(), "不是放行") ||
			!strings.Contains(degrade.DegradeReason(), "不是放行") {
			t.Fatal("degrade reason must state「不是放行」")
		}
	})

	t.Run("explicit degrade posture is parsed but activation still refused", func(t *testing.T) {
		raw := `{"conservative_default":"degrade","exposure_cap_multiplier":0.5,` +
			`"leverage_cap":1.0,"threshold_set_version":"ts-v1"}`
		p, err := ParseOvernightBudgetParams(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("ParseOvernightBudgetParams: %v", err)
		}
		if p.ConservativeDefault != OvernightConservativeDegrade {
			t.Fatalf("conservative_default: got %q", p.ConservativeDefault)
		}
		if err := p.ValidateForActivation(); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams, got %v", err)
		}
	})

	t.Run("activation gate rejects a params value with no version", func(t *testing.T) {
		if err := (OvernightBudgetParams{}).ValidateForActivation(); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams, got %v", err)
		}
	})

	t.Run("calibrated threshold set passes the activation gate", func(t *testing.T) {
		// 白名单今天为空（尚无校准证据）；本用例临时登记一个版本，证明闸门是
		// 「查白名单」而不是「恒拒」——否则「未校准拒绝启用」可能被写成无条件失败。
		const version = "ts-test-calibrated"
		calibratedOvernightThresholdSets[version] = struct{}{}
		t.Cleanup(func() { delete(calibratedOvernightThresholdSets, version) })
		p, err := ParseOvernightBudgetParams(json.RawMessage(
			`{"exposure_cap_multiplier":0.5,"leverage_cap":1.0,"threshold_set_version":"` + version + `"}`))
		if err != nil {
			t.Fatalf("ParseOvernightBudgetParams: %v", err)
		}
		if !p.Calibrated {
			t.Fatal("registered threshold set must be reported calibrated")
		}
		if err := p.ValidateForActivation(); err != nil {
			t.Fatalf("calibrated set must be allowed to activate, got %v", err)
		}
	})

	t.Run("params must be a JSON object", func(t *testing.T) {
		if _, err := ParseOvernightBudgetParams(json.RawMessage(`{"threshold_set_version":["ts-v1"]}`)); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams, got %v", err)
		}
	})

	t.Run("write side enforces dictionary", func(t *testing.T) {
		cases := []struct {
			name   string
			params string
		}{
			{"missing threshold_set_version", `{"exposure_cap_multiplier":0.5,"leverage_cap":1.0}`},
			{"unknown key", `{"exposure_cap_multiplier":0.5,"leverage_cap":1.0,"threshold_set_version":"ts-v1","trigger_zscore":2}`},
			{"exposure multiplier above one", `{"exposure_cap_multiplier":1.5,"leverage_cap":1.0,"threshold_set_version":"ts-v1"}`},
			{"exposure multiplier zero", `{"exposure_cap_multiplier":0,"leverage_cap":1.0,"threshold_set_version":"ts-v1"}`},
			{"leverage cap not positive", `{"exposure_cap_multiplier":0.5,"leverage_cap":0,"threshold_set_version":"ts-v1"}`},
			{"conservative_default out of enum", `{"conservative_default":"pass","exposure_cap_multiplier":0.5,"leverage_cap":1.0,"threshold_set_version":"ts-v1"}`},
			{"threshold_set_version empty", `{"exposure_cap_multiplier":0.5,"leverage_cap":1.0,"threshold_set_version":""}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := ParseOvernightBudgetParams(json.RawMessage(tc.params)); !errors.Is(err, ErrInvalidParams) {
					t.Fatalf("ParseOvernightBudgetParams: want ErrInvalidParams, got %v", err)
				}
				rev := Revision{
					RuleID: "on", Revision: 1, Scope: ScopeGlobal,
					Type: RuleTypeOvernightBudget, Params: json.RawMessage(tc.params),
				}
				if err := rev.Validate(); !errors.Is(err, ErrInvalidParams) {
					t.Fatalf("write side: want ErrInvalidParams, got %v", err)
				}
			})
		}
	})

	t.Run("write side accepts a well formed threshold set", func(t *testing.T) {
		rev := Revision{
			RuleID: "on", Revision: 1, Scope: ScopeGlobal,
			Type: RuleTypeOvernightBudget, Params: json.RawMessage(overnightParams),
		}
		if err := rev.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
	})
}

// TestApprove_RejectsUncalibratedThresholdSet 启用闸门必须真的在 approve 路径上：
// 未校准阈值集 approve 不得落成 active（定义 / revision / 审计都不变），
// 错误文本点名阈值集、当前校准状态、负责的阈值与补法；登记校准后同一条路必须放行。
func TestApprove_RejectsUncalibratedThresholdSet(t *testing.T) {
	svc, store := newHarness(t)
	ctx := context.Background()
	if _, _, _, err := svc.Create(ctx, CreateRequest{
		RuleID: "on-uncal", Scope: ScopeGlobal, Type: RuleTypeOvernightBudget,
		Params: json.RawMessage(overnightParams),
	}); err != nil {
		t.Fatalf("Create(overnight_budget): %v", err)
	}
	before, err := store.GetDefinition(ctx, "on-uncal")
	if err != nil {
		t.Fatalf("GetDefinition(before): %v", err)
	}

	_, _, err = svc.Approve(ctx, ApproveRequest{RuleID: "on-uncal", Revision: 1})
	if !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("approve 未校准阈值集: want ErrInvalidParams, got %v", err)
	}
	for _, want := range []string{
		"ts-v1", "空集", "exposure_cap_multiplier", "leverage_cap",
		"conservative_default", "event-study.md", "calibratedOvernightThresholdSets",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误文本缺 %q（operator 要能照它补）: %v", want, err)
		}
	}

	after, err := store.GetDefinition(ctx, "on-uncal")
	if err != nil {
		t.Fatalf("GetDefinition(after): %v", err)
	}
	if after.ActiveRevision != 0 || after.Status != StatusDraft || after.HeadRevision != before.HeadRevision {
		t.Fatalf("被拒的 approve 改动了定义: before=%+v after=%+v", before, after)
	}
	revs, err := store.ListRevisions(ctx, "on-uncal")
	if err != nil || len(revs) != 1 {
		t.Fatalf("revisions = %d err=%v, want 1", len(revs), err)
	}
	if revs[0].Status != StatusDraft || revs[0].ApprovedAt != nil {
		t.Fatalf("被拒的 approve 改动了 revision: %+v", revs[0])
	}
	if audits, err := svc.Audit(ctx, "on-uncal"); err != nil || len(audits) != 1 {
		t.Fatalf("被拒的 approve 不该留审批审计: len=%d err=%v", len(audits), err)
	}

	// 反证另一面：把版本登记进白名单后，同一条 approve 必须放行（闸门不是无条件拒绝）。
	calibratedOvernightThresholdSets["ts-v1"] = struct{}{}
	t.Cleanup(func() { delete(calibratedOvernightThresholdSets, "ts-v1") })
	def, rev, err := svc.Approve(ctx, ApproveRequest{RuleID: "on-uncal", Revision: 1})
	if err != nil {
		t.Fatalf("登记校准后 approve: %v", err)
	}
	if rev.Status != StatusActive || def.ActiveRevision != 1 || def.Status != StatusActive {
		t.Fatalf("登记校准后未激活: def=%+v rev=%+v", def, rev)
	}
}

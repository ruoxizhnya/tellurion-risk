package rule

import (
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

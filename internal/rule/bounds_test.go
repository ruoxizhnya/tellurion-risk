package rule

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// 本文件钉住 `parameter_bounds`（V-33 / I-V36.P2）在 risk 侧的两条口径：
//
//  1. 键集与取值域委托 `contracts/risk.ParseParameterBounds`（唯一裁定），本仓不抄一份；
//  2. 三个熔断阈值是**可选**字段：缺键 / `null` = 未登记（nil，可判定），显式 `0` 一律拒 —
//     消费侧不许补默认值，也不许把「没登记」当成 0 用。

const boundsBase = `{"max_position_weight":0.1,"max_leverage":1,"stop_loss_min":0,"stop_loss_max":0.1,` +
	`"industry_exposure_cap":0.3,"style_exposure_cap":0.3,"daily_turnover_cap":0.5,"bounds_version":"pb-2026w48"}`

// boundsWith 在基线边界上并入额外键（用于阈值子用例）。
func boundsWith(extra string) string {
	return strings.TrimSuffix(boundsBase, "}") + "," + extra + "}"
}

// TestParseParameterBounds_MissingThresholdsAreDeterminable 缺键 / null = 未登记，必须可判定。
func TestParseParameterBounds_MissingThresholdsAreDeterminable(t *testing.T) {
	cases := []struct {
		name        string
		params      string
		wantMissing []string
	}{
		{
			name:        "三个都没登记",
			params:      boundsBase,
			wantMissing: []string{"max_drawdown_limit", "daily_loss_limit", "consecutive_loss_limit"},
		},
		{
			name:        "null 等同缺键（不是 0）",
			params:      boundsWith(`"max_drawdown_limit":null,"daily_loss_limit":null,"consecutive_loss_limit":null`),
			wantMissing: []string{"max_drawdown_limit", "daily_loss_limit", "consecutive_loss_limit"},
		},
		{
			name:        "部分登记：只报剩下的",
			params:      boundsWith(`"max_drawdown_limit":0.2`),
			wantMissing: []string{"daily_loss_limit", "consecutive_loss_limit"},
		},
		{
			name:        "全部登记：Missing 为 nil",
			params:      boundsWith(`"max_drawdown_limit":0.2,"daily_loss_limit":0.03,"consecutive_loss_limit":5`),
			wantMissing: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bounds, err := ParseParameterBounds(json.RawMessage(tc.params))
			if err != nil {
				t.Fatalf("ParseParameterBounds: %v", err)
			}
			got := CircuitThresholdsOf(bounds)
			if len(got.Missing) != len(tc.wantMissing) {
				t.Fatalf("Missing = %v, want %v", got.Missing, tc.wantMissing)
			}
			for i, want := range tc.wantMissing {
				if got.Missing[i] != want {
					t.Fatalf("Missing[%d] = %q, want %q（顺序冻结，告警文本要可对拍）", i, got.Missing[i], want)
				}
			}
			// 未登记的指针必须真的是 nil：0 会被消费方当成「已登记且门槛为 0」。
			if got.MaxDrawdownLimit != nil && strings.Contains(tc.params, `"max_drawdown_limit":null`) {
				t.Fatal("null 不得解成 0 值指针")
			}
			if got.MaxDrawdownLimit != nil && strings.Contains(tc.params, `"consecutive_loss_limit":5`) {
				if got.ConsecutiveLossLimit == nil || *got.ConsecutiveLossLimit != 5 {
					t.Fatalf("consecutive_loss_limit = %v, want 5", got.ConsecutiveLossLimit)
				}
			}
		})
	}
}

// TestParseParameterBounds_RejectsZeroAndOutOfDomain 显式 0 与越域一律拒（fail-closed）。
func TestParseParameterBounds_RejectsZeroAndOutOfDomain(t *testing.T) {
	cases := []struct {
		name   string
		params string
	}{
		{"max_drawdown_limit 写 0", boundsWith(`"max_drawdown_limit":0`)},
		{"daily_loss_limit 写 0", boundsWith(`"daily_loss_limit":0`)},
		{"consecutive_loss_limit 写 0", boundsWith(`"consecutive_loss_limit":0`)},
		{"max_drawdown_limit 超过 1", boundsWith(`"max_drawdown_limit":1.5`)},
		{"daily_loss_limit 为负", boundsWith(`"daily_loss_limit":-0.1`)},
		{"consecutive_loss_limit 为负", boundsWith(`"consecutive_loss_limit":-1`)},
		{"未知键", boundsWith(`"trailing_stop":0.1`)},
		{"缺 bounds_version", `{"max_position_weight":0.1,"max_leverage":1,"stop_loss_min":0,"stop_loss_max":0.1,` +
			`"industry_exposure_cap":0.3,"style_exposure_cap":0.3,"daily_turnover_cap":0.5}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseParameterBounds(json.RawMessage(tc.params)); !errors.Is(err, ErrInvalidParams) {
				t.Fatalf("want ErrInvalidParams, got %v", err)
			}
		})
	}
}

// TestValidate_ParameterBoundsRule 写侧：本仓能收 parameter_bounds，域判定走 contracts。
func TestValidate_ParameterBoundsRule(t *testing.T) {
	newRev := func(params string) Revision {
		return Revision{
			RuleID: "pb", Revision: 1, Scope: ScopeGlobal, Type: RuleTypeParameterBounds,
			Status: StatusDraft, Params: json.RawMessage(params),
		}
	}
	for _, params := range []string{
		boundsBase,
		boundsWith(`"max_drawdown_limit":0.2,"daily_loss_limit":0.03,"consecutive_loss_limit":5`),
	} {
		if err := newRev(params).Validate(); err != nil {
			t.Fatalf("Validate(%s): %v", params, err)
		}
	}
	for _, params := range []string{
		boundsWith(`"max_drawdown_limit":0`),
		boundsWith(`"daily_loss_limit":null,"consecutive_loss_limit":0`),
		boundsWith(`"unexpected_key":1`),
	} {
		if err := newRev(params).Validate(); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("Validate(%s): want ErrInvalidParams, got %v", params, err)
		}
	}
}

// TestParseBundle_ParameterBoundsReadSide 读侧只拒未知键，不重校取值域。
func TestParseBundle_ParameterBoundsReadSide(t *testing.T) {
	// 历史边界按当年口径写入（杠杆 0.5 今天会被写侧拒），读侧必须仍可读。
	historical := bundleWith(t, RuleTypeParameterBounds,
		`{"max_position_weight":0.1,"max_leverage":0.5,"stop_loss_min":0,"stop_loss_max":0.1,`+
			`"industry_exposure_cap":0.3,"style_exposure_cap":0.3,"daily_turnover_cap":0.5,`+
			`"bounds_version":"pb-old"}`)
	if _, err := ParseBundle(historical); err != nil {
		t.Fatalf("读侧不该重校取值域，got %v", err)
	}

	unknown := bundleWith(t, RuleTypeParameterBounds, boundsWith(`"inline_symbols":["600000.SH"]`))
	if _, err := ParseBundle(unknown); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("未知键: want ErrInvalidParams, got %v", err)
	}
}

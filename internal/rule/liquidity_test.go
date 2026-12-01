package rule

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"
)

// TestLiquidityParams 是 I-V34.P6（E-V34-3 的 risk 腿）的判据：
// 流动性门上限 `participation_cap` 在治理面**登记了**，且三态与取值域同契约。
//
// 四条要求（任一破坏即红）：
//  1. 登记表里真有这个键，类型 / 域 / 可选性与契约一致；
//  2. 缺键 / `null` ⇒ 未登记：nil + `Missing` 点名，**不是 0、也不是无限**；
//  3. 显式 0 / 负 / NaN / Inf / `>1` 在装配期（写侧 `Revision.Validate`）一律拒；
//  4. 登记表的域与 `contracts/risk.ParseParameterBounds` 逐边界对拍，差一点就红
//     （防止治理面登记出「risk 认为合法、core 拒绝」的上限）。
func TestLiquidityParams(t *testing.T) {
	t.Run("登记表与取值器一一对应", func(t *testing.T) {
		specs := LiquidityParamSpecs()
		if len(specs) != 1 {
			t.Fatalf("流动性参数登记表有 %d 行，want 1（新增键须同笔改本用例与文档）", len(specs))
		}
		spec := specs[0]
		if spec.Name != LiquidityParticipationCap {
			t.Fatalf("登记键 = %q, want %q", spec.Name, LiquidityParticipationCap)
		}
		if spec.Kind != ParamKindFloat {
			t.Fatalf("Kind = %q, want %q", spec.Kind, ParamKindFloat)
		}
		if spec.Min != 0 || !spec.MinExclusive || spec.Max != 1 || spec.MaxExclusive {
			t.Fatalf("取值域 = %s, want (0,1]", spec.domain())
		}
		if spec.Required {
			t.Fatal("participation_cap 必须可选：配了才判这道门，没配保持不适用")
		}
		if _, ok := liquidityReaders[spec.Name]; !ok {
			t.Fatalf("登记键 %q 没有取值器（liquidityReaders）—— 登记了却读不出来", spec.Name)
		}
		for name := range liquidityReaders {
			if name != spec.Name {
				t.Fatalf("取值器 %q 不在登记表里 —— 未登记的参数不许被读出", name)
			}
		}
	})

	// 未登记：缺键与 null 同义，必须是 nil + 点名，不许被读成 0 / 无限。
	for _, tc := range []struct {
		name   string
		params string
	}{
		{"缺键", boundsBase},
		{"null", boundsWith(`"participation_cap":null`)},
	} {
		t.Run("未登记："+tc.name, func(t *testing.T) {
			bounds, err := ParseParameterBounds(json.RawMessage(tc.params))
			if err != nil {
				t.Fatalf("ParseParameterBounds: %v", err)
			}
			got := LiquidityParamsOf(bounds)
			if got.ParticipationCap != nil {
				t.Fatalf("未登记必须是 nil，got %v（0 = 已登记且上限为 0，整链会拒单）",
					*got.ParticipationCap)
			}
			if got.Registered() {
				t.Fatal("Registered() 必须为 false：未登记不等于已登记")
			}
			if len(got.Missing) != 1 || got.Missing[0] != LiquidityParticipationCap {
				t.Fatalf("Missing = %v, want [%s]（未登记必须可点名）", got.Missing, LiquidityParticipationCap)
			}
		})
	}

	t.Run("已登记：门可判", func(t *testing.T) {
		for _, v := range []string{"0.1", "1"} {
			bounds, err := ParseParameterBounds(json.RawMessage(boundsWith(`"participation_cap":` + v)))
			if err != nil {
				t.Fatalf("participation_cap=%s: %v", v, err)
			}
			got := LiquidityParamsOf(bounds)
			if !got.Registered() || got.ParticipationCap == nil {
				t.Fatalf("participation_cap=%s 必须已登记", v)
			}
			if len(got.Missing) != 0 {
				t.Fatalf("participation_cap=%s 已登记，Missing 应为空，got %v", v, got.Missing)
			}
		}
	})

	// 装配期（写侧）：显式非法值一律 400 invalid_params，不得流进位。
	t.Run("写侧拒绝非法值", func(t *testing.T) {
		cases := []struct {
			name   string
			params string
		}{
			{"显式 0", boundsWith(`"participation_cap":0`)},
			{"负数", boundsWith(`"participation_cap":-0.1`)},
			{"大于 1", boundsWith(`"participation_cap":1.5`)},
			{"字符串", boundsWith(`"participation_cap":"0.1"`)},
			{"NaN", boundsWith(`"participation_cap":NaN`)},
			{"Inf", boundsWith(`"participation_cap":Infinity`)},
			{"-Inf", boundsWith(`"participation_cap":-Infinity`)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rev := Revision{
					RuleID: "pb", Revision: 1, Scope: ScopeGlobal, Type: RuleTypeParameterBounds,
					Status: StatusDraft, Params: json.RawMessage(tc.params),
				}
				if err := rev.Validate(); !errors.Is(err, ErrInvalidParams) {
					t.Fatalf("写侧必须拒（装配期报错），got %v", err)
				}
			})
		}
	})

	// 登记表 ↔ 契约：域必须逐边界一致。改宽/改窄登记表（或契约）都会红。
	t.Run("登记表域与契约逐边界对拍", func(t *testing.T) {
		specs := LiquidityParamSpecs()
		if len(specs) != 1 {
			t.Fatalf("登记表行数 = %d, want 1", len(specs))
		}
		spec := specs[0]
		// 取样刻意用**契约的域**而不是登记表自己的端点：登记表漂移时子用例仍钉在
		// 契约那一侧，才能撞出「登记表宽了/窄了」。
		samples := []float64{0, 0.05, 1, 1.01}
		for _, v := range samples {
			t.Run(spec.Name+"="+formatFloat(v), func(t *testing.T) {
				params := boundsWith(`"` + spec.Name + `":` + formatFloat(v))
				_, contractErr := ParseParameterBounds(json.RawMessage(params))
				registryRejects := belowMin(v, spec) || aboveMax(v, spec)

				if registryRejects && contractErr == nil {
					t.Fatalf("登记表判 %v 越域，契约却收下 —— 治理面登记了一个 core 会用、risk 认为非法的上限", v)
				}
				if !registryRejects && contractErr != nil {
					t.Fatalf("登记表判 %v 合法，契约却拒（%v）—— 登记表与契约漂移，登记了也配不进去", v, contractErr)
				}
			})
		}
	})
}

// formatFloat 让子用例名与 JSON 字面量一致（0.1 不会渲染成 0.100000）。
func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

package rule

// 本文件是流动性门参数在**治理面**的登记（I-V34.P6 / E-V34-3 的 risk 腿）。
//
// 与 `bounds.go` 同边界：`parameter_bounds` 的键集 / 取值域唯一真相在
// `contracts/risk`（`ParseParameterBounds`）。本文件**不**另写一套域校验，
// 只登记两件事：
//
//  1. 流动性门消费哪个键（`LiquidityParticipationCap`）与它的机器可读取值域
//     （`LiquidityParamSpecs`）——治理面据此列出可登记项；
//  2. 「未登记」怎么表达（`LiquidityParamsOf`）：缺键 / `null` ⇒ nil 并点名，
//     本仓与契约都不补默认值。**未登记 ≠ 0，也不是「参与率无限」**：前者会被
//     消费方当成「已登记且上限为 0」（整链拒单），后者是静默放行，两者都是事故。
//
// 三态（与熔断阈值同构）：
//   - 缺键 / `null` ⇒ 未登记（`ParticipationCap == nil`，`Missing` 点名），门不在适用集；
//   - 显式给值 ⇒ 必须落在 (0,1]，`0` / 负 / NaN / Inf / `>1` 在装配期（写侧）
//     一律 `400 invalid_params`；
//   - 登记表与契约的域由 `TestLiquidityParams` 逐边界对拍，差一点就红。

// LiquidityParticipationCap 是流动性门上限在 `parameter_bounds` 里的键名。
const LiquidityParticipationCap = "participation_cap"

// liquidityParamSpecs 是流动性门参数的治理面登记表（冻结顺序）。
//
// 新增流动性键要同时补三处，缺一处 `TestLiquidityParams` 红：
// 本表一行、`liquidityReaders` 一个取值器、`LiquidityParams` 一个字段。
var liquidityParamSpecs = []ParamSpec{
	{
		Name:         LiquidityParticipationCap,
		Kind:         ParamKindFloat,
		Unit:         "单笔占当日成交量的比例（0.10 = 10%）",
		Min:          0,
		MinExclusive: true,
		Max:          1,
		Required:     false,
	},
}

// liquidityReaders 把登记键映射到 `ParameterBounds` 上的取值器（nil = 未登记）。
var liquidityReaders = map[string]func(ParameterBounds) *float64{
	LiquidityParticipationCap: func(b ParameterBounds) *float64 { return b.ParticipationCap },
}

// LiquidityParamSpecs 返回流动性门登记表的副本（冻结顺序）。
func LiquidityParamSpecs() []ParamSpec {
	return append([]ParamSpec(nil), liquidityParamSpecs...)
}

// LiquidityParams 是 `parameter_bounds` 中流动性参数的**可判定**视图。
type LiquidityParams struct {
	// ParticipationCap 是登记值；nil = 未登记（门不在适用集）。
	ParticipationCap *float64
	// Missing 是未登记的流动性参数键名（冻结顺序：participation_cap）。
	Missing []string
}

// LiquidityParamsOf 从边界取出流动性参数视图（缺键 / null ⇒ nil，不补默认值）。
func LiquidityParamsOf(bounds ParameterBounds) LiquidityParams {
	out := LiquidityParams{ParticipationCap: bounds.ParticipationCap}
	for _, spec := range liquidityParamSpecs {
		read := liquidityReaders[spec.Name]
		if read == nil || read(bounds) == nil {
			out.Missing = append(out.Missing, spec.Name)
		}
	}
	return out
}

// Registered 报告流动性上限是否已登记；未登记不等于 0，也不等于无限。
func (l LiquidityParams) Registered() bool { return l.ParticipationCap != nil }

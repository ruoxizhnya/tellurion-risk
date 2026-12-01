package rule

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// 本文件是 v2 隔夜风险预算（V-32 / ADR-046 D1/D4）在 risk 侧的阈值族。
//
// 边界：risk 只承载**阈值真相与校准状态**；盘前作业、动作与缺数据降级执行
// 在 orch / core（W2 的 `I-V32.P3` / `core I-V32.P4/P5`）。本文件不做 I/O、不读时钟。
//
// 核心判据（E-V32-1）：**阈值未校准 ⇒ 拒绝启用**。校准状态不是注释里的口号，
// 而是白名单比对的结果：今天白名单为空（V-32.P6 事件研究未做），任何阈值集
// 启用都会被拒；要打开必须先把校准结果登记进来。

// 缺数据降级姿态。两种都只降不升，禁止出现「放行」类取值（ADR-046 D4）。
const (
	// OvernightConservativeDegrade 按 `exposure_cap_multiplier` 降仓。
	OvernightConservativeDegrade = "degrade"
	// OvernightConservativeHalt 不给新增隔夜敞口（最保守）。
	OvernightConservativeHalt = "halt"
)

// DefaultOvernightConservative 是 `conservative_default` 缺省时的取值：
// 取最保守姿态，避免「少写一个字段 = 少降一档险」。
const DefaultOvernightConservative = OvernightConservativeHalt

// calibratedOvernightThresholdSets 是**已通过历史分位 + 样本外校准**的阈值集版本白名单
// （V-32 判据 1：阈值由校准得来，不用拍脑袋常数）。
//
// 今天为空是事实而不是占位：`I-V32.P6` 事件研究属 W2，尚无任何阈值集被校准。
// 往这里加一条 = 提交可复现的校准证据（`reports/v2/E-V32-4/event-study.md`），
// 不是改一个常量就把开关打开。
var calibratedOvernightThresholdSets = map[string]struct{}{}

// OvernightBudgetParams 是 `overnight_budget` 家族 params 的强类型视图。
//
// `Calibrated` 是**解析结果携带的判定**（由白名单派生），不是快照里可自报的字段：
// 写入方声称「已校准」不构成证据，否则未校准也能被启用。
type OvernightBudgetParams struct {
	ThresholdSetVersion   string
	ExposureCapMultiplier float64
	LeverageCap           float64
	ConservativeDefault   string
	Calibrated            bool
}

// ParseOvernightBudgetParams 解析并校验 `overnight_budget` 的 params。
//
// 词典（键集合 / 必填 / 取值域 / 枚举）由 params.go 唯一裁定；本函数补两条：
// 缺省 `conservative_default` 取最保守姿态，并按白名单派生校准状态。
func ParseOvernightBudgetParams(raw json.RawMessage) (OvernightBudgetParams, error) {
	canonical, err := canonicalParams(raw)
	if err != nil {
		return OvernightBudgetParams{}, err
	}
	if err := validateParams(RuleTypeOvernightBudget, canonical); err != nil {
		return OvernightBudgetParams{}, err
	}
	var wire struct {
		ThresholdSetVersion   string  `json:"threshold_set_version"`
		ExposureCapMultiplier float64 `json:"exposure_cap_multiplier"`
		LeverageCap           float64 `json:"leverage_cap"`
		ConservativeDefault   *string `json:"conservative_default"`
	}
	// 键集合与类型已由词典拒过，这里解码不会失败；不吞错，仍显式返回。
	if err := json.Unmarshal(canonical, &wire); err != nil {
		return OvernightBudgetParams{}, fmt.Errorf("%w: overnight_budget params: %v", ErrInvalidParams, err)
	}
	posture := DefaultOvernightConservative
	if wire.ConservativeDefault != nil {
		posture = *wire.ConservativeDefault
	}
	p := OvernightBudgetParams{
		ThresholdSetVersion:   wire.ThresholdSetVersion,
		ExposureCapMultiplier: wire.ExposureCapMultiplier,
		LeverageCap:           wire.LeverageCap,
		ConservativeDefault:   posture,
	}
	_, p.Calibrated = calibratedOvernightThresholdSets[p.ThresholdSetVersion]
	return p, nil
}

// ValidateForActivation 是启用闸门：阈值集未校准即拒绝启用（fail-closed）。
//
// 判据来自白名单而不是调用方声明；错误复用 ErrInvalidParams（→ 400 invalid_params），
// 保持本仓错误码词表不变。错误文本要对 operator 有用：点名阈值集版本、当前校准状态、
// 这条版本负责哪些阈值、以及补法——只抛「未校准」会让人不知道该去登记什么。
func (p OvernightBudgetParams) ValidateForActivation() error {
	if p.ThresholdSetVersion == "" {
		return fmt.Errorf("%w: overnight_budget threshold_set_version is required", ErrInvalidParams)
	}
	if !p.Calibrated {
		return fmt.Errorf(
			"%w: overnight_budget 阈值未校准，拒绝启用：threshold_set_version=%q 不在校准白名单"+
				"（当前已登记且通过校准的阈值集：%s）；该版本负责的阈值：%s；"+
				"补法：先按历史分位 + 样本外校准产出 reports/v2/E-V32-4/event-study.md，"+
				"再把该版本登记进 calibratedOvernightThresholdSets（internal/rule/overnight.go）；"+
				"登记前该规则只能停在 draft/approved，不得 active",
			ErrInvalidParams, p.ThresholdSetVersion,
			calibratedThresholdSetsDesc(), strings.Join(overnightThresholdFields, " / "))
	}
	return nil
}

// overnightThresholdFields 是阈值集版本负责的字段（错误文本用；与 params.go 词典同名）。
var overnightThresholdFields = []string{
	"exposure_cap_multiplier",
	"leverage_cap",
	"conservative_default",
}

// calibratedThresholdSetsDesc 把白名单渲染成人可读的一句话（空 = 空集，不是「未设置」）。
// 排序后再拼，保证同一状态永远同一串文本（错误文本要可对拍）。
func calibratedThresholdSetsDesc() string {
	if len(calibratedOvernightThresholdSets) == 0 {
		return "空集（尚无任何阈值集通过校准）"
	}
	sets := make([]string, 0, len(calibratedOvernightThresholdSets))
	for version := range calibratedOvernightThresholdSets {
		sets = append(sets, version)
	}
	slices.Sort(sets)
	return strings.Join(sets, ", ")
}

// DegradeReason 是给作业侧的中文原因串（审计与告警复用同一句话，避免各写一套）。
func (p OvernightBudgetParams) DegradeReason() string {
	if p.ConservativeDefault == OvernightConservativeHalt {
		return "隔夜数据缺失：按 conservative_default=halt 不给新增隔夜敞口（不是放行）"
	}
	return fmt.Sprintf("隔夜数据缺失：按 conservative_default=degrade 将仓位上限乘数降为 %v（不是放行）",
		p.ExposureCapMultiplier)
}

// ConservativeCapMultiplier 是缺数据时的仓位上限乘数（W2 作业侧的唯一入口）。
//
// halt = 0（不新增敞口），degrade = 配置乘数。两分支都不会返回 1（放行）——
// 「缺数据即放行」在结构上不可表达。
func (p OvernightBudgetParams) ConservativeCapMultiplier() float64 {
	if p.ConservativeDefault == OvernightConservativeHalt {
		return 0
	}
	return p.ExposureCapMultiplier
}

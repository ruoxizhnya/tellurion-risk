package rule

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ParamKind 是词典字段的机器类型。集合冻结：新增种类 = MINOR，
// 旧读者遇到不认识的类型必须 fail-closed 拒收（docs/ARCHITECTURE.md §9.6）。
//
// R-01 起新增 `string`（第三、四种只加 string 一种）：名单内容寻址字段是 64 位 hex、
// 时点是 RFC3339、策略与姿态是枚举，用 float/int 装不下，硬塞会把「格式校验」变成
// 「消费方各写一套」——那正是词典要消灭的漂移。
type ParamKind string

const (
	ParamKindFloat ParamKind = "float"
	ParamKindInt   ParamKind = "int"
	// ParamKindString 是文本字段；取值域由 ParamSpec 的 Allowed / Format 表达。
	ParamKindString ParamKind = "string"
)

// ParamFormat 是文本字段的格式约束（仅 ParamKindString 使用）。
type ParamFormat string

const (
	// ParamFormatNone 不约束格式（仍要求非空白）。
	ParamFormatNone ParamFormat = ""
	// ParamFormatSHA256Hex 要求 64 位小写 hex（名单内容寻址）。
	ParamFormatSHA256Hex ParamFormat = "sha256_hex"
	// ParamFormatRFC3339 要求 RFC3339 时间戳（不得为未来由服务侧按时钟判定）。
	ParamFormatRFC3339 ParamFormat = "rfc3339"
)

// sha256HexPattern 是内容寻址 hash 的写法：固定 64 位小写。
var sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ParamSpec 是规则参数字典的一行：字段名 / 类型 / 单位 / 取值域 / 必填性。
//
// 取值域用区间表达：Min/Max 是端点，MinExclusive/MaxExclusive 决定端点是否可取；
// Max == 0 表示无上界（本词典没有「上界恰为 0」的字段）。
// 文本字段的取值域用 Allowed（枚举，空 = 不限）与 Format（格式）表达。
//
// 单位是唯一会让人算错钱的列：权重一律**组合净值小数**（0.10 = 10%），
// 禁止 pct / 百分数形态（docs/db-schema.md §7）。
type ParamSpec struct {
	Name         string
	Kind         ParamKind
	Unit         string
	Min          float64
	MinExclusive bool
	Max          float64
	MaxExclusive bool
	Required     bool
	Allowed      []string
	Format       ParamFormat
}

// paramsByType 是**规则参数字典的唯一真相源**（文档在 docs/db-schema.md §7 与
// docs/api-schema.md §1，两处同名同序；改这里必须同笔改那两处）。
//
// 键名与 core 的 risk_manager.* 1:1（`tellurion:config/analysis-service.yaml`），
// 改名叫消费方猜——那是本项目算错过钱的缺陷类型。
var paramsByType = map[RuleType][]ParamSpec{
	RuleTypePositionSizing: {
		{Name: "target_volatility", Kind: ParamKindFloat, Unit: "年化小数（0.15 = 15%）",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "max_position_weight", Kind: ParamKindFloat, Unit: "组合净值小数占比（0.10 = 10%）",
			Min: 0, MinExclusive: true, Max: 1, Required: true},
		{Name: "min_position_weight", Kind: ParamKindFloat, Unit: "组合净值小数占比",
			Min: 0, Max: 1, Required: true},
		{Name: "lookback_days", Kind: ParamKindInt, Unit: "交易日",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "annualization_factor", Kind: ParamKindFloat, Unit: "年化因子（√252 ≈ 16.0）",
			Min: 0, MinExclusive: true, Required: true},
	},
	RuleTypeStopLoss: {
		{Name: "atr_period", Kind: ParamKindInt, Unit: "bar 数",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "base_multiplier", Kind: ParamKindFloat, Unit: "ATR 倍数",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "bull_multiplier", Kind: ParamKindFloat, Unit: "ATR 倍数",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "bear_multiplier", Kind: ParamKindFloat, Unit: "ATR 倍数",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "sideways_multiplier", Kind: ParamKindFloat, Unit: "ATR 倍数",
			Min: 0, MinExclusive: true, Required: true},
	},
	RuleTypeTakeProfit: {
		{Name: "atr_multiplier", Kind: ParamKindFloat, Unit: "ATR 倍数",
			Min: 0, MinExclusive: true, Required: true},
	},
	RuleTypeRegime: {
		{Name: "fast_ma_period", Kind: ParamKindInt, Unit: "bar 数",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "slow_ma_period", Kind: ParamKindInt, Unit: "bar 数",
			Min: 0, MinExclusive: true, Required: true},
		{Name: "vol_lookback", Kind: ParamKindInt, Unit: "bar 数",
			Min: 0, MinExclusive: true, Required: true},
	},
	// v2 可选族（ADR-046 D1 / R-01）：至多一条/类/scope，不在 ValidateScope 的「各恰好一条」里。
	// 名单内容按 list_version_hash 内容寻址，快照里不内联全量标的（ADR-046 D1、§5.1）。
	RuleTypeGovernanceBlacklist: {
		{Name: "list_id", Kind: ParamKindString, Unit: "名单标识（人工可读，不是 hash）",
			Required: true},
		{Name: "list_version_hash", Kind: ParamKindString, Unit: "名单内容 sha256（hex，64 位小写）",
			Required: true, Format: ParamFormatSHA256Hex},
		{Name: "as_of", Kind: ParamKindString, Unit: "名单快照时点（RFC3339）",
			Required: true, Format: ParamFormatRFC3339},
		// 源失败策略只有 fail-closed 一种合法值（ADR-046 D4：不得静默当作「无名单」）。
		// 扩值 = 改语义，须 ADR；词典先拒，避免消费方各写一套。
		{Name: "source_policy", Kind: ParamKindString, Unit: "源失败策略（ADR-046 D4：仅 fail_closed）",
			Required: true, Allowed: []string{SourcePolicyFailClosed}},
	},
	RuleTypeOvernightBudget: {
		{Name: "threshold_set_version", Kind: ParamKindString, Unit: "阈值集版本（校准登记键）",
			Required: true},
		// 触发后只许降仓：乘数域 (0,1]，「>1 = 加仓」在语义上就是错的。
		{Name: "exposure_cap_multiplier", Kind: ParamKindFloat, Unit: "触发后仓位上限乘数（0.5 = 腰斩）",
			Min: 0, MinExclusive: true, Max: 1, Required: true},
		// 上界不在这里拍常数：硬杠杆边界归 parameter_bounds（V-33），本表只要求为正。
		{Name: "leverage_cap", Kind: ParamKindFloat, Unit: "触发后总杠杆上限（倍数；上界归 parameter_bounds）",
			Min: 0, MinExclusive: true, Required: true},
		// 缺数据降级姿态：缺省解析为最保守的 halt（不是放行，ADR-046 D4）。
		{Name: "conservative_default", Kind: ParamKindString, Unit: "缺数据降级姿态（缺省 halt）",
			Allowed: []string{OvernightConservativeDegrade, OvernightConservativeHalt}},
	},
}

// ParamsDictionary 返回词典副本（按 RuleType 分组，组内保持声明顺序）。
// 冻结顺序是「同名同序」的一部分：文档表与它逐行对齐，改序 = 改文档。
func ParamsDictionary() map[RuleType][]ParamSpec {
	out := make(map[RuleType][]ParamSpec, len(paramsByType))
	for t, specs := range paramsByType {
		out[t] = append([]ParamSpec(nil), specs...)
	}
	return out
}

// paramSpecs 返回某类型的词典行；类型不在冻结枚举时 ok=false。
func paramSpecs(t RuleType) ([]ParamSpec, bool) {
	specs, ok := paramsByType[t]
	return specs, ok
}

// validateParams 是**写侧**校验：键集合与取值都按词典守。
//
// 入参是 canonical 化后的 params 字节（Revision.Validate 已保证是非空 JSON 对象）。
// 未知键 / 缺必填 / 类型不符 / NaN / Inf / 越出取值域 / 跨字段矛盾一律 ErrInvalidParams
// → wire 400 invalid_params。
func validateParams(t RuleType, canonical []byte) error {
	// parameter_bounds 的键集 / 必填 / 取值域由 contracts 唯一裁定（v0.13.0）：
	// 本仓词典不另抄一份 —— 两份域只要差一点，就会出现「risk 认为合法、core 拒绝」
	// 或反之的静默分歧。这里直接委托 strict 解码 + Validate（缺键/null = 未登记，
	// 显式 0 拒收）。
	if t == RuleTypeParameterBounds {
		if _, err := ParseParameterBounds(json.RawMessage(canonical)); err != nil {
			return err
		}
		return nil
	}
	specs, ok := paramSpecs(t)
	if !ok {
		return fmt.Errorf("%w: %q", ErrInvalidRuleType, t)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &raw); err != nil {
		return fmt.Errorf("%w: params must be a JSON object: %v", ErrInvalidParams, err)
	}

	known := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		known[spec.Name] = struct{}{}
	}
	for key := range raw {
		if _, ok := known[key]; !ok {
			return fmt.Errorf("%w: unknown param %q for rule type %q", ErrInvalidParams, key, t)
		}
	}

	values := make(map[string]float64, len(raw))
	for _, spec := range specs {
		value, present := raw[spec.Name]
		if !present {
			if spec.Required {
				return fmt.Errorf("%w: missing required param %q for rule type %q",
					ErrInvalidParams, spec.Name, t)
			}
			continue
		}
		switch spec.Kind {
		case ParamKindFloat, ParamKindInt:
			v, err := parseParamValue(spec, value)
			if err != nil {
				return err
			}
			values[spec.Name] = v
		case ParamKindString:
			if err := validateStringParam(spec, value); err != nil {
				return err
			}
		default:
			// 未知种类 fail-closed：装不下的字段不猜（docs/ARCHITECTURE.md §9.6）。
			return fmt.Errorf("%w: param %q has unknown kind %q",
				ErrInvalidParams, spec.Name, spec.Kind)
		}
	}
	return validateParamsTogether(t, values)
}

// validateStringParam 校验文本字段：非空白 + 枚举（Allowed）+ 格式（Format）。
//
// 时点的「不得为未来」需时钟，不放在这里：词典是纯判定，时钟由家族解析函数
// 显式传入（ParseGovernanceListParams），否则同一 params 的合法性随调用时刻漂移。
func validateStringParam(spec ParamSpec, raw json.RawMessage) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return fmt.Errorf("%w: param %q must be a string", ErrInvalidParams, spec.Name)
	}
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%w: param %q must not be blank", ErrInvalidParams, spec.Name)
	}
	if len(spec.Allowed) > 0 && !slices.Contains(spec.Allowed, s) {
		return fmt.Errorf("%w: param %q (%q) must be one of %v",
			ErrInvalidParams, spec.Name, s, spec.Allowed)
	}
	switch spec.Format {
	case ParamFormatNone:
		return nil
	case ParamFormatSHA256Hex:
		if !sha256HexPattern.MatchString(s) {
			return fmt.Errorf("%w: param %q must be 64 lowercase hex characters (sha256)",
				ErrInvalidParams, spec.Name)
		}
	case ParamFormatRFC3339:
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			return fmt.Errorf("%w: param %q must be an RFC3339 timestamp: %v",
				ErrInvalidParams, spec.Name, err)
		}
	default:
		return fmt.Errorf("%w: param %q has unknown format %q",
			ErrInvalidParams, spec.Name, spec.Format)
	}
	return nil
}

// rejectUnknownParamKeys 是**读侧**的全部校验：只拒词典外的键名。
//
// 与写侧的差别是刻意的：读侧**不**重校必填与取值域——历史快照是按当年的词典写入的，
// 拿今天的取值域去卡它会让钉住的历史 `risk_rules_hash` 不可读（docs/dataflow.md §4
// 不变量 8）。词典的演进纪律因此是「只增不删、不改单位口径」：加键不影响历史，
// 删键 / 改名 / 改单位 = 换域标签（docs/db-schema.md §7）。
func rejectUnknownParamKeys(t RuleType, rawParams json.RawMessage) error {
	// parameter_bounds 的键集同样归 contracts：只做 strict 解码拒未知键，
	// **不**重校取值域（历史快照按当年边界写入，重校会让历史 hash 不可读）。
	if t == RuleTypeParameterBounds {
		return rejectUnknownBoundsKeys(rawParams)
	}
	specs, ok := paramSpecs(t)
	if !ok {
		return fmt.Errorf("%w: %q", ErrInvalidRuleType, t)
	}
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(rawParams))
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("%w: params must be a JSON object: %v", ErrInvalidParams, err)
	}
	for key := range raw {
		known := false
		for _, spec := range specs {
			if spec.Name == key {
				known = true
				break
			}
		}
		if !known {
			return fmt.Errorf("%w: unknown param %q for rule type %q", ErrInvalidParams, key, t)
		}
	}
	return nil
}

// parseParamValue 把单个字段解析成 float64 并按词典校验类型与取值域。
func parseParamValue(spec ParamSpec, raw json.RawMessage) (float64, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var num json.Number
	if err := dec.Decode(&num); err != nil {
		return 0, fmt.Errorf("%w: param %q must be a number", ErrInvalidParams, spec.Name)
	}
	v, err := strconv.ParseFloat(num.String(), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%w: param %q must be a finite number", ErrInvalidParams, spec.Name)
	}
	if spec.Kind == ParamKindInt && v != math.Trunc(v) {
		return 0, fmt.Errorf("%w: param %q must be an integer", ErrInvalidParams, spec.Name)
	}
	if belowMin(v, spec) || aboveMax(v, spec) {
		return 0, fmt.Errorf("%w: param %q (%v) is outside its domain %s",
			ErrInvalidParams, spec.Name, v, spec.domain())
	}
	return v, nil
}

func belowMin(v float64, spec ParamSpec) bool {
	if spec.MinExclusive {
		return v <= spec.Min
	}
	return v < spec.Min
}

func aboveMax(v float64, spec ParamSpec) bool {
	if spec.Max == 0 {
		return false
	}
	if spec.MaxExclusive {
		return v >= spec.Max
	}
	return v > spec.Max
}

// domain 把取值域渲染成人读区间（错误信息与文档同字）。
func (s ParamSpec) domain() string {
	left, right := "[", "]"
	if s.MinExclusive {
		left = "("
	}
	if s.Max == 0 {
		return fmt.Sprintf("%s%v,+∞)", left, s.Min)
	}
	if s.MaxExclusive {
		right = ")"
	}
	return fmt.Sprintf("%s%v,%v%s", left, s.Min, s.Max, right)
}

// validateParamsTogether 是跨字段约束：单字段各自合法、合起来仍可能矛盾。
func validateParamsTogether(t RuleType, values map[string]float64) error {
	switch t {
	case RuleTypePositionSizing:
		maxW, hasMax := values["max_position_weight"]
		minW, hasMin := values["min_position_weight"]
		if hasMax && hasMin && minW > maxW {
			return fmt.Errorf("%w: min_position_weight (%v) must not exceed max_position_weight (%v)",
				ErrInvalidParams, minW, maxW)
		}
	case RuleTypeRegime:
		fast, hasFast := values["fast_ma_period"]
		slow, hasSlow := values["slow_ma_period"]
		if hasFast && hasSlow && fast >= slow {
			return fmt.Errorf("%w: fast_ma_period (%v) must be less than slow_ma_period (%v)",
				ErrInvalidParams, fast, slow)
		}
	}
	return nil
}

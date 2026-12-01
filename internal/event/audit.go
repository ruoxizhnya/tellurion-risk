// V-35.P6（I-V35.P6 的 risk 侧腿）：冷静期冻结 / 解除 / 换手预算的**审计事件**。
//
// 落点选择（为什么不开新列）：`risk.events` 已有 `payload` (JSONB) + `raw` (审计原文)，
// 事件又按 (run_id, order_id, event_seq) 幂等去重。审计事件用 `payload.kind` 表达类型，
// 读侧可按 JSONB 过滤；为**一个类型字段**单开一次迁移不划算，且会与「原文必须可回放」
// 的口径重复。代价是校验必须在这里做足：**缺关键字段的事件在入口就拒**，不留半截审计。
//
// 事件挂在某张单上（`order_id` 必填，见 `Event.Validate`）是有意的：冻结由某个止损成交
// 触发、预算由某次下单检查触发、解除由某次人工操作触发——都能指到具体单，审计才追得下去。
package event

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 审计事件类型（`payload.kind` 的取值域）。
const (
	// AuditKindCooldownFreeze 冷静期冻结：某键进入冷却。
	AuditKindCooldownFreeze = "cooldown_freeze"
	// AuditKindCooldownRelease 冷静期解除（到期自动解除与人工提前解除都记这一条，靠 reason 区分）。
	AuditKindCooldownRelease = "cooldown_release"
	// AuditKindTurnoverBudget 换手预算检查：一次下单在日度预算下的裁决。
	AuditKindTurnoverBudget = "turnover_budget"

	// AuditKindRegimeIdentified 必亏环境识别（I-V38.P6）：某一期被判定为失败环境，
	// 必须点名命中的特征与阈值集版本——只写「识别了」在事后无法复核是哪套阈值判的。
	AuditKindRegimeIdentified = "regime_identified"
	// AuditKindRegimeSwitch 休眠/唤醒切换（I-V38.P6）：from 与 to 必须不同，
	// 且 confirmed_periods 必须给（切换靠连续确认，不给确认期数就分不清「确认够了」还是「抖了一下」）。
	AuditKindRegimeSwitch = "regime_switch"
	// AuditKindRegimeCostThreshold 成本门槛裁决（I-V38.P6）：成本高到吃掉边际时，
	// 该期是否仍允许下单。它必须留痕，否则「拦了但没记」与「没拦」在事后不可区分。
	AuditKindRegimeCostThreshold = "regime_cost_threshold"
)

// auditEnvelope 只用来读 `payload.kind`；其余字段按类型各自解码。
type auditEnvelope struct {
	Kind string `json:"kind"`
}

// cooldownFreezePayload 冻结事件的必填形状。
type cooldownFreezePayload struct {
	// Key 是冷却键（scope 为 global 时为 "*"，symbol/strategy 时为对应键）。
	Key string `json:"key"`
	// Until 是解冻 tick（逻辑 tick，含半开区间上界：`now >= until` 即放行）。
	Until *int `json:"until"`
	// Window 是冷却窗口长度（tick 数，>=1）。
	Window *int `json:"window"`
	// Trigger 是触发来源（由 core 定义词表，如 consecutive_stoploss / breaker / manual）；
	// 本仓只要求「有出处」，不替 core 锁死词汇。
	Trigger string `json:"trigger"`
}

// cooldownReleasePayload 解除事件的必填形状：无理由不得解除（与 `Breaker.Release` 同口径）。
type cooldownReleasePayload struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// turnoverBudgetPayload 预算事件的必填形状。
type turnoverBudgetPayload struct {
	// AsOf 是预算所属交易日（YYYY-MM-DD）。
	AsOf string `json:"as_of"`
	// Budget 是当日预算（权益比例，(0,1]）。
	Budget *float64 `json:"budget"`
	// Used 是本次检查后已用额度（可超过 Budget —— 那是要留痕的违约事实，不是校验错误）。
	Used *float64 `json:"used"`
	// Decision 是裁决（由 core 定义词表，如 allow / degrade / reject）。
	Decision string `json:"decision"`
}

// validateAuditPayload 校验 `payload.kind` 的审计事件；无 kind 的旧事件原样放行。
//
// 未知 kind = 拒收（fail-closed）：把认不出的审计事件静默入库，等于给后人留一条
// 「看起来像审计、实际意义不明」的行。
func (e Event) validateAuditPayload() error {
	if len(e.Payload) == 0 {
		return nil
	}
	var env auditEnvelope
	if err := json.Unmarshal(e.Payload, &env); err != nil {
		return fmt.Errorf("%w: payload is not a JSON object", ErrInvalidParams)
	}
	if env.Kind == "" {
		return nil
	}
	return ValidateAuditPayload(e.Payload)
}

// ValidateAuditPayload 是审计 payload 的**独立校验入口**（`payload.kind` 必填）。
//
// 单独导出是因为生产侧（`internal/rule` 的必亏环境规则）在**发出**审计前就要自检，
// 不能等到回传落库才发现形状不对；两处（发出前 / 入库前）用同一份校验，
// 避免「本地能发、服务端拒收」的分歧。
func ValidateAuditPayload(raw json.RawMessage) error {
	var env auditEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("%w: payload is not a JSON object", ErrInvalidParams)
	}
	switch env.Kind {
	case AuditKindCooldownFreeze:
		return validateFreezePayload(raw)
	case AuditKindCooldownRelease:
		return validateReleasePayload(raw)
	case AuditKindTurnoverBudget:
		return validateBudgetPayload(raw)
	case AuditKindRegimeIdentified:
		return validateRegimeIdentifiedPayload(raw)
	case AuditKindRegimeSwitch:
		return validateRegimeSwitchPayload(raw)
	case AuditKindRegimeCostThreshold:
		return validateRegimeCostThresholdPayload(raw)
	case "":
		return fmt.Errorf("%w: 审计 payload 缺少 kind", ErrInvalidParams)
	default:
		return fmt.Errorf("%w: 未知审计事件 kind %q（只接受 %s / %s / %s / %s / %s / %s）",
			ErrInvalidParams, env.Kind, AuditKindCooldownFreeze, AuditKindCooldownRelease,
			AuditKindTurnoverBudget, AuditKindRegimeIdentified, AuditKindRegimeSwitch,
			AuditKindRegimeCostThreshold)
	}
}

func validateFreezePayload(raw json.RawMessage) error {
	var p cooldownFreezePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("%w: %s payload is malformed: %v", ErrInvalidParams, AuditKindCooldownFreeze, err)
	}
	if strings.TrimSpace(p.Key) == "" {
		return fmt.Errorf("%w: %s 缺少 key（冻结了哪个键必须写清）", ErrInvalidParams, AuditKindCooldownFreeze)
	}
	if p.Until == nil {
		return fmt.Errorf("%w: %s 缺少 until（没有解冻时刻的冻结等于永不解除）", ErrInvalidParams, AuditKindCooldownFreeze)
	}
	if *p.Until < 0 {
		return fmt.Errorf("%w: %s 的 until 不得为负，得到 %d", ErrInvalidParams, AuditKindCooldownFreeze, *p.Until)
	}
	if p.Window == nil || *p.Window < 1 {
		return fmt.Errorf("%w: %s 需要 window >= 1（窗口为 0 或缺失等于没有冷静期）", ErrInvalidParams, AuditKindCooldownFreeze)
	}
	if strings.TrimSpace(p.Trigger) == "" {
		return fmt.Errorf("%w: %s 缺少 trigger（由哪种触发冻结必须可追）", ErrInvalidParams, AuditKindCooldownFreeze)
	}
	return nil
}

func validateReleasePayload(raw json.RawMessage) error {
	var p cooldownReleasePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("%w: %s payload is malformed: %v", ErrInvalidParams, AuditKindCooldownRelease, err)
	}
	if strings.TrimSpace(p.Key) == "" {
		return fmt.Errorf("%w: %s 缺少 key", ErrInvalidParams, AuditKindCooldownRelease)
	}
	if strings.TrimSpace(p.Reason) == "" {
		return fmt.Errorf("%w: %s 缺少 reason（无理由不得解除）", ErrInvalidParams, AuditKindCooldownRelease)
	}
	return nil
}

func validateBudgetPayload(raw json.RawMessage) error {
	var p turnoverBudgetPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("%w: %s payload is malformed: %v", ErrInvalidParams, AuditKindTurnoverBudget, err)
	}
	if _, err := time.Parse("2006-01-02", strings.TrimSpace(p.AsOf)); err != nil {
		return fmt.Errorf("%w: %s 的 as_of 必须是 YYYY-MM-DD，得到 %q", ErrInvalidParams, AuditKindTurnoverBudget, p.AsOf)
	}
	if p.Budget == nil || *p.Budget <= 0 {
		return fmt.Errorf("%w: %s 需要 budget > 0（没有预算的检查不构成审计）", ErrInvalidParams, AuditKindTurnoverBudget)
	}
	if p.Used == nil || *p.Used < 0 {
		return fmt.Errorf("%w: %s 需要 used >= 0", ErrInvalidParams, AuditKindTurnoverBudget)
	}
	if strings.TrimSpace(p.Decision) == "" {
		return fmt.Errorf("%w: %s 缺少 decision（放行 / 降级 / 拒绝必须留痕）", ErrInvalidParams, AuditKindTurnoverBudget)
	}
	return nil
}

// regimeIdentifiedPayload 识别事件的必填形状（I-V38.P6）。
type regimeIdentifiedPayload struct {
	Period              *int     `json:"period"`
	ThresholdSetVersion string   `json:"threshold_set_version"`
	Features            []string `json:"features"`
	Unavailable         []string `json:"unavailable,omitempty"`
}

// regimeSwitchPayload 休眠/唤醒切换的必填形状。
type regimeSwitchPayload struct {
	Period           *int   `json:"period"`
	From             string `json:"from"`
	To               string `json:"to"`
	ConfirmedPeriods *int   `json:"confirmed_periods"`
	Reason           string `json:"reason"`
}

// regimeCostThresholdPayload 成本门槛裁决的必填形状。
type regimeCostThresholdPayload struct {
	Period    *int     `json:"period"`
	Cost      *float64 `json:"cost"`
	Threshold *float64 `json:"threshold"`
	Decision  string   `json:"decision"`
}

func validateRegimeIdentifiedPayload(raw json.RawMessage) error {
	var p regimeIdentifiedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("%w: %s payload is malformed: %v", ErrInvalidParams, AuditKindRegimeIdentified, err)
	}
	if p.Period == nil || *p.Period < 0 {
		return fmt.Errorf("%w: %s 需要 period >= 0（哪一期识别的必须可定位）", ErrInvalidParams, AuditKindRegimeIdentified)
	}
	if strings.TrimSpace(p.ThresholdSetVersion) == "" {
		return fmt.Errorf("%w: %s 缺少 threshold_set_version（不点名阈值版本就无法复核是哪套阈值判的）",
			ErrInvalidParams, AuditKindRegimeIdentified)
	}
	if len(p.Features) == 0 {
		return fmt.Errorf("%w: %s 的 features 不能为空（识别必须有命中的特征作为出处）",
			ErrInvalidParams, AuditKindRegimeIdentified)
	}
	for _, feature := range p.Features {
		if strings.TrimSpace(feature) == "" {
			return fmt.Errorf("%w: %s 的 features 含空白项", ErrInvalidParams, AuditKindRegimeIdentified)
		}
	}
	return nil
}

func validateRegimeSwitchPayload(raw json.RawMessage) error {
	var p regimeSwitchPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("%w: %s payload is malformed: %v", ErrInvalidParams, AuditKindRegimeSwitch, err)
	}
	if p.Period == nil || *p.Period < 0 {
		return fmt.Errorf("%w: %s 需要 period >= 0", ErrInvalidParams, AuditKindRegimeSwitch)
	}
	if strings.TrimSpace(p.From) == "" || strings.TrimSpace(p.To) == "" {
		return fmt.Errorf("%w: %s 需要 from/to（切换前后的状态必须写清）", ErrInvalidParams, AuditKindRegimeSwitch)
	}
	if p.From == p.To {
		return fmt.Errorf("%w: %s 的 from 与 to 相同（%q）：没有切换就不是切换事件",
			ErrInvalidParams, AuditKindRegimeSwitch, p.From)
	}
	if p.To != "dormant" && p.To != "normal" {
		return fmt.Errorf("%w: %s 的 to 必须是 dormant / normal，得到 %q",
			ErrInvalidParams, AuditKindRegimeSwitch, p.To)
	}
	if p.ConfirmedPeriods == nil || *p.ConfirmedPeriods < 1 {
		return fmt.Errorf("%w: %s 需要 confirmed_periods >= 1（不给确认期数就分不清『确认够了』与『抖了一下』）",
			ErrInvalidParams, AuditKindRegimeSwitch)
	}
	if strings.TrimSpace(p.Reason) == "" {
		return fmt.Errorf("%w: %s 缺少 reason", ErrInvalidParams, AuditKindRegimeSwitch)
	}
	return nil
}

func validateRegimeCostThresholdPayload(raw json.RawMessage) error {
	var p regimeCostThresholdPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("%w: %s payload is malformed: %v", ErrInvalidParams, AuditKindRegimeCostThreshold, err)
	}
	if p.Period == nil || *p.Period < 0 {
		return fmt.Errorf("%w: %s 需要 period >= 0", ErrInvalidParams, AuditKindRegimeCostThreshold)
	}
	if p.Cost == nil || *p.Cost < 0 {
		return fmt.Errorf("%w: %s 需要 cost >= 0", ErrInvalidParams, AuditKindRegimeCostThreshold)
	}
	if p.Threshold == nil || *p.Threshold <= 0 {
		return fmt.Errorf("%w: %s 需要 threshold > 0（门槛为 0 等于没有门槛）",
			ErrInvalidParams, AuditKindRegimeCostThreshold)
	}
	if strings.TrimSpace(p.Decision) == "" {
		return fmt.Errorf("%w: %s 缺少 decision（放行 / 拒绝必须留痕）",
			ErrInvalidParams, AuditKindRegimeCostThreshold)
	}
	return nil
}

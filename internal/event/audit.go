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
	switch env.Kind {
	case "":
		return nil
	case AuditKindCooldownFreeze:
		return validateFreezePayload(e.Payload)
	case AuditKindCooldownRelease:
		return validateReleasePayload(e.Payload)
	case AuditKindTurnoverBudget:
		return validateBudgetPayload(e.Payload)
	default:
		return fmt.Errorf("%w: 未知审计事件 kind %q（只接受 %s / %s / %s）",
			ErrInvalidParams, env.Kind, AuditKindCooldownFreeze, AuditKindCooldownRelease, AuditKindTurnoverBudget)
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

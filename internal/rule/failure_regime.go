package rule

// I-V38.P2（E-V38-1 / E-V38-2 的 risk 腿）：必亏环境识别的规则与阈值登记。
//
// 边界：识别算法在研究仓（analytics `failure_regime_study.go`，I-V38.P3），
// 滞后确认与影子记录在 core（I-V38.P4/P5）。本文件只回答两件事：
//   - **阈值从哪来**：只能来自已登记的阈值集，且必须与快照 `parameter_bounds`
//     的 `bounds_version` 对上——不登记就是不启用，绝不拿代码里的常数顶上；
//   - **状态切换怎么留痕**：识别 / 休眠 / 唤醒 / 成本门槛各发一条审计 payload，
//     形状由 `internal/event` 唯一裁定（发出前与入库前用同一份校验）。
//
// 为什么不用默认值：必亏环境的阈值决定「什么时候把策略停掉」——停早了丢收益、
// 停晚了亏钱。一个没经过 OOS 校准的常数被当成默认值，等于让「没人登记」这件事
// 在生产里表现为「有阈值」，事后复盘连是哪套数都指不出来。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"tellurion-risk/internal/event"
)

// 状态词表（`regime_switch` 审计的 from/to 取值域，两处必须一致）。
const (
	// FailureRegimeStateNormal 正常态：允许开仓。
	FailureRegimeStateNormal = "normal"
	// FailureRegimeStateDormant 休眠态：只记影子，不落真单。
	FailureRegimeStateDormant = "dormant"
)

// 阈值集的校准状态（决定它能否被启用）。
const (
	// FailureRegimeCalibrationSynthetic 阈值来自合成夹具研究：只能用于研究回放与演练，
	// **不得**启用实盘休眠（在真实数据上停策略是钱的事）。
	FailureRegimeCalibrationSynthetic = "synthetic_fixture"
	// FailureRegimeCalibrationOOS 阈值来自真实数据 OOS 校准：可启用。
	FailureRegimeCalibrationOOS = "oos_calibrated"
)

// FailureRegimeThresholds 是一套已登记的阈值内容。
//
// 方向是写死的（不是每套阈值可配的）：波动 / 相关性 / 成本「越高越糟」，
// 流动性 / 趋势「越低越糟」。允许按套改方向就等于允许把「高波动」配成利好。
type FailureRegimeThresholds struct {
	// Volatility 年化波动下限：>= 即高波动。
	Volatility float64
	// Correlation 横截面相关性下限：>= 即拥挤。
	Correlation float64
	// Liquidity 日均成交额下限：<= 即流动性不足。
	Liquidity float64
	// Trend 趋势斜率下限：<= 即下行趋势。
	Trend float64
	// Cost 单边成本下限：>= 即成本吃掉边际。
	Cost float64
	// ConfirmPeriods 连续多少期满足后才进入休眠（单期抖动不得切换）。
	ConfirmPeriods int
	// DormantPeriods 休眠后连续多少期不满足才唤醒。
	DormantPeriods int
}

// failureRegimeThresholdSet 是注册表里的一条登记：阈值内容 + 绑定的边界版本 + 证据。
type failureRegimeThresholdSet struct {
	Thresholds FailureRegimeThresholds
	// BoundsVersion 必须与快照 `parameter_bounds.bounds_version` 一致：
	// 阈值与硬边界是同一份边界的两个面，各钉各的版本必然漂移。
	BoundsVersion string
	// Evidence 是登记依据（报告路径）；空 = 没有依据，不得启用。
	Evidence string
	// CalibrationStatus 见 FailureRegimeCalibration*。
	CalibrationStatus string
}

// failureRegimeThresholdRegistry 是**阈值内容的唯一来源**（版本 → 内容）。
//
// 今天只有一条登记，且状态是 `synthetic_fixture`：它来自 E-V38-1 的合成夹具研究
// （calm/stress 交替，不是市场数据），所以**只能在研究回放与测试里用**，
// `ValidateForActivation` 会拒它。要启用必须先在真实数据上做 OOS 校准，
// 产出证据并把 CalibrationStatus 改成 `oos_calibrated` —— 改一个常量不算校准。
var failureRegimeThresholdRegistry = map[string]failureRegimeThresholdSet{
	"failure.cn.fixture.v1": {
		Thresholds: FailureRegimeThresholds{
			Volatility:     0.02,
			Correlation:    0.70,
			Liquidity:      5e7,
			Trend:          -0.02,
			Cost:           0.003,
			ConfirmPeriods: 3,
			DormantPeriods: 2,
		},
		BoundsVersion:     "bounds.cn.fixture.2026-12-01",
		Evidence:          "reports/v2/E-V38-1/failure-regime.md",
		CalibrationStatus: FailureRegimeCalibrationSynthetic,
	},
}

// failureRegimeSetHash 是阈值集内容的**内容寻址 hash**（自证用）。
//
// 为什么快照里不能只写版本号：版本号是**名字**，注册表条目内容可以被原地改而名字不动
// （改代码、改配置都行）。只钉版本号时，审计拿到快照只能重建出「当时叫这个名字」，
// 重建不出「当时用的是哪套数」。所以快照必须同时带内容 hash，校验时逐字段重算内容、
// 与快照声明比对——同名版本改内容 ⇒ 必然对不上，且能报出期望值与实际值。
//
// 编码口径（改它 = 换 hash 域，全历史快照失效）：固定字段序、`\n` 连接、期望值用
// `FormatFloat('g', -1)`（可逆、无尾零）；**不含版本号本身**——版本号是键，内容 hash
// 只覆盖内容（阈值 + 绑定的 bounds_version + 证据 + 校准状态）。
const failureRegimeSetHashDomain = "tellurion.failure_regime_threshold_set.v1"

func failureRegimeSetHash(set failureRegimeThresholdSet) string {
	fields := []string{
		failureRegimeSetHashDomain,
		"volatility=" + strconv.FormatFloat(set.Thresholds.Volatility, 'g', -1, 64),
		"correlation=" + strconv.FormatFloat(set.Thresholds.Correlation, 'g', -1, 64),
		"liquidity=" + strconv.FormatFloat(set.Thresholds.Liquidity, 'g', -1, 64),
		"trend=" + strconv.FormatFloat(set.Thresholds.Trend, 'g', -1, 64),
		"cost=" + strconv.FormatFloat(set.Thresholds.Cost, 'g', -1, 64),
		"confirm_periods=" + strconv.Itoa(set.Thresholds.ConfirmPeriods),
		"dormant_periods=" + strconv.Itoa(set.Thresholds.DormantPeriods),
		"bounds_version=" + set.BoundsVersion,
		"evidence=" + set.Evidence,
		"calibration_status=" + set.CalibrationStatus,
	}
	sum := sha256.Sum256([]byte(strings.Join(fields, "\n")))
	return hex.EncodeToString(sum[:])
}

// FailureRegimeParams 是 `failure_regime` 规则引用阈值集的形状。
//
// 两个字段都是**自证锚点**（缺一不可）：
//   - `threshold_set_version` 是键（哪套阈值）；
//   - `threshold_set_hash` 是内容 hash（当时那份内容长什么样）。
//
// 仍然不允许把阈值数字写进规则 params：那会变成每份快照各带一套数，「这套数校准过没有」
// 将无处可查。数字只能来自注册表，快照只带键 + 内容 hash。
type FailureRegimeParams struct {
	ThresholdSetVersion string
	// ThresholdSetHash 是快照携带的注册表条目内容 hash（64 位小写 hex）。
	ThresholdSetHash string
	// Registered 是**解析结果携带的判定**（由注册表派生），不是快照里可自报的字段。
	Registered bool
}

// ParseFailureRegimeParams 严格解析规则 params：`threshold_set_version` 与
// `threshold_set_hash` 都必填，且 hash 必须是 64 位小写 hex。
func ParseFailureRegimeParams(raw json.RawMessage) (FailureRegimeParams, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var wire struct {
		ThresholdSetVersion string `json:"threshold_set_version"`
		ThresholdSetHash    string `json:"threshold_set_hash"`
	}
	if err := dec.Decode(&wire); err != nil {
		return FailureRegimeParams{}, fmt.Errorf("%w: failure_regime params: %v", ErrInvalidParams, err)
	}
	if dec.More() {
		return FailureRegimeParams{}, fmt.Errorf("%w: failure_regime params 有尾部多余内容", ErrInvalidParams)
	}
	if strings.TrimSpace(wire.ThresholdSetVersion) == "" {
		return FailureRegimeParams{}, fmt.Errorf(
			"%w: failure_regime 缺少 threshold_set_version：阈值必须来自已登记阈值集，不接受默认值",
			ErrInvalidParams)
	}
	if strings.TrimSpace(wire.ThresholdSetHash) == "" {
		return FailureRegimeParams{}, fmt.Errorf(
			"%w: failure_regime 缺少 threshold_set_hash：只钉版本号无法自证「当时用的是哪套阈值」",
			ErrInvalidParams)
	}
	if !sha256HexPattern.MatchString(wire.ThresholdSetHash) {
		return FailureRegimeParams{}, fmt.Errorf(
			"%w: failure_regime 的 threshold_set_hash 必须是 64 位小写 hex，得到 %q",
			ErrInvalidParams, wire.ThresholdSetHash)
	}
	p := FailureRegimeParams{
		ThresholdSetVersion: wire.ThresholdSetVersion,
		ThresholdSetHash:    wire.ThresholdSetHash,
	}
	_, p.Registered = failureRegimeThresholdRegistry[p.ThresholdSetVersion]
	return p, nil
}

// Resolve 取出阈值内容，并校验三件事：已登记、内容 hash 与快照声明一致、边界版本绑定一致。
//
// 顺序是有意的：先证「这套内容在注册表里」，再证「就是当时那份内容」，最后证
// 「与快照的硬边界同一版本」。任何一步不过都拒绝，不返回「差不多」的阈值。
func (p FailureRegimeParams) Resolve(boundsVersion string) (FailureRegimeThresholds, error) {
	set, ok := failureRegimeThresholdRegistry[p.ThresholdSetVersion]
	if !ok {
		return FailureRegimeThresholds{}, fmt.Errorf(
			"%w: failure_regime 阈值未登记，拒绝启用：threshold_set_version=%q 不在阈值注册表"+
				"（当前已登记：%s）；补法：先在真实数据上做 OOS 校准并把阈值集登记进 "+
				"internal/rule/failure_regime.go 的 failureRegimeThresholdRegistry，"+
				"登记前该规则只能停在 draft/approved，不得 active",
			ErrInvalidParams, p.ThresholdSetVersion, failureRegimeRegisteredVersions())
	}
	actual := failureRegimeSetHash(set)
	if actual != p.ThresholdSetHash {
		return FailureRegimeThresholds{}, fmt.Errorf(
			"%w: failure_regime 阈值集 %q 内容 hash 不符，拒绝使用：快照声明 %s，注册表当前内容 hash %s"+
				"（同名版本被改内容：改内容必须升版本并重新登记，不得原地改）",
			ErrInvalidParams, p.ThresholdSetVersion, p.ThresholdSetHash, actual)
	}
	if strings.TrimSpace(boundsVersion) == "" {
		return FailureRegimeThresholds{}, fmt.Errorf(
			"%w: failure_regime 需要快照 parameter_bounds 的 bounds_version 才能绑定阈值集 %q",
			ErrInvalidParams, p.ThresholdSetVersion)
	}
	if boundsVersion != set.BoundsVersion {
		return FailureRegimeThresholds{}, fmt.Errorf(
			"%w: failure_regime 阈值集 %q 绑定 bounds_version=%q，与快照 parameter_bounds 的 %q 不一致："+
				"阈值与硬边界必须同一份边界版本",
			ErrInvalidParams, p.ThresholdSetVersion, set.BoundsVersion, boundsVersion)
	}
	if set.Thresholds.ConfirmPeriods < 1 || set.Thresholds.DormantPeriods < 1 {
		return FailureRegimeThresholds{}, fmt.Errorf(
			"%w: failure_regime 阈值集 %q 的确认/唤醒期数必须 >= 1（得到 %d / %d）",
			ErrInvalidParams, p.ThresholdSetVersion, set.Thresholds.ConfirmPeriods, set.Thresholds.DormantPeriods)
	}
	return set.Thresholds, nil
}

// ValidateForActivation 是启用闸门：未登记 / 未校准 / 无证据一律拒绝（fail-closed）。
func (p FailureRegimeParams) ValidateForActivation(boundsVersion string) error {
	if _, err := p.Resolve(boundsVersion); err != nil {
		return err
	}
	set := failureRegimeThresholdRegistry[p.ThresholdSetVersion]
	if set.CalibrationStatus != FailureRegimeCalibrationOOS {
		return fmt.Errorf(
			"%w: failure_regime 阈值集 %q 的校准状态是 %q（证据 %s）：只能在研究回放与测试里用，"+
				"不得启用休眠——在真实数据上停策略必须来自真实 OOS 校准",
			ErrInvalidParams, p.ThresholdSetVersion, set.CalibrationStatus, set.Evidence)
	}
	if strings.TrimSpace(set.Evidence) == "" {
		return fmt.Errorf("%w: failure_regime 阈值集 %q 没有登记证据路径，不得启用",
			ErrInvalidParams, p.ThresholdSetVersion)
	}
	return nil
}

// failureRegimeRegisteredVersions 把注册表版本渲染成稳定顺序的文本（空集不是「未设置」）。
func failureRegimeRegisteredVersions() string {
	if len(failureRegimeThresholdRegistry) == 0 {
		return "空集（尚无任何阈值集登记）"
	}
	versions := make([]string, 0, len(failureRegimeThresholdRegistry))
	for version := range failureRegimeThresholdRegistry {
		versions = append(versions, version)
	}
	sort.Strings(versions)
	return strings.Join(versions, ", ")
}

// FailureRegimeObservation 是一次逐期观测：五个特征各带可用性（nil = 不可得）。
type FailureRegimeObservation struct {
	// Period 是逻辑期号（审计与报告用它定位，不读时钟）。
	Period      int
	Volatility  *float64
	Correlation *float64
	Liquidity   *float64
	Trend       *float64
	Cost        *float64
}

// FailureRegimeDecision 是一期的判定结果。
type FailureRegimeDecision struct {
	Period int
	// Identified 表示本期五项特征全部成立（失败环境）。
	Identified bool
	// Unavailable 是本期不可得的特征名（非空 ⇒ 本期不判为识别，也不推进任何计数）。
	Unavailable []string
	// State 是判定后的状态；Transition 非空表示本期发生了切换（dormant / wake）。
	State      string
	Transition string
	// Audits 是本期产出的审计 payload（识别 / 休眠 / 唤醒 / 成本门槛），
	// 形状由 `internal/event` 裁定，发出前已自检。
	Audits []json.RawMessage
}

// FailureRegimeRule 是必亏环境的状态机（纯内存、无 I/O、只按显式期号推进）。
type FailureRegimeRule struct {
	thresholdSetVersion string
	thresholds          FailureRegimeThresholds
	state               string
	consecutiveFailure  int
	consecutiveNormal   int
	shadowPeriods       int
}

// NewFailureRegimeRule 用**已登记且版本绑定一致**的阈值集构造规则；否则返回错误（不建对象）。
func NewFailureRegimeRule(params FailureRegimeParams, boundsVersion string) (*FailureRegimeRule, error) {
	thresholds, err := params.Resolve(boundsVersion)
	if err != nil {
		return nil, err
	}
	return &FailureRegimeRule{
		thresholdSetVersion: params.ThresholdSetVersion,
		thresholds:          thresholds,
		state:               FailureRegimeStateNormal,
	}, nil
}

// State 返回当前状态（决策路径只读这个值，不读当期观测）。
func (r *FailureRegimeRule) State() string { return r.state }

// ShadowPeriods 返回累计处于「确认期」（已识别但未达确认期数）的期数（影子记录计数）。
func (r *FailureRegimeRule) ShadowPeriods() int { return r.shadowPeriods }

// Observe 推进一期，返回判定与（发生时的）审计 payload。
//
// 计数语义：
//   - 特征不可得 ⇒ 本期不判识别、不推进失败计数，也**不**推进唤醒计数
//     （用「特征缺失」去唤醒休眠，等于让数据缺口替策略做决定）；
//   - 识别 ⇒ 连续失败 +1；未识别（特征齐全）⇒ 连续失败清零、休眠中连续正常 +1；
//   - 达到 ConfirmPeriods 才切休眠，达到 DormantPeriods 才唤醒 —— 单期抖动不切。
func (r *FailureRegimeRule) Observe(obs FailureRegimeObservation) FailureRegimeDecision {
	decision := FailureRegimeDecision{Period: obs.Period, State: r.state}
	features, unavailable := r.evaluate(obs)
	decision.Unavailable = unavailable
	if len(unavailable) > 0 {
		return decision
	}
	decision.Identified = len(features) == len(failureRegimeFeatureNames)

	if decision.Identified {
		r.consecutiveFailure++
		r.consecutiveNormal = 0
		if r.state == FailureRegimeStateNormal && r.consecutiveFailure < r.thresholds.ConfirmPeriods {
			r.shadowPeriods++
		}
		decision.Audits = append(decision.Audits, r.identifiedAudit(obs.Period, features))
		if cost := obs.Cost; cost != nil && *cost >= r.thresholds.Cost {
			decision.Audits = append(decision.Audits, r.costAudit(obs.Period, *cost))
		}
		if r.state == FailureRegimeStateNormal && r.consecutiveFailure >= r.thresholds.ConfirmPeriods {
			r.state = FailureRegimeStateDormant
			decision.Transition = FailureRegimeStateDormant
			decision.Audits = append(decision.Audits, r.switchAudit(
				obs.Period, FailureRegimeStateNormal, FailureRegimeStateDormant, r.consecutiveFailure,
				"连续 "+itoa(r.consecutiveFailure)+" 期识别为失败环境，达到确认期数"))
		}
	} else {
		r.consecutiveFailure = 0
		if r.state == FailureRegimeStateDormant {
			r.consecutiveNormal++
			if r.consecutiveNormal >= r.thresholds.DormantPeriods {
				r.state = FailureRegimeStateNormal
				decision.Transition = "wake"
				decision.Audits = append(decision.Audits, r.switchAudit(
					obs.Period, FailureRegimeStateDormant, FailureRegimeStateNormal, r.consecutiveNormal,
					"连续 "+itoa(r.consecutiveNormal)+" 期不再识别为失败环境，达到唤醒期数"))
				r.consecutiveNormal = 0
			}
		}
	}
	decision.State = r.state
	return decision
}

// failureRegimeFeatureNames 是判定必须齐备的特征（冻结顺序，审计文本与报告对拍用）。
var failureRegimeFeatureNames = []string{"volatility", "correlation", "liquidity", "trend", "cost"}

// evaluate 返回本期成立的特征名与不可得的特征名（两个列表都按冻结顺序）。
func (r *FailureRegimeRule) evaluate(obs FailureRegimeObservation) (holds, unavailable []string) {
	checks := []struct {
		name      string
		value     *float64
		threshold float64
		higherBad bool
	}{
		{"volatility", obs.Volatility, r.thresholds.Volatility, true},
		{"correlation", obs.Correlation, r.thresholds.Correlation, true},
		{"liquidity", obs.Liquidity, r.thresholds.Liquidity, false},
		{"trend", obs.Trend, r.thresholds.Trend, false},
		{"cost", obs.Cost, r.thresholds.Cost, true},
	}
	for _, check := range checks {
		if check.value == nil {
			unavailable = append(unavailable, check.name)
			continue
		}
		if check.higherBad && *check.value >= check.threshold {
			holds = append(holds, check.name)
		}
		if !check.higherBad && *check.value <= check.threshold {
			holds = append(holds, check.name)
		}
	}
	return holds, unavailable
}

// ── 审计 payload（字段名与 internal/event 的校验形状逐字一致）────────────

type regimeIdentifiedAuditPayload struct {
	Kind                string   `json:"kind"`
	Period              int      `json:"period"`
	ThresholdSetVersion string   `json:"threshold_set_version"`
	Features            []string `json:"features"`
}

type regimeSwitchAuditPayload struct {
	Kind             string `json:"kind"`
	Period           int    `json:"period"`
	From             string `json:"from"`
	To               string `json:"to"`
	ConfirmedPeriods int    `json:"confirmed_periods"`
	Reason           string `json:"reason"`
}

type regimeCostAuditPayload struct {
	Kind      string  `json:"kind"`
	Period    int     `json:"period"`
	Cost      float64 `json:"cost"`
	Threshold float64 `json:"threshold"`
	Decision  string  `json:"decision"`
}

func (r *FailureRegimeRule) identifiedAudit(period int, features []string) json.RawMessage {
	return mustAudit(regimeIdentifiedAuditPayload{
		Kind:                event.AuditKindRegimeIdentified,
		Period:              period,
		ThresholdSetVersion: r.thresholdSetVersion,
		Features:            append([]string(nil), features...),
	})
}

func (r *FailureRegimeRule) switchAudit(period int, from, to string, confirmed int, reason string) json.RawMessage {
	return mustAudit(regimeSwitchAuditPayload{
		Kind:             event.AuditKindRegimeSwitch,
		Period:           period,
		From:             from,
		To:               to,
		ConfirmedPeriods: confirmed,
		Reason:           reason,
	})
}

func (r *FailureRegimeRule) costAudit(period int, cost float64) json.RawMessage {
	return mustAudit(regimeCostAuditPayload{
		Kind:      event.AuditKindRegimeCostThreshold,
		Period:    period,
		Cost:      cost,
		Threshold: r.thresholds.Cost,
		Decision:  "reject_new_entries",
	})
}

// mustAudit 序列化并**就地自检**：发不出去的审计不许进入决策结果。
func mustAudit(payload any) json.RawMessage {
	raw, err := json.Marshal(payload)
	if err != nil {
		panic("failure_regime: 审计 payload 无法序列化: " + err.Error())
	}
	if err := event.ValidateAuditPayload(raw); err != nil {
		panic("failure_regime: 审计 payload 未通过 event 形状校验: " + err.Error())
	}
	return raw
}

func itoa(v int) string { return fmt.Sprintf("%d", v) }

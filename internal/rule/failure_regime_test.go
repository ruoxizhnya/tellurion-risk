package rule

// I-V38.P2（E-V38-1 / E-V38-2 的 risk 腿）的行为判据。
//
// 两件事必须被证死：
//   - 阈值未登记 / 未与 bounds_version 绑定 / 未校准 ⇒ **拒绝**，且不构造规则对象
//     （没有对象就没有默认值可以顶上）；
//   - 休眠与唤醒各留一条可被 `internal/event` 校验的审计，单期抖动不切换。

import (
	"encoding/json"
	"strings"
	"testing"

	"tellurion-risk/internal/event"
)

const testFailureRegimeBounds = "bounds.cn.fixture.2026-12-01"

func failureObservation(period int, vol, corr, liq, trend, cost float64) FailureRegimeObservation {
	return FailureRegimeObservation{
		Period:      period,
		Volatility:  floatPtr(vol),
		Correlation: floatPtr(corr),
		Liquidity:   floatPtr(liq),
		Trend:       floatPtr(trend),
		Cost:        floatPtr(cost),
	}
}

func floatPtr(v float64) *float64 { return &v }

// failureCalmObservation 是「五个特征都不成立」的一期（正常环境）。
func failureCalmObservation(period int) FailureRegimeObservation {
	return failureObservation(period, 0.01, 0.3, 2e8, 0.01, 0.001)
}

// failureStressObservation 是「五个特征全部成立」的一期（失败环境）。
func failureStressObservation(period int) FailureRegimeObservation {
	return failureObservation(period, 0.03, 0.85, 1e7, -0.05, 0.005)
}

// failureRegimeFixtureSetHash 是 `failure.cn.fixture.v1` 的内容 hash。
//
// 写死成 golden 是刻意的：它同时钉住「编码口径」与「快照里那一串值」。
// 编码口径一改（字段序、浮点格式、域标签），这里必红，而不必等到某份历史快照
// 在别的环境里校验失败才发现 hash 不可复现。
const failureRegimeFixtureSetHash = "89a99518f8e86f8cb437ab69444477910453725bb78a3e7176364499d8f6c260"

// failureRegimeParamsJSON 是「引用已登记阈值集」的合法 params（版本 + 内容 hash）。
func failureRegimeParamsJSON() string {
	return `{"threshold_set_version":"failure.cn.fixture.v1","threshold_set_hash":"` +
		failureRegimeFixtureSetHash + `"}`
}

func mustFailureRule(t *testing.T) *FailureRegimeRule {
	t.Helper()
	params, err := ParseFailureRegimeParams(json.RawMessage(failureRegimeParamsJSON()))
	if err != nil {
		t.Fatalf("ParseFailureRegimeParams: %v", err)
	}
	rule, err := NewFailureRegimeRule(params, testFailureRegimeBounds)
	if err != nil {
		t.Fatalf("NewFailureRegimeRule: %v", err)
	}
	return rule
}

// TestFailureRegimeRule 覆盖「阈值未登记拒绝」与「休眠/唤醒留审计」两条判据。
func TestFailureRegimeRule(t *testing.T) {
	// ① 阈值未登记 ⇒ 拒绝，且不留任何默认值入口。
	unregistered, err := ParseFailureRegimeParams(
		json.RawMessage(`{"threshold_set_version":"failure.cn.not_registered.v1","threshold_set_hash":"` +
			failureRegimeFixtureSetHash + `"}`))
	if err != nil {
		t.Fatalf("解析未登记版本不该报错（登记判定在 Resolve）: %v", err)
	}
	if unregistered.Registered {
		t.Fatal("未登记版本被标成已登记")
	}
	rule, err := NewFailureRegimeRule(unregistered, testFailureRegimeBounds)
	if err == nil {
		t.Fatal("阈值未登记必须拒绝构造规则")
	}
	if rule != nil {
		t.Fatal("拒绝时不得返回规则对象（否则默认值就有了落点）")
	}
	if !strings.Contains(err.Error(), "阈值未登记") ||
		!strings.Contains(err.Error(), "failure.cn.fixture.v1") {
		t.Fatalf("拒绝文本未点名未登记与已登记版本：%v", err)
	}

	// ② 缺 threshold_set_version / 缺内容 hash / 多写阈值数字 ⇒ 一律拒。
	if _, err := ParseFailureRegimeParams(json.RawMessage(`{}`)); err == nil {
		t.Fatal("缺 threshold_set_version 必须拒绝")
	}
	if _, err := ParseFailureRegimeParams(
		json.RawMessage(`{"threshold_set_version":"failure.cn.fixture.v1"}`)); err == nil ||
		!strings.Contains(err.Error(), "threshold_set_hash") {
		t.Fatalf("缺内容 hash 必须拒绝并点名：%v", err)
	}
	if _, err := ParseFailureRegimeParams(
		json.RawMessage(`{"threshold_set_version":"failure.cn.fixture.v1","threshold_set_hash":"abc"}`)); err == nil {
		t.Fatal("内容 hash 不是 64 位 hex 必须拒绝")
	}
	if _, err := ParseFailureRegimeParams(
		json.RawMessage(`{"threshold_set_version":"failure.cn.fixture.v1","threshold_set_hash":"` +
			failureRegimeFixtureSetHash + `","volatility":0.9}`)); err == nil {
		t.Fatal("在规则 params 里自带阈值数字必须拒绝")
	}

	// ③ 版本绑定：与快照 parameter_bounds 的 bounds_version 不一致 ⇒ 拒。
	registered, err := ParseFailureRegimeParams(json.RawMessage(failureRegimeParamsJSON()))
	if err != nil {
		t.Fatalf("ParseFailureRegimeParams: %v", err)
	}
	if _, err := NewFailureRegimeRule(registered, "bounds.other.2026-12-01"); err == nil ||
		!strings.Contains(err.Error(), "bounds.cn.fixture.2026-12-01") {
		t.Fatalf("边界版本不一致必须拒绝并点名两个版本：%v", err)
	}

	// ④ 合成夹具阈值不得启用休眠（证据是合成研究，不是真实 OOS 校准）。
	activationErr := registered.ValidateForActivation(testFailureRegimeBounds)
	if activationErr == nil {
		t.Fatal("synthetic_fixture 阈值集不得通过启用闸")
	}
	if !strings.Contains(activationErr.Error(), FailureRegimeCalibrationSynthetic) ||
		!strings.Contains(activationErr.Error(), "不得启用休眠") {
		t.Fatalf("启用拒绝未点名校准状态：%v", activationErr)
	}

	// ⑤ 连续确认：前两期只进影子计数，第三期才休眠，且休眠审计可被 event 校验。
	dormantRule := mustFailureRule(t)
	if dormantRule.State() != FailureRegimeStateNormal {
		t.Fatalf("初始状态 = %q, want normal", dormantRule.State())
	}
	first := dormantRule.Observe(failureStressObservation(10))
	if first.Transition != "" || dormantRule.State() != FailureRegimeStateNormal {
		t.Fatalf("第 1 期不得切换：%+v", first)
	}
	if !first.Identified {
		t.Fatalf("第 1 期应识别为失败环境：%+v", first)
	}
	if dormantRule.ShadowPeriods() != 1 {
		t.Fatalf("影子期数 = %d, want 1", dormantRule.ShadowPeriods())
	}
	second := dormantRule.Observe(failureStressObservation(11))
	if second.Transition != "" || dormantRule.ShadowPeriods() != 2 {
		t.Fatalf("第 2 期不得切换（影子=%d）：%+v", dormantRule.ShadowPeriods(), second)
	}
	third := dormantRule.Observe(failureStressObservation(12))
	if third.Transition != FailureRegimeStateDormant || dormantRule.State() != FailureRegimeStateDormant {
		t.Fatalf("第 3 期必须进入休眠：%+v", third)
	}
	assertAuditKinds(t, third.Audits, event.AuditKindRegimeIdentified, event.AuditKindRegimeCostThreshold,
		event.AuditKindRegimeSwitch)
	switchAudit := findAudit(t, third.Audits, event.AuditKindRegimeSwitch)
	var switchPayload struct {
		From             string `json:"from"`
		To               string `json:"to"`
		ConfirmedPeriods int    `json:"confirmed_periods"`
	}
	if err := json.Unmarshal(switchAudit, &switchPayload); err != nil {
		t.Fatalf("休眠审计解码失败: %v", err)
	}
	if switchPayload.From != FailureRegimeStateNormal || switchPayload.To != FailureRegimeStateDormant ||
		switchPayload.ConfirmedPeriods != 3 {
		t.Fatalf("休眠审计内容不对：%+v", switchPayload)
	}

	// ⑥ 唤醒：连续 DormantPeriods(=2) 期不识别才唤醒，第一期只计数。
	wakeFirst := dormantRule.Observe(failureCalmObservation(13))
	if wakeFirst.Transition != "" || dormantRule.State() != FailureRegimeStateDormant {
		t.Fatalf("第 1 期正常不得立刻唤醒：%+v", wakeFirst)
	}
	if len(wakeFirst.Audits) != 0 {
		t.Fatalf("未识别期不该产生识别/成本审计：%v", wakeFirst.Audits)
	}
	wakeSecond := dormantRule.Observe(failureCalmObservation(14))
	if wakeSecond.Transition != "wake" || dormantRule.State() != FailureRegimeStateNormal {
		t.Fatalf("第 2 期正常必须唤醒：%+v", wakeSecond)
	}
	wakeAudit := findAudit(t, wakeSecond.Audits, event.AuditKindRegimeSwitch)
	var wakePayload struct {
		From             string `json:"from"`
		To               string `json:"to"`
		ConfirmedPeriods int    `json:"confirmed_periods"`
	}
	if err := json.Unmarshal(wakeAudit, &wakePayload); err != nil {
		t.Fatalf("唤醒审计解码失败: %v", err)
	}
	if wakePayload.From != FailureRegimeStateDormant || wakePayload.To != FailureRegimeStateNormal ||
		wakePayload.ConfirmedPeriods != 2 {
		t.Fatalf("唤醒审计内容不对：%+v", wakePayload)
	}

	// ⑦ 单期抖动不得切换：stress/calm 交替 10 期，状态必须仍是 normal。
	jitter := mustFailureRule(t)
	for period := 0; period < 10; period++ {
		obs := failureCalmObservation(period)
		if period%2 == 0 {
			obs = failureStressObservation(period)
		}
		if decision := jitter.Observe(obs); decision.Transition != "" {
			t.Fatalf("第 %d 期单期抖动触发了切换：%+v", period, decision)
		}
	}
	if jitter.State() != FailureRegimeStateNormal {
		t.Fatalf("抖动后状态 = %q, want normal", jitter.State())
	}

	// ⑧ 特征不可得：本期不判识别、不推进计数、不切换，并点名缺哪个特征。
	gap := mustFailureRule(t)
	gap.Observe(failureStressObservation(0))
	gap.Observe(failureStressObservation(1))
	missingCost := failureStressObservation(2)
	missingCost.Cost = nil
	gapDecision := gap.Observe(missingCost)
	if gapDecision.Identified {
		t.Fatal("特征不可得时不得判为识别（不许拿默认值补齐）")
	}
	if len(gapDecision.Unavailable) != 1 || gapDecision.Unavailable[0] != "cost" {
		t.Fatalf("不可得特征未点名：%v", gapDecision.Unavailable)
	}
	if gapDecision.Transition != "" || gap.State() != FailureRegimeStateNormal {
		t.Fatalf("特征缺失不得驱动切换：%+v", gapDecision)
	}
	if gap.ShadowPeriods() != 2 {
		t.Fatalf("特征缺失不得改动影子计数：%d", gap.ShadowPeriods())
	}
	if decision := gap.Observe(failureStressObservation(3)); decision.Transition != FailureRegimeStateDormant {
		t.Fatalf("缺一期不擦掉已累积的确认：%+v", decision)
	}
}

// TestFailureRegimeThresholdSetSelfProof 是快照自证判据：版本号相同但注册表内容被改
// （哪怕版本号没动）⇒ 校验必须拒，并同时报出快照声明的 hash 与实际内容 hash。
func TestFailureRegimeThresholdSetSelfProof(t *testing.T) {
	set := failureRegimeThresholdRegistry["failure.cn.fixture.v1"]
	if got := failureRegimeSetHash(set); got != failureRegimeFixtureSetHash {
		t.Fatalf("注册表条目内容 hash = %s, want golden %s（编码口径或登记内容变了）",
			got, failureRegimeFixtureSetHash)
	}

	// 同名版本原地改内容：旧快照（带旧 hash）必须校验失败。
	original := set
	defer func() { failureRegimeThresholdRegistry["failure.cn.fixture.v1"] = original }()
	tampered := original
	tampered.Thresholds.Volatility = 0.021
	failureRegimeThresholdRegistry["failure.cn.fixture.v1"] = tampered

	params, err := ParseFailureRegimeParams(json.RawMessage(failureRegimeParamsJSON()))
	if err != nil {
		t.Fatalf("解析合法 params: %v", err)
	}
	_, err = NewFailureRegimeRule(params, testFailureRegimeBounds)
	if err == nil {
		t.Fatal("同名版本内容被改后必须拒绝构造规则")
	}
	actual := failureRegimeSetHash(tampered)
	if actual == failureRegimeFixtureSetHash {
		t.Fatal("改内容后 hash 必须变化（否则自证形同虚设）")
	}
	if !strings.Contains(err.Error(), failureRegimeFixtureSetHash) {
		t.Fatalf("拒绝文本未报出期望 hash：%v", err)
	}
	if !strings.Contains(err.Error(), actual) {
		t.Fatalf("拒绝文本未报出实际 hash：%v", err)
	}
	if !strings.Contains(err.Error(), "内容 hash 不符") {
		t.Fatalf("拒绝文本未点名原因：%v", err)
	}

	// 证据路径与校准状态属于「条目内容」：只改这两项，hash 也必须变。
	evidenceChanged := original
	evidenceChanged.Evidence = "reports/v2/elsewhere.md"
	if failureRegimeSetHash(evidenceChanged) == failureRegimeFixtureSetHash {
		t.Fatal("证据路径改了 hash 必须变")
	}
	statusChanged := original
	statusChanged.CalibrationStatus = FailureRegimeCalibrationOOS
	if failureRegimeSetHash(statusChanged) == failureRegimeFixtureSetHash {
		t.Fatal("校准状态改了 hash 必须变")
	}
}

func assertAuditKinds(t *testing.T, audits []json.RawMessage, want ...string) {
	t.Helper()
	got := make([]string, 0, len(audits))
	for _, raw := range audits {
		var envelope struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatalf("审计 payload 不是 JSON：%s", raw)
		}
		got = append(got, envelope.Kind)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("审计种类 = %v, want %v", got, want)
	}
}

func findAudit(t *testing.T, audits []json.RawMessage, kind string) json.RawMessage {
	t.Helper()
	for _, raw := range audits {
		var envelope struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatalf("审计 payload 不是 JSON：%s", raw)
		}
		if envelope.Kind == kind {
			return raw
		}
	}
	t.Fatalf("没找到 %s 审计：%v", kind, audits)
	return nil
}

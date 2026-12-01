package rule

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
)

// 本文件是 v2 治理黑名单（V-31 / ADR-046 D1/D4）在 risk 侧的名单模型与解析。
//
// 边界：名单**真相与审批面在 risk**；core 通过快照拿到 `list_version_hash` 与 `as_of`
// 后按哈希解析名单内容，**不**在本仓内联全量标的（ADR-046 D1、§5.1）。
// 本文件只做形状、入库校验与 PIT 生效判定，不做扫描/回测/复核（那些是 W2 的
// `I-V31.P3` / core `I-V31.P4/P5` / `I-V31.P6`）。

// SourcePolicyFailClosed 是名单源失败时唯一允许的策略：拒绝，不静默当作「无名单」。
//
// 取值域先收成单值（ADR-046 D4 已裁）：留 `source_policy` 这个字段是为了让策略
// 随快照一起被 hash 覆盖、可审计；扩出「告警后放行」之类的新值 = 改语义，须 ADR。
const SourcePolicyFailClosed = "fail_closed"

// 黑名单条目状态。`removed` 是复核/申诉后的显式移除（V-31.P6）。
// 词表由 `contracts/risk` 唯一持有（ADR-040），本仓只做别名。
const (
	BlacklistStatusActive  = contractsrisk.BlacklistStatusActive
	BlacklistStatusRemoved = contractsrisk.BlacklistStatusRemoved
)

// BlacklistEntry / BlacklistList 的形状与**内容编码**的唯一真相在 `contracts/risk`
// （ADR-040 / v0.13.0）：`list_version_hash` 的规范化（symbol 升序、时间折 UTC、
// 固定字段序）只有 `BlacklistList.Hash()` 一份实现。
//
// 本仓不再自持同形结构：两份定义各自都能编译、各自的用例都会绿，但只要字段序、
// tag 或时区表示差一位，生产方与消费方派生出的 hash 就会静默对不上。
type (
	BlacklistEntry = contractsrisk.BlacklistEntry
	BlacklistList  = contractsrisk.BlacklistList
)

// ValidateBlacklistEntry 是入库校验：缺原因 / 缺有效期 / 缺公告时间 / 缺身份字段一律拒绝入库。
//
// 公告时间是 PIT 的锚点（V-31.P5 按公告时间生效、不得用事后名单回测）：
// 没有公告时间的条目无法判定「当时可见吗」，因此入库即拒，不留「入库即生效」的口子。
//
// 刻意不校验 `AnnounceTime` 是否在 `EffectiveFrom` 之前：公告与生效之间允许有间隔，
// 强行相等会把合法数据卡掉；唯一硬约束是有效期区间非空。
func ValidateBlacklistEntry(e BlacklistEntry) error {
	if strings.TrimSpace(e.Symbol) == "" {
		return fmt.Errorf("%w: blacklist entry symbol is required", ErrInvalidParams)
	}
	if strings.TrimSpace(e.Reason) == "" {
		return fmt.Errorf("%w: blacklist entry %s reason is required", ErrInvalidParams, e.Symbol)
	}
	if strings.TrimSpace(e.Source) == "" {
		return fmt.Errorf("%w: blacklist entry %s source is required", ErrInvalidParams, e.Symbol)
	}
	if e.AnnounceTime.IsZero() {
		return fmt.Errorf("%w: blacklist entry %s announce_time is required（无公告时间无法做 PIT 判定）",
			ErrInvalidParams, e.Symbol)
	}
	if e.EffectiveFrom.IsZero() || e.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: blacklist entry %s validity window (effective_from/expires_at) is required",
			ErrInvalidParams, e.Symbol)
	}
	if !e.ExpiresAt.After(e.EffectiveFrom) {
		return fmt.Errorf("%w: blacklist entry %s expires_at must be after effective_from",
			ErrInvalidParams, e.Symbol)
	}
	if e.Status != BlacklistStatusActive && e.Status != BlacklistStatusRemoved {
		return fmt.Errorf("%w: blacklist entry %s status %q is not one of [%s %s]",
			ErrInvalidParams, e.Symbol, e.Status, BlacklistStatusActive, BlacklistStatusRemoved)
	}
	return nil
}

// BlacklistEntryActiveAt 报告某时点该条目是否生效拦截：status 为 active 且落在
// `[effective_from, expires_at)` 内。未生效 / 已过期 / 已移除都返回 false。
func BlacklistEntryActiveAt(e BlacklistEntry, t time.Time) bool {
	if e.Status != BlacklistStatusActive {
		return false
	}
	if e.EffectiveFrom.IsZero() || e.ExpiresAt.IsZero() {
		return false
	}
	return !t.Before(e.EffectiveFrom) && t.Before(e.ExpiresAt)
}

// BlacklistListHash 由名单内容派生 `list_version_hash`（64 位小写 hex）。
//
// 规范化编码（symbol 升序 / 时间折 UTC / 固定字段序 / 长度前缀帧）的唯一实现在
// `contracts/risk.BlacklistList.Hash()`（ADR-040 D2，黄金向量取自 core 现实现）。
// 本仓不另写一份：两边编码差一位就静默对不上，而各自的用例都会绿。
func BlacklistListHash(list BlacklistList) (string, error) {
	return list.Hash()
}

// VerifyBlacklistListHash 用名单内容重新派生并与声称值比对；不符即 fail-closed。
//
// 名单缺失 / 内容畸形 / hash 不符都必须显式失败，不许当成「没有名单」放过去
// （ADR-046 D4：`source_policy` 只有 fail-closed）。
func VerifyBlacklistListHash(claimed string, list BlacklistList) error {
	derived, err := BlacklistListHash(list)
	if err != nil {
		return err
	}
	if claimed != derived {
		return fmt.Errorf("%w: list %q derived %s, claimed %q",
			ErrBlacklistHashMismatch, list.ListID, derived, claimed)
	}
	return nil
}

// GovernanceListParams 是 `governance_blacklist` 家族 params 的强类型视图。
//
// 内容寻址口径：`ListVersionHash` 指向名单内容，`AsOf` 是该内容对应的快照时点；
// 二者不一致或名单缺失时消费方必须 fail-closed（ADR-046 D4）。
type GovernanceListParams struct {
	ListID          string
	ListVersionHash string
	AsOf            time.Time
	SourcePolicy    string
}

// ParseGovernanceListParams 解析并校验 `governance_blacklist` 的 params。
//
// 词典（键集合 / 必填 / 格式 / 枚举）由 params.go 唯一裁定；本函数只补两条
// 需要时钟与语义的判定：`as_of` 不得为未来（名单未生效不得提前使用），
// 未知键由词典 fail-closed 拒收。
func ParseGovernanceListParams(raw json.RawMessage, now time.Time) (GovernanceListParams, error) {
	canonical, err := canonicalParams(raw)
	if err != nil {
		return GovernanceListParams{}, err
	}
	if err := validateParams(RuleTypeGovernanceBlacklist, canonical); err != nil {
		return GovernanceListParams{}, err
	}
	var wire struct {
		ListID          string `json:"list_id"`
		ListVersionHash string `json:"list_version_hash"`
		AsOf            string `json:"as_of"`
		SourcePolicy    string `json:"source_policy"`
	}
	// 键集合与类型已由词典拒过，这里解码不会失败；不吞错，仍显式返回。
	if err := json.Unmarshal(canonical, &wire); err != nil {
		return GovernanceListParams{}, fmt.Errorf("%w: governance_blacklist params: %v", ErrInvalidParams, err)
	}
	asOf, err := time.Parse(time.RFC3339, wire.AsOf)
	if err != nil {
		return GovernanceListParams{}, fmt.Errorf("%w: governance_blacklist as_of: %v", ErrInvalidParams, err)
	}
	if asOf.After(now) {
		return GovernanceListParams{}, fmt.Errorf(
			"%w: governance_blacklist as_of %s is in the future（名单未生效不得提前使用）",
			ErrInvalidParams, asOf.Format(time.RFC3339))
	}
	return GovernanceListParams{
		ListID:          wire.ListID,
		ListVersionHash: wire.ListVersionHash,
		AsOf:            asOf,
		SourcePolicy:    wire.SourcePolicy,
	}, nil
}

package rule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Options 构造 Service。
type Options struct {
	Store Store
	// Now 可注入（测试固定时间）；零值取 time.Now。
	Now func() time.Time
}

// Service 是规则真相源的领域门面：定义 / 版本 / 审批 / 审计。
//
// 并发约定：所有写路径的「读-改-写」都在 Store.Tx 内完成（PG 下即数据库事务）。
// 不在 Service 里另加进程内互斥锁：多进程部署时锁不住别的实例
// （docs/adr/0003-pg-store-与事务边界.md）。
type Service struct {
	store Store
	now   func() time.Time
}

// New 构造 Service。
func New(opts Options) (*Service, error) {
	if opts.Store == nil {
		return nil, errors.New("rule: store is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Service{store: opts.Store, now: opts.Now}, nil
}

// CreateRequest 建规则（draft）。
type CreateRequest struct {
	RuleID      string          `json:"rule_id"`
	Scope       Scope           `json:"scope"`
	Type        RuleType        `json:"type"`
	Params      json.RawMessage `json:"params"`
	Description string          `json:"description,omitempty"`
	// Actor 不从 HTTP 体读取（`json:"-"`）：鉴权面未落（QT-50 ④），调用方不能自报身份。
	// Service 内部/将来的鉴权中间件可以直接赋值。
	Actor string `json:"-"`
}

// UpdateRequest 改规则 → 生成新 revision。
type UpdateRequest struct {
	RuleID       string          `json:"rule_id"`
	BaseRevision int             `json:"base_revision"`
	Params       json.RawMessage `json:"params"`
	// Description 为 nil 表示保持原描述（与"传空串清空"区分）。
	Description *string `json:"description,omitempty"`
	Actor       string  `json:"-"`
}

// ApproveRequest 审批并激活某个 revision。
type ApproveRequest struct {
	RuleID   string `json:"rule_id"`
	Revision int    `json:"revision"`
	Actor    string `json:"-"`
}

// RuleView 是 GET /rules 的列表项形状：head revision 的内容身份 + 规则是否有生效版本。
// Status 是 **head revision** 的状态（新建修订后 head 是 draft，即使上一条仍是 active）；
// ActiveRevision 指向当前生效的 revision（0 = 从未激活）。
type RuleView struct {
	RuleID         string   `json:"rule_id"`
	Revision       int      `json:"revision"`
	Status         Status   `json:"status"`
	VersionHash    string   `json:"version_hash"`
	Scope          Scope    `json:"scope"`
	Type           RuleType `json:"type"`
	Description    string   `json:"description,omitempty"`
	ActiveRevision int      `json:"active_revision,omitempty"`
}

// Create 建规则。幂等：同 rule_id 同内容 → 返回既有 head（created=false，HTTP 200）；
// 同 rule_id 不同内容 → ErrIdempotencyConflict（HTTP 409）。
func (s *Service) Create(ctx context.Context, req CreateRequest) (Definition, Revision, bool, error) {
	var (
		def     Definition
		rev     Revision
		created bool
	)
	err := s.store.Tx(ctx, func(st Store) error {
		var err error
		def, rev, created, err = s.create(ctx, st, req)
		return err
	})
	if err != nil {
		return Definition{}, Revision{}, false, err
	}
	return def, rev, created, nil
}

func (s *Service) create(ctx context.Context, st Store, req CreateRequest) (Definition, Revision, bool, error) {
	rev := Revision{
		RuleID:      req.RuleID,
		Revision:    1,
		Scope:       req.Scope,
		Type:        req.Type,
		Params:      append(json.RawMessage(nil), req.Params...),
		Description: req.Description,
		Status:      StatusDraft,
	}
	if err := rev.Validate(); err != nil {
		return Definition{}, Revision{}, false, err
	}
	// 词典是纯判定（不带时钟）；「as_of 不得为未来」这类相对当前时刻的约束在这里落地。
	if err := s.validateTimeSensitive(rev); err != nil {
		return Definition{}, Revision{}, false, err
	}
	hash, err := VersionHash(rev)
	if err != nil {
		return Definition{}, Revision{}, false, err
	}
	rev.VersionHash = hash
	now := s.now().UTC()
	rev.CreatedAt = now

	if existing, err := st.GetDefinition(ctx, req.RuleID); err == nil {
		head, err := st.GetRevision(ctx, req.RuleID, existing.HeadRevision)
		if err != nil {
			return Definition{}, Revision{}, false, err
		}
		if !sameContent(head, rev) {
			return Definition{}, Revision{}, false, fmt.Errorf("%w: %s", ErrIdempotencyConflict, req.RuleID)
		}
		return existing, head, false, nil
	} else if !errors.Is(err, ErrRuleNotFound) {
		return Definition{}, Revision{}, false, err
	}

	def := Definition{
		RuleID:       req.RuleID,
		Scope:        req.Scope,
		Type:         req.Type,
		Description:  req.Description,
		HeadRevision: 1,
		Status:       StatusDraft,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := st.CreateRule(ctx, def, rev); err != nil {
		return Definition{}, Revision{}, false, err
	}
	if err := s.audit(ctx, st, req.RuleID, rev.Revision, ActionCreate, req.Actor, map[string]any{
		"scope": string(rev.Scope),
		"type":  string(rev.Type),
	}); err != nil {
		return Definition{}, Revision{}, false, err
	}
	return def, rev.Clone(), true, nil
}

// Update 生成新 revision。base_revision 必须等于当前 head（防丢更新）。
func (s *Service) Update(ctx context.Context, req UpdateRequest) (Definition, Revision, error) {
	var (
		def Definition
		rev Revision
	)
	err := s.store.Tx(ctx, func(st Store) error {
		var err error
		def, rev, err = s.update(ctx, st, req)
		return err
	})
	if err != nil {
		return Definition{}, Revision{}, err
	}
	return def, rev, nil
}

func (s *Service) update(ctx context.Context, st Store, req UpdateRequest) (Definition, Revision, error) {
	def, err := st.GetDefinition(ctx, req.RuleID)
	if err != nil {
		return Definition{}, Revision{}, err
	}
	if def.HeadRevision != req.BaseRevision {
		return Definition{}, Revision{}, fmt.Errorf("%w: base %d, head %d",
			ErrRevisionConflict, req.BaseRevision, def.HeadRevision)
	}
	head, err := st.GetRevision(ctx, req.RuleID, def.HeadRevision)
	if err != nil {
		return Definition{}, Revision{}, err
	}
	description := head.Description
	if req.Description != nil {
		description = *req.Description
	}
	rev := Revision{
		RuleID:      req.RuleID,
		Revision:    head.Revision + 1,
		Scope:       head.Scope,
		Type:        head.Type,
		Params:      append(json.RawMessage(nil), req.Params...),
		Description: description,
		Status:      StatusDraft,
	}
	if err := rev.Validate(); err != nil {
		return Definition{}, Revision{}, err
	}
	// 写路径同样要过时钟判定：否则「先建一条合规的，再改成未来 as_of」就绕过了 create 的闸。
	if err := s.validateTimeSensitive(rev); err != nil {
		return Definition{}, Revision{}, err
	}
	hash, err := VersionHash(rev)
	if err != nil {
		return Definition{}, Revision{}, err
	}
	rev.VersionHash = hash
	now := s.now().UTC()
	rev.CreatedAt = now

	def.HeadRevision = rev.Revision
	// 定义级 status 只表达「当前有没有生效的 revision」：有 active 就保持 active，
	// 否则 draft。head 自己是不是 draft 由 RuleView.Status 表达（见 List）。
	// 这样 DDL 的 CHECK((status='active')=(active_revision IS NOT NULL)) 恒成立。
	if def.ActiveRevision == 0 {
		def.Status = StatusDraft
	}
	def.Description = description
	def.UpdatedAt = now
	if err := st.UpdateRule(ctx, def, rev); err != nil {
		return Definition{}, Revision{}, err
	}
	if err := s.audit(ctx, st, req.RuleID, rev.Revision, ActionUpdate, req.Actor, map[string]any{
		"base_revision": req.BaseRevision,
	}); err != nil {
		return Definition{}, Revision{}, err
	}
	return def, rev.Clone(), nil
}

// Approve 把 draft revision 激活：draft → approved → active。
// 同规则上一条 active revision 跃迁为 deprecated（撤回不是删除，历史快照仍可按 hash 复现）。
// 对同一 revision 重放是幂等的：返回同一 version_hash。
func (s *Service) Approve(ctx context.Context, req ApproveRequest) (Definition, Revision, error) {
	var (
		def Definition
		rev Revision
	)
	err := s.store.Tx(ctx, func(st Store) error {
		var err error
		def, rev, err = s.approve(ctx, st, req)
		return err
	})
	if err != nil {
		return Definition{}, Revision{}, err
	}
	return def, rev, nil
}

func (s *Service) approve(ctx context.Context, st Store, req ApproveRequest) (Definition, Revision, error) {
	def, err := st.GetDefinition(ctx, req.RuleID)
	if err != nil {
		return Definition{}, Revision{}, err
	}
	rev, err := st.GetRevision(ctx, req.RuleID, req.Revision)
	if err != nil {
		return Definition{}, Revision{}, err
	}
	// 启用闸门（V-32.P2 / ADR-046 D4）：未校准的阈值集不得被 approve 成 active。
	// 只拦「即将激活」的两态；已 active 的重放保持幂等，deprecated 仍按原错误拒绝。
	if rev.Status == StatusDraft || rev.Status == StatusApproved {
		if err := validateActivation(rev); err != nil {
			return Definition{}, Revision{}, err
		}
	}
	switch rev.Status {
	case StatusActive:
		return def, rev, nil
	case StatusApproved:
		// 上一次调用在 approved 之后中断：继续走完到 active（同一路径，不另开第二条路）。
	case StatusDraft:
		now := s.now().UTC()
		rev.Status = StatusApproved
		rev.ApprovedAt = &now
		if err := st.PutRevision(ctx, rev); err != nil {
			return Definition{}, Revision{}, err
		}
	case StatusDeprecated:
		return Definition{}, Revision{}, fmt.Errorf("%w: %s@%d is deprecated", ErrRevisionNotDraft, req.RuleID, req.Revision)
	default:
		return Definition{}, Revision{}, fmt.Errorf("%w: %s", ErrRevisionNotDraft, rev.Status)
	}

	if def.ActiveRevision > 0 && def.ActiveRevision != rev.Revision {
		prev, err := st.GetRevision(ctx, req.RuleID, def.ActiveRevision)
		if err != nil {
			return Definition{}, Revision{}, err
		}
		if prev.Status == StatusActive {
			prev.Status = StatusDeprecated
			if err := st.PutRevision(ctx, prev); err != nil {
				return Definition{}, Revision{}, err
			}
			if err := s.audit(ctx, st, req.RuleID, prev.Revision, ActionDeprecate, req.Actor, map[string]any{
				"superseded_by": rev.Revision,
			}); err != nil {
				return Definition{}, Revision{}, err
			}
		}
	}

	now := s.now().UTC()
	rev.Status = StatusActive
	rev.ApprovedAt = &now
	if err := st.PutRevision(ctx, rev); err != nil {
		return Definition{}, Revision{}, err
	}

	def.HeadRevision = rev.Revision
	def.Status = StatusActive
	def.ActiveRevision = rev.Revision
	def.UpdatedAt = now
	if err := st.UpdateRule(ctx, def, rev); err != nil {
		return Definition{}, Revision{}, err
	}
	if err := s.audit(ctx, st, req.RuleID, rev.Revision, ActionApprove, req.Actor, map[string]any{
		"version_hash": rev.VersionHash,
	}); err != nil {
		return Definition{}, Revision{}, err
	}
	return def, rev.Clone(), nil
}

// List 返回规则列表（空列表是 []，不是 nil）。
func (s *Service) List(ctx context.Context, f Filter) ([]RuleView, error) {
	defs, err := s.store.ListDefinitions(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]RuleView, 0, len(defs))
	for _, def := range defs {
		head, err := s.store.GetRevision(ctx, def.RuleID, def.HeadRevision)
		if err != nil {
			return nil, err
		}
		out = append(out, RuleView{
			RuleID:         def.RuleID,
			Revision:       def.HeadRevision,
			Status:         head.Status,
			VersionHash:    head.VersionHash,
			Scope:          def.Scope,
			Type:           def.Type,
			Description:    def.Description,
			ActiveRevision: def.ActiveRevision,
		})
	}
	return out, nil
}

// RulesetLatest 是 resolve 的唯一合法 ruleset 取值：只解析到当前生效集，不越过审批。
const RulesetLatest = "latest"

// ResolveRequest 是 run 前的规则集解析：`hash`（钉住历史快照）或 `ruleset:"latest"`
// （当前 active 集）**二选一**（docs/api-schema.md §2）。
type ResolveRequest struct {
	Hash    string `json:"hash"`
	Ruleset string `json:"ruleset"`
}

// Resolve 把 run 前引用解析成快照。
//
//   - pinned hash：按 hash 取；不存在 → ErrSnapshotNotFound，**不回退 latest**
//     （拿不到就拒绝开跑，不许用「现在生效的」顶替「当初锁定的」）。
//   - latest：从当前 active revisions 构建快照（内容寻址，active 集没变 ⇒ 同 hash，写入幂等）；
//     没有任何生效规则 → ErrNoApprovedRules（拒绝启动，不许用默认限额）。
func (s *Service) Resolve(ctx context.Context, req ResolveRequest) (Snapshot, error) {
	hash, ruleset := strings.TrimSpace(req.Hash), strings.TrimSpace(req.Ruleset)
	switch {
	case hash != "" && ruleset != "":
		return Snapshot{}, fmt.Errorf("%w: hash and ruleset are mutually exclusive", ErrInvalidParams)
	case hash != "":
		return s.store.GetSnapshot(ctx, hash)
	case ruleset == RulesetLatest:
		return s.resolveLatest(ctx)
	case ruleset != "":
		return Snapshot{}, fmt.Errorf("%w: ruleset must be %q", ErrInvalidParams, RulesetLatest)
	default:
		return Snapshot{}, fmt.Errorf("%w: exactly one of hash or ruleset=latest is required", ErrInvalidParams)
	}
}

// resolveLatest 在事务里读 active 集并落快照：并发的 approve 与 resolve 不会读到半套规则。
func (s *Service) resolveLatest(ctx context.Context) (Snapshot, error) {
	var snap Snapshot
	err := s.store.Tx(ctx, func(st Store) error {
		var err error
		snap, err = s.buildLatestSnapshot(ctx, st)
		return err
	})
	if err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// GetSnapshot 按 hash 取历史快照（`/snapshots/{hash}` 与 `/bundle` 的共同读路径）。
func (s *Service) GetSnapshot(ctx context.Context, hash string) (Snapshot, error) {
	return s.store.GetSnapshot(ctx, hash)
}

// buildLatestSnapshot 把当前 active revisions 收进一份快照并按内容寻址落库。
// 调用方必须已处于 Store.Tx 内（latest 解析路径要写）。
func (s *Service) buildLatestSnapshot(ctx context.Context, st Store) (Snapshot, error) {
	defs, err := st.ListDefinitions(ctx, Filter{Active: true})
	if err != nil {
		return Snapshot{}, err
	}
	if len(defs) == 0 {
		return Snapshot{}, fmt.Errorf("%w: run must not start with default limits", ErrNoApprovedRules)
	}
	rules := make([]SnapshotRule, 0, len(defs))
	for _, def := range defs {
		rev, err := st.GetRevision(ctx, def.RuleID, def.ActiveRevision)
		if err != nil {
			return Snapshot{}, err
		}
		// 不变量：能进快照的只有 active revision（draft / deprecated 到达这里 = 状态机被破坏）。
		if rev.Status != StatusActive {
			return Snapshot{}, fmt.Errorf("rule: %s@%d listed active but status is %s",
				rev.RuleID, rev.Revision, rev.Status)
		}
		rules = append(rules, SnapshotRule{
			RuleID:      rev.RuleID,
			Revision:    rev.Revision,
			Scope:       rev.Scope,
			Type:        rev.Type,
			Params:      append(json.RawMessage(nil), rev.Params...),
			VersionHash: rev.VersionHash,
		})
	}
	hash, err := SnapshotHash(rules)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{RiskRulesHash: hash, Rules: rules, CreatedAt: s.now().UTC()}
	if err := st.PutSnapshot(ctx, snap); err != nil {
		return Snapshot{}, err
	}
	// 回读已落库的快照：同内容重复 resolve 时 created_at 取**首次**写入值，
	// 不让同一 hash 的元数据漂移。
	return st.GetSnapshot(ctx, hash)
}

// Audit 返回某条规则的审计（写操作必留痕；actor 待 QT-50 ④ 鉴权面落地后才有值）。
func (s *Service) Audit(ctx context.Context, ruleID string) ([]AuditEntry, error) {
	return s.store.ListAudit(ctx, ruleID)
}

func (s *Service) audit(ctx context.Context, st Store, ruleID string, revision int, action, actor string, detail any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("rule: audit detail: %w", err)
	}
	_, err = st.AppendAudit(ctx, AuditEntry{
		RuleID:   ruleID,
		Revision: revision,
		Action:   action,
		Actor:    actor,
		Detail:   raw,
		At:       s.now().UTC(),
	})
	return err
}

// validateTimeSensitive 是写侧的「相对当前时刻」校验。
//
// 参数词典（params.go）是纯判定、不带时钟；`governance_blacklist.as_of` 不得为未来
// 这类判定只能由家族解析函数做，而它的时钟由这里显式传入（取 Service.Now，
// 与审计 / 状态时间同源），调用方不能自报。与读侧 `ParseGovernanceListParams` 同口径。
func (s *Service) validateTimeSensitive(rev Revision) error {
	if rev.Type != RuleTypeGovernanceBlacklist {
		return nil
	}
	_, err := ParseGovernanceListParams(rev.Params, s.now())
	return err
}

// validateActivation 是启用闸门：未校准的阈值集不得被 approve 成 active
// （V-32.P2 / ADR-046 D4，判据见 reports/v2/E-V32-1/thresholds.md）。
//
// 只对 `overnight_budget` 生效：其它族不在这里加约束，族内语义各自实现。
// 闸门放在 approve（激活路径）而不是写入路径——「未校准」不阻止存草稿，
// 阻止的是让它变成 runtime 会消费的 active revision。
func validateActivation(rev Revision) error {
	if rev.Type != RuleTypeOvernightBudget {
		return nil
	}
	p, err := ParseOvernightBudgetParams(rev.Params)
	if err != nil {
		return err
	}
	return p.ValidateForActivation()
}

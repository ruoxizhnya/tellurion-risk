package rule

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// 本文件是 V-31 复核面（I-V31.P6）的领域实现：名单条目入库、申诉、审批、移除与历史。
//
// 三条口径（对应设计 V-31.P6「误杀可申诉/移除；移除需理由与审批；保留历史」）：
//   - 申诉：必须带理由，且名单条目正在生效（已移除的条目没有可申诉对象）；
//   - 审批：四眼原则——审批人不得是申诉人；审批记录是移除的唯一合法依据；
//   - 移除：必须带理由 + 引用一条**已批准**的申诉；同一审批只能消费一次。
//
// 历史是 append-only：已落库的复核行不被改写内容（审批只做状态跃迁），移除也不删申诉。
// 「不能落库」是硬要求：缺理由 / 无审批 / 自批 / 重复消费一律在事务内拒收，事务回滚。

// 复核动作种类。
const (
	ReviewKindAppeal  = "appeal"
	ReviewKindRemoval = "removal"
)

// 复核状态。appeal：pending → approved；removal 落库即为 applied（审批在申诉行上）。
// 枚举不另设 map：复核行只由本文件的三个用例构造函数产生，状态机之外没有第二条写路径。
const (
	ReviewStatusPending  = "pending"
	ReviewStatusApproved = "approved"
	ReviewStatusApplied  = "applied"
)

// DefaultBlacklistListID 是「旧行归到哪」与「复核面今天钉在哪」的明确定义。
//
// 两个用途都不是「新写入的隐式默认」：写入路径（`UpsertEntry`）必须显式给 list_id，
// 空串一律 `ErrInvalidParams` —— 让下游猜名单归属正是 `I-V31.P3` 要消掉的那类缺陷。
//   - 迁移：`I-V31.P3` 之前 `risk.blacklist_entries` 没有 list_id，旧行全部归属这份名单；
//   - 复核面：申诉 / 移除 / 历史今天只按 symbol 寻址（URL 没有名单维度），因此钉在默认名单；
//     多名单复核随盘前扫描立单再扩 URL，届时删掉这层钉法。
const DefaultBlacklistListID = "default"

// BlacklistReview 是一条复核留痕（申诉或移除）。
//
// `ApprovalSeq` 只在 removal 上有值，指向作为审批依据的申诉行；这让「移除是否有审批」
// 成为可审计的引用关系，而不是一个自报的布尔位。
type BlacklistReview struct {
	Seq int64 `json:"seq"`
	// ListID / Symbol 是**留痕自带的快照**：`blacklist_reviews` 不再外键引用条目表
	// （复合主键后 symbol 单独不唯一，且留痕是审计记录不该被条目生命周期约束），
	// 所以「这条留痕说的是哪份名单的哪个标的」必须由留痕自己回答，不能靠读的人去猜。
	ListID string `json:"list_id"`
	Symbol string `json:"symbol"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	// EntryAnnounceTime 是申诉/移除发生时**那一次条目**的公告时刻快照（条目身份的时间戳）。
	// 条目被移除后用同一 symbol 重建时，新条目的 announce_time 不同 ⇒ 历史能认出
	// 「这条留痕属于上一次条目」，不会把旧申诉认领给新条目。
	// 迁移前的历史留痕为 nil（当时没有这份快照）：读时状态是 unknown，不臆测归属。
	EntryAnnounceTime *time.Time `json:"entry_announce_time,omitempty"`
	ApprovalSeq       int64      `json:"approval_seq,omitempty"`
	Actor             string     `json:"actor,omitempty"`
	DecidedBy         string     `json:"decided_by,omitempty"`
	At                time.Time  `json:"at"`
	// DecidedAt 是审批 / 执行时刻（申诉提交时为空）。与 At 分开是为了让
	// 「什么时候提的」与「什么时候批的」都可审计，迟批不会被写成提批同刻。
	DecidedAt *time.Time `json:"decided_at,omitempty"`
}

// BlacklistReviewEntryState 说明「这条留痕对应的条目今天是什么状况」。
//
// 摘掉外键后，读历史的人必须能分清三种情况，而不是自己去猜：条目还在且就是那一次 /
// 条目已被移除 / 条目已被移除后又用同一 symbol 重建（旧留痕不该被新条目认领）。
type BlacklistReviewEntryState string

const (
	// ReviewEntryCurrent：当前条目就是这条留痕对应的那一次（announce_time 一致且仍 active）。
	ReviewEntryCurrent BlacklistReviewEntryState = "current"
	// ReviewEntryRemoved：条目仍在，但已被复核流程 removed。
	ReviewEntryRemoved BlacklistReviewEntryState = "removed"
	// ReviewEntryRebuilt：同名单同 symbol 又有条目，但公告时刻不同 ⇒ 已被移除后重建。
	ReviewEntryRebuilt BlacklistReviewEntryState = "rebuilt"
	// ReviewEntryAbsent：条目已不在库里（不报错：留痕是历史，历史不随条目消失）。
	ReviewEntryAbsent BlacklistReviewEntryState = "absent"
	// ReviewEntryUnknown：迁移前留痕没有公告时刻快照，无法判定归属（不臆测）。
	ReviewEntryUnknown BlacklistReviewEntryState = "unknown"
)

// BlacklistReviewView 是读历史时的留痕 + 条目现状判定。
type BlacklistReviewView struct {
	BlacklistReview
	EntryState BlacklistReviewEntryState `json:"entry_state"`
}

// BlacklistStore 是名单条目与复核留痕的持久化端口。PG 实现见 internal/pgstore。
//
// Tx 语义与 Store.Tx 相同：读-改-写在事务内完成，fn 返回错误整笔回滚。
// 复核是低频率的管理操作，但「判状态 → 落库」必须是原子的：并发移除不能双写。
type BlacklistStore interface {
	GetBlacklistEntry(ctx context.Context, listID, symbol string) (BlacklistEntry, error)
	PutBlacklistEntry(ctx context.Context, listID string, entry BlacklistEntry, updatedAt time.Time) error
	// ListBlacklistEntries 返回**某一份名单**的全部条目（按 symbol 升序）：名单内容寻址的唯一读面。
	// `ListVersion` / `VerifyListVersion` 靠它重建「这份名单的内容」——必须按 list_id 过滤，
	// 否则多份名单会派生出同一个 hash（格式对、内容错）。
	ListBlacklistEntries(ctx context.Context, listID string) ([]BlacklistEntry, error)
	// AppendBlacklistReview 追加一条留痕并返回序号（全局单调，历史按它排序）。
	AppendBlacklistReview(ctx context.Context, rec BlacklistReview) (int64, error)
	GetBlacklistReview(ctx context.Context, listID, symbol string, seq int64) (BlacklistReview, error)
	// PutBlacklistReview 只做状态跃迁写回（pending → approved）；内容字段不得改写。
	PutBlacklistReview(ctx context.Context, rec BlacklistReview) error
	ListBlacklistReviews(ctx context.Context, listID, symbol string) ([]BlacklistReview, error)
	Tx(ctx context.Context, fn func(BlacklistStore) error) error
}

// MemoryBlacklistStore 是进程内实现（测试 / 本地开发；重启即丢，不得用于生产）。
//
// entries 以 `list_id\x00symbol` 为键（与库侧 `PRIMARY KEY (list_id, symbol)` 同语义）：
// 同一个 symbol 可以同时存在于多份名单，互不覆盖。
type MemoryBlacklistStore struct {
	mu      sync.Mutex
	entries map[string]BlacklistEntry
	reviews map[string][]BlacklistReview
	seq     int64
}

// NewMemoryBlacklistStore 构造空的内存名单 Store。
func NewMemoryBlacklistStore() *MemoryBlacklistStore {
	return &MemoryBlacklistStore{
		entries: make(map[string]BlacklistEntry),
		reviews: make(map[string][]BlacklistReview),
	}
}

type memoryBlacklistState struct {
	entries map[string]BlacklistEntry
	reviews map[string][]BlacklistReview
	seq     int64
}

func (m *MemoryBlacklistStore) snapshotState() memoryBlacklistState {
	st := memoryBlacklistState{
		entries: make(map[string]BlacklistEntry, len(m.entries)),
		reviews: make(map[string][]BlacklistReview, len(m.reviews)),
		seq:     m.seq,
	}
	for k, v := range m.entries {
		st.entries[k] = v
	}
	for k, v := range m.reviews {
		st.reviews[k] = append([]BlacklistReview(nil), v...)
	}
	return st
}

// Tx 串行化写操作；fn 失败整笔还原（回滚语义与 PG 一致）。
func (m *MemoryBlacklistStore) Tx(_ context.Context, fn func(BlacklistStore) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	backup := m.snapshotState()
	if err := fn(memoryBlacklistTx{m: m}); err != nil {
		m.entries, m.reviews, m.seq = backup.entries, backup.reviews, backup.seq
		return err
	}
	return nil
}

// memoryBlacklistTx 是事务视图：外层已持锁，方法不再加锁。
type memoryBlacklistTx struct{ m *MemoryBlacklistStore }

func (t memoryBlacklistTx) Tx(_ context.Context, fn func(BlacklistStore) error) error { return fn(t) }

func (t memoryBlacklistTx) GetBlacklistEntry(_ context.Context, listID, symbol string) (BlacklistEntry, error) {
	return t.m.getEntry(listID, symbol)
}

func (t memoryBlacklistTx) PutBlacklistEntry(_ context.Context, listID string, entry BlacklistEntry, _ time.Time) error {
	t.m.putEntry(listID, entry)
	return nil
}

func (t memoryBlacklistTx) AppendBlacklistReview(_ context.Context, rec BlacklistReview) (int64, error) {
	return t.m.appendReview(rec)
}

func (t memoryBlacklistTx) GetBlacklistReview(_ context.Context, listID, symbol string, seq int64) (BlacklistReview, error) {
	return t.m.getReview(listID, symbol, seq)
}

func (t memoryBlacklistTx) PutBlacklistReview(_ context.Context, rec BlacklistReview) error {
	return t.m.putReview(rec)
}

func (t memoryBlacklistTx) ListBlacklistReviews(_ context.Context, listID, symbol string) ([]BlacklistReview, error) {
	return t.m.listReviews(listID, symbol), nil
}

func (t memoryBlacklistTx) ListBlacklistEntries(_ context.Context, listID string) ([]BlacklistEntry, error) {
	return t.m.listEntries(listID), nil
}

// entryKey 把 (list_id, symbol) 折成内存键；`\x00` 不会出现在任一取值里（两段都被 btrim 校验非空）。
func entryKey(listID, symbol string) string { return listID + "\x00" + symbol }

func (m *MemoryBlacklistStore) getEntry(listID, symbol string) (BlacklistEntry, error) {
	entry, ok := m.entries[entryKey(listID, symbol)]
	if !ok {
		return BlacklistEntry{}, fmt.Errorf("%w: %s/%s", ErrBlacklistEntryNotFound, listID, symbol)
	}
	return entry, nil
}

func (m *MemoryBlacklistStore) putEntry(listID string, entry BlacklistEntry) {
	m.entries[entryKey(listID, entry.Symbol)] = entry
}

func (m *MemoryBlacklistStore) appendReview(rec BlacklistReview) (int64, error) {
	m.seq++
	rec.Seq = m.seq
	key := entryKey(rec.ListID, rec.Symbol)
	m.reviews[key] = append(m.reviews[key], rec)
	return rec.Seq, nil
}

func (m *MemoryBlacklistStore) getReview(listID, symbol string, seq int64) (BlacklistReview, error) {
	for _, rec := range m.reviews[entryKey(listID, symbol)] {
		if rec.Seq == seq {
			return rec, nil
		}
	}
	return BlacklistReview{}, fmt.Errorf("%w: %s/%s#%d", ErrBlacklistReviewNotFound, listID, symbol, seq)
}

func (m *MemoryBlacklistStore) putReview(rec BlacklistReview) error {
	key := entryKey(rec.ListID, rec.Symbol)
	revs := m.reviews[key]
	for i := range revs {
		if revs[i].Seq == rec.Seq {
			revs[i] = rec
			return nil
		}
	}
	return fmt.Errorf("%w: %s/%s#%d", ErrBlacklistReviewNotFound, rec.ListID, rec.Symbol, rec.Seq)
}

func (m *MemoryBlacklistStore) listReviews(listID, symbol string) []BlacklistReview {
	out := append([]BlacklistReview(nil), m.reviews[entryKey(listID, symbol)]...)
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// listEntries 返回某份名单的全部条目（按 symbol 升序，便于对拍与稳定输出）。
func (m *MemoryBlacklistStore) listEntries(listID string) []BlacklistEntry {
	out := make([]BlacklistEntry, 0, len(m.entries))
	for key, entry := range m.entries {
		if strings.HasPrefix(key, listID+"\x00") {
			out = append(out, entry)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out
}

// GetBlacklistEntry 返回某份名单的条目。
func (m *MemoryBlacklistStore) GetBlacklistEntry(_ context.Context, listID, symbol string) (BlacklistEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.getEntry(listID, symbol)
}

// PutBlacklistEntry 按 (list_id, symbol) 覆盖写条目。
func (m *MemoryBlacklistStore) PutBlacklistEntry(_ context.Context, listID string, entry BlacklistEntry, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.putEntry(listID, entry)
	return nil
}

// AppendBlacklistReview 追加留痕并回填序号。
func (m *MemoryBlacklistStore) AppendBlacklistReview(_ context.Context, rec BlacklistReview) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.appendReview(rec)
}

// GetBlacklistReview 按 (list_id, symbol) + seq 取一条留痕。
func (m *MemoryBlacklistStore) GetBlacklistReview(_ context.Context, listID, symbol string, seq int64) (BlacklistReview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.getReview(listID, symbol, seq)
}

// PutBlacklistReview 状态跃迁写回。
func (m *MemoryBlacklistStore) PutBlacklistReview(_ context.Context, rec BlacklistReview) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.putReview(rec)
}

// ListBlacklistReviews 按 seq 升序返回某份名单某标的的全部留痕。
func (m *MemoryBlacklistStore) ListBlacklistReviews(_ context.Context, listID, symbol string) ([]BlacklistReview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.listReviews(listID, symbol), nil
}

// ListBlacklistEntries 返回某份名单的全部条目（按 symbol 升序）。
func (m *MemoryBlacklistStore) ListBlacklistEntries(_ context.Context, listID string) ([]BlacklistEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.listEntries(listID), nil
}

// BlacklistOptions 构造 BlacklistService。
type BlacklistOptions struct {
	Store BlacklistStore
	// Now 可注入（测试固定时间）；零值取 time.Now。
	Now func() time.Time
}

// BlacklistService 是名单真相与复核面的领域门面（I-V31.P2/P6）。
type BlacklistService struct {
	store BlacklistStore
	now   func() time.Time
}

// NewBlacklistService 构造 Service。
func NewBlacklistService(opts BlacklistOptions) (*BlacklistService, error) {
	if opts.Store == nil {
		return nil, errors.New("rule: blacklist store is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &BlacklistService{store: opts.Store, now: opts.Now}, nil
}

// UpsertEntry 是名单条目的入库入口（盘前扫描 / 事件源写入）。
//
// `listID` 必填：条目归属哪份名单是写入方的事，不设隐式默认（迁移给旧行的 `default`
// 只是历史归属，不是新写入的兜底）。空串 / 全空白一律拒，避免把条目写进「没人认领」的名单。
//
// 两条 fail-closed 判定在 Validate 之外，因为它们需要时钟与既有状态：
//   - `announce_time` 不得为未来：公告还没发生就入名单 = 提前使用未公开信息；
//   - 已 removed 的条目不得被 ingest 静默复活：复活要么是源数据错误，要么是想
//     绕过复核审批 —— 两者都必须先走申诉/审批，不能靠重放 ingest 把状态改回去。
//
// 只接受 `active` 状态：`removed` 只能由复核流程产生。
func (s *BlacklistService) UpsertEntry(ctx context.Context, listID string, entry BlacklistEntry) (BlacklistEntry, error) {
	normalized, err := normalizeListID(listID)
	if err != nil {
		return BlacklistEntry{}, err
	}
	entry.Symbol = strings.TrimSpace(entry.Symbol)
	entry.Reason = strings.TrimSpace(entry.Reason)
	entry.Source = strings.TrimSpace(entry.Source)
	entry.AnnounceTime = entry.AnnounceTime.UTC()
	entry.EffectiveFrom = entry.EffectiveFrom.UTC()
	entry.ExpiresAt = entry.ExpiresAt.UTC()
	if err := ValidateBlacklistEntry(entry); err != nil {
		return BlacklistEntry{}, err
	}
	if entry.Status != BlacklistStatusActive {
		return BlacklistEntry{}, fmt.Errorf(
			"%w: blacklist entry %s can only be ingested as %q（removed 只能由复核流程产生）",
			ErrBlacklistReviewConflict, entry.Symbol, BlacklistStatusActive)
	}
	now := s.now().UTC()
	if entry.AnnounceTime.After(now) {
		return BlacklistEntry{}, fmt.Errorf(
			"%w: blacklist entry %s announce_time %s is in the future（公告未发生不得入名单）",
			ErrInvalidParams, entry.Symbol, entry.AnnounceTime.Format(time.RFC3339))
	}
	err = s.store.Tx(ctx, func(st BlacklistStore) error {
		existing, err := st.GetBlacklistEntry(ctx, normalized, entry.Symbol)
		switch {
		case err == nil:
			if existing.Status == BlacklistStatusRemoved {
				return fmt.Errorf(
					"%w: blacklist entry %s is removed；重新入名单须走申诉/审批，不允许 ingest 复活",
					ErrBlacklistReviewConflict, entry.Symbol)
			}
		case errors.Is(err, ErrBlacklistEntryNotFound):
		default:
			return err
		}
		return st.PutBlacklistEntry(ctx, normalized, entry, now)
	})
	if err != nil {
		return BlacklistEntry{}, err
	}
	return entry, nil
}

// Entry 返回某份名单的条目（命中判定与测试读路径）。
func (s *BlacklistService) Entry(ctx context.Context, listID, symbol string) (BlacklistEntry, error) {
	normalized, err := normalizeListID(listID)
	if err != nil {
		return BlacklistEntry{}, err
	}
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return BlacklistEntry{}, fmt.Errorf("%w: symbol is required", ErrInvalidParams)
	}
	return s.store.GetBlacklistEntry(ctx, normalized, symbol)
}

// normalizeListID 是名单标识的唯一清洗口径：trim 后不得为空。
//
// 供降级不用于「空串 → default」：那会让「谁该在名单 A」这类问题重新变成猜测。
func normalizeListID(listID string) (string, error) {
	normalized := strings.TrimSpace(listID)
	if normalized == "" {
		return "", fmt.Errorf("%w: blacklist list_id is required（条目与名单版本都必须指名名单）", ErrInvalidParams)
	}
	return normalized, nil
}

// ListVersion 由**某一份名单**的内容派生 `list_version_hash`（写入侧自校验的唯一入口）。
//
// 编码委托 `contracts/risk.BlacklistList.Hash()`（ADR-040 D2）：发布规则前用它
// 得到要写进 `governance_blacklist.params` 的 hash，consumer（core）按同一实现
// 重新派生即可逐字节对上。`listID` 不参与 hash（内容寻址对象是条目本身），
// 但它决定**哪些条目算这份名单的内容**。
//
// 内容口径（`I-V31.P3`）：`risk.blacklist_entries` 按 `(list_id, symbol)` 一行存
// 「该名单的在册条目」，本方法只取 `listID` 那一份。不按 list_id 过滤时，多份名单
// 会派生出同一个 hash —— 格式对、内容错，consumer 验得过却拿到错的名单。
func (s *BlacklistService) ListVersion(ctx context.Context, listID string) (string, error) {
	normalized, err := normalizeListID(listID)
	if err != nil {
		return "", err
	}
	entries, err := s.store.ListBlacklistEntries(ctx, normalized)
	if err != nil {
		return "", err
	}
	return BlacklistListHash(BlacklistList{ListID: normalized, Entries: entries})
}

// VerifyListVersion 用**同一份名单**的内容重新派生，与声称的 `list_version_hash` 比对。
//
// 这是「不再只校验 64 位小写格式」的落点：格式对、内容对不上同样是坏数据，
// 必须 fail-closed（ErrBlacklistHashMismatch），不许当成「没有名单」放过去。
// 名单本身指错了（listID 不存在）也会派生出另一份 hash —— 缺版本与错版本都不会被放过。
func (s *BlacklistService) VerifyListVersion(ctx context.Context, listID, claimed string) error {
	normalized, err := normalizeListID(listID)
	if err != nil {
		return err
	}
	entries, err := s.store.ListBlacklistEntries(ctx, normalized)
	if err != nil {
		return err
	}
	return VerifyBlacklistListHash(claimed, BlacklistList{ListID: normalized, Entries: entries})
}

// AppealRequest 提交申诉：理由必填，actor 来自鉴权 claims（不由请求体自报）。
type AppealRequest struct {
	Symbol string `json:"-"`
	Reason string `json:"reason"`
	Actor  string `json:"-"`
}

// SubmitAppeal 落一条 pending 申诉。同一标的只允许一条未决申诉。
func (s *BlacklistService) SubmitAppeal(ctx context.Context, req AppealRequest) (BlacklistReview, error) {
	symbol, reason, actor := strings.TrimSpace(req.Symbol), strings.TrimSpace(req.Reason), strings.TrimSpace(req.Actor)
	if symbol == "" || reason == "" || actor == "" {
		return BlacklistReview{}, fmt.Errorf("%w: appeal requires symbol, reason and an authenticated actor", ErrInvalidParams)
	}
	var rec BlacklistReview
	err := s.store.Tx(ctx, func(st BlacklistStore) error {
		entry, err := st.GetBlacklistEntry(ctx, DefaultBlacklistListID, symbol)
		if err != nil {
			return err
		}
		if entry.Status != BlacklistStatusActive {
			return fmt.Errorf("%w: blacklist entry %s is %s；没有可申诉的拦截",
				ErrBlacklistReviewConflict, symbol, entry.Status)
		}
		revs, err := st.ListBlacklistReviews(ctx, DefaultBlacklistListID, symbol)
		if err != nil {
			return err
		}
		for _, rev := range revs {
			if rev.Kind == ReviewKindAppeal && rev.Status == ReviewStatusPending {
				return fmt.Errorf("%w: blacklist entry %s already has a pending appeal (seq=%d)",
					ErrBlacklistReviewConflict, symbol, rev.Seq)
			}
		}
		rec = BlacklistReview{
			// 留痕自带名单与标的快照 + 那一次条目的公告时刻（条目身份），
			// 不依赖条目表：条目被移除/重建后，历史仍能认出自己说的是哪一次。
			ListID:            DefaultBlacklistListID,
			Symbol:            symbol,
			EntryAnnounceTime: announceSnapshot(entry),
			Kind:              ReviewKindAppeal,
			Status:            ReviewStatusPending,
			Reason:            reason,
			Actor:             actor,
			At:                s.now().UTC(),
		}
		seq, err := st.AppendBlacklistReview(ctx, rec)
		if err != nil {
			return err
		}
		rec.Seq = seq
		return nil
	})
	if err != nil {
		return BlacklistReview{}, err
	}
	return rec, nil
}

// ApproveAppealRequest 审批一条待决申诉；seq 来自 CreateAppeal 的返回。
type ApproveAppealRequest struct {
	Symbol string `json:"-"`
	Seq    int64  `json:"-"`
	Actor  string `json:"-"`
}

// ApproveAppeal 把 pending 申诉批成 approved。四眼原则：审批人 ≠ 申诉人。
func (s *BlacklistService) ApproveAppeal(ctx context.Context, req ApproveAppealRequest) (BlacklistReview, error) {
	symbol, actor := strings.TrimSpace(req.Symbol), strings.TrimSpace(req.Actor)
	if symbol == "" || req.Seq <= 0 || actor == "" {
		return BlacklistReview{}, fmt.Errorf("%w: appeal approval requires symbol, seq and an authenticated actor", ErrInvalidParams)
	}
	var rec BlacklistReview
	err := s.store.Tx(ctx, func(st BlacklistStore) error {
		var err error
		rec, err = st.GetBlacklistReview(ctx, DefaultBlacklistListID, symbol, req.Seq)
		if err != nil {
			return err
		}
		if rec.Kind != ReviewKindAppeal || rec.Status != ReviewStatusPending {
			return fmt.Errorf("%w: review %s#%d is %s/%s；只有 pending 的申诉可被批准",
				ErrBlacklistReviewConflict, symbol, req.Seq, rec.Kind, rec.Status)
		}
		if rec.Actor == actor {
			return fmt.Errorf("%w: review %s#%d cannot be approved by its own author %q（四眼原则）",
				ErrBlacklistReviewConflict, symbol, req.Seq, actor)
		}
		decidedAt := s.now().UTC()
		rec.Status = ReviewStatusApproved
		rec.DecidedBy = actor
		rec.DecidedAt = &decidedAt
		return st.PutBlacklistReview(ctx, rec)
	})
	if err != nil {
		return BlacklistReview{}, err
	}
	return rec, nil
}

// RemovalRequest 移除名单条目：理由 + 已批准的申诉（approval_seq）双必填。
type RemovalRequest struct {
	Symbol      string `json:"-"`
	Reason      string `json:"reason"`
	ApprovalSeq int64  `json:"approval_seq"`
	Actor       string `json:"-"`
}

// Remove 执行经批准的移除：条目置 removed，并追加一条 applied 留痕。
//
// 四道闸：理由必填、审批必须是同标的已批准的申诉、同一审批不得二次消费、
// 申诉人不得自己执行移除。任一条不满足即拒，且事务回滚（条目状态不变、历史不增）。
func (s *BlacklistService) Remove(ctx context.Context, req RemovalRequest) (BlacklistReview, error) {
	symbol := strings.TrimSpace(req.Symbol)
	reason := strings.TrimSpace(req.Reason)
	actor := strings.TrimSpace(req.Actor)
	if symbol == "" || reason == "" || actor == "" || req.ApprovalSeq <= 0 {
		return BlacklistReview{}, fmt.Errorf(
			"%w: removal requires symbol, reason, approval_seq and an authenticated actor", ErrInvalidParams)
	}
	var rec BlacklistReview
	err := s.store.Tx(ctx, func(st BlacklistStore) error {
		entry, err := st.GetBlacklistEntry(ctx, DefaultBlacklistListID, symbol)
		if err != nil {
			return err
		}
		if entry.Status != BlacklistStatusActive {
			return fmt.Errorf("%w: blacklist entry %s is already %s", ErrBlacklistReviewConflict, symbol, entry.Status)
		}
		approval, err := st.GetBlacklistReview(ctx, DefaultBlacklistListID, symbol, req.ApprovalSeq)
		if err != nil {
			return err
		}
		if approval.Kind != ReviewKindAppeal || approval.Status != ReviewStatusApproved {
			return fmt.Errorf("%w: removal of %s has no approved appeal (review #%d is %s/%s)",
				ErrBlacklistReviewConflict, symbol, req.ApprovalSeq, approval.Kind, approval.Status)
		}
		if approval.Actor == actor {
			return fmt.Errorf("%w: review %s#%d cannot be executed by its own author %q（四眼原则）",
				ErrBlacklistReviewConflict, symbol, req.ApprovalSeq, actor)
		}
		revs, err := st.ListBlacklistReviews(ctx, DefaultBlacklistListID, symbol)
		if err != nil {
			return err
		}
		for _, rev := range revs {
			if rev.Kind == ReviewKindRemoval && rev.ApprovalSeq == req.ApprovalSeq {
				return fmt.Errorf("%w: approval %s#%d has already been consumed by removal seq=%d",
					ErrBlacklistReviewConflict, symbol, req.ApprovalSeq, rev.Seq)
			}
		}
		now := s.now().UTC()
		rec = BlacklistReview{
			ListID:            DefaultBlacklistListID,
			Symbol:            symbol,
			EntryAnnounceTime: announceSnapshot(entry),
			Kind:              ReviewKindRemoval,
			Status:            ReviewStatusApplied,
			Reason:            reason,
			ApprovalSeq:       req.ApprovalSeq,
			Actor:             actor,
			DecidedBy:         actor,
			At:                now,
			DecidedAt:         &now,
		}
		seq, err := st.AppendBlacklistReview(ctx, rec)
		if err != nil {
			return err
		}
		rec.Seq = seq
		entry.Status = BlacklistStatusRemoved
		return st.PutBlacklistEntry(ctx, DefaultBlacklistListID, entry, now)
	})
	if err != nil {
		return BlacklistReview{}, err
	}
	return rec, nil
}

// History 返回某标的的全部复核留痕（append-only，按 seq 升序）。
func (s *BlacklistService) History(ctx context.Context, listID, symbol string) ([]BlacklistReviewView, error) {
	normalized, err := normalizeListID(listID)
	if err != nil {
		return nil, err
	}
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return nil, fmt.Errorf("%w: symbol is required", ErrInvalidParams)
	}
	revs, err := s.store.ListBlacklistReviews(ctx, normalized, symbol)
	if err != nil {
		return nil, err
	}
	entry, entryErr := s.store.GetBlacklistEntry(ctx, normalized, symbol)
	if entryErr != nil && !errors.Is(entryErr, ErrBlacklistEntryNotFound) {
		return nil, entryErr
	}
	views := make([]BlacklistReviewView, 0, len(revs))
	for _, rec := range revs {
		views = append(views, BlacklistReviewView{
			BlacklistReview: rec,
			EntryState:      reviewEntryState(rec, entry, entryErr),
		})
	}
	return views, nil
}

// reviewEntryState 判定「这条留痕对应的条目今天是什么状况」。
//
// 判据只有一条硬事实：留痕里那一次条目的公告时刻（条目身份）。当前条目公告时刻相同才算 same；
// 不同就是同 symbol 的新条目 —— 旧留痕不会被它认领。
func reviewEntryState(rec BlacklistReview, entry BlacklistEntry, entryErr error) BlacklistReviewEntryState {
	if rec.EntryAnnounceTime == nil {
		return ReviewEntryUnknown
	}
	if errors.Is(entryErr, ErrBlacklistEntryNotFound) {
		return ReviewEntryAbsent
	}
	if entry.Status == BlacklistStatusRemoved {
		return ReviewEntryRemoved
	}
	if entry.AnnounceTime.Equal(*rec.EntryAnnounceTime) {
		return ReviewEntryCurrent
	}
	return ReviewEntryRebuilt
}

// announceSnapshot 把条目「这一次」的公告时刻固化成留痕快照（UTC，去时间带歧义）。
func announceSnapshot(entry BlacklistEntry) *time.Time {
	at := entry.AnnounceTime.UTC()
	return &at
}

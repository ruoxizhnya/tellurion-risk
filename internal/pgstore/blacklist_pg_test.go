package pgstore

// 真 PG 回归腿：名单条目与复核留痕必须真的落库（「不能落库」是 V-31.P6 的硬要求），
// 且 Memory 与 PG 的状态机行为一致。
//
// 需要 `RISK_TEST_DSN`；未设置时 skip（不是假绿）。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"

	"tellurion-risk/internal/rule"
)

func TestBlacklistReviewOnRealPG(t *testing.T) {
	dsn := requireTestDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	symbol := fmt.Sprintf("600000.SH/pg-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM risk.blacklist_reviews WHERE symbol = $1`, symbol)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM risk.blacklist_entries WHERE symbol = $1`, symbol)
	})

	svc, err := rule.NewBlacklistService(rule.BlacklistOptions{
		Store: NewBlacklistStore(db),
		Now:   func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("rule.NewBlacklistService: %v", err)
	}

	if _, err := svc.UpsertEntry(ctx, rule.DefaultBlacklistListID, rule.BlacklistEntry{
		Symbol:        symbol,
		Reason:        "立案调查",
		Source:        "sse.announcement",
		AnnounceTime:  now.Add(-48 * time.Hour),
		EffectiveFrom: now.Add(-24 * time.Hour),
		ExpiresAt:     now.Add(30 * 24 * time.Hour),
		Status:        rule.BlacklistStatusActive,
	}); err != nil {
		t.Fatalf("UpsertEntry: %v", err)
	}

	appeal, err := svc.SubmitAppeal(ctx, rule.AppealRequest{Symbol: symbol, Reason: "误杀", Actor: "alice"})
	if err != nil {
		t.Fatalf("SubmitAppeal: %v", err)
	}
	// 无审批移除：库侧也不得落痕。
	if _, err := svc.Remove(ctx, rule.RemovalRequest{
		Symbol: symbol, Reason: "撤销", ApprovalSeq: appeal.Seq, Actor: "carol",
	}); !errors.Is(err, rule.ErrBlacklistReviewConflict) {
		t.Fatalf("removal without approval: want ErrBlacklistReviewConflict, got %v", err)
	}
	if revs, err := svc.History(ctx, rule.DefaultBlacklistListID, symbol); err != nil || len(revs) != 1 {
		t.Fatalf("rejected removal must not be stored: len=%d err=%v", len(revs), err)
	}

	approved, err := svc.ApproveAppeal(ctx, rule.ApproveAppealRequest{
		Symbol: symbol, Seq: appeal.Seq, Actor: "carol",
	})
	if err != nil {
		t.Fatalf("ApproveAppeal: %v", err)
	}
	if approved.Status != rule.ReviewStatusApproved || approved.DecidedAt == nil {
		t.Fatalf("approved record not persisted with decided_at: %+v", approved)
	}

	removal, err := svc.Remove(ctx, rule.RemovalRequest{
		Symbol: symbol, Reason: "复核成立", ApprovalSeq: appeal.Seq, Actor: "carol",
	})
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if removal.Status != rule.ReviewStatusApplied || removal.ApprovalSeq != appeal.Seq {
		t.Fatalf("removal record: %+v", removal)
	}

	entry, err := svc.Entry(ctx, rule.DefaultBlacklistListID, symbol)
	if err != nil {
		t.Fatalf("Entry: %v", err)
	}
	if entry.Status != rule.BlacklistStatusRemoved {
		t.Fatalf("entry status = %q, want removed", entry.Status)
	}
	// ingest 不得复活已移除条目（库侧既有行 + 审批历史都在）。
	if _, err := svc.UpsertEntry(ctx, rule.DefaultBlacklistListID, rule.BlacklistEntry{
		Symbol:        symbol,
		Reason:        "再次公告",
		Source:        "sse.announcement",
		AnnounceTime:  now.Add(-time.Hour),
		EffectiveFrom: now.Add(-time.Minute),
		ExpiresAt:     now.Add(24 * time.Hour),
		Status:        rule.BlacklistStatusActive,
	}); !errors.Is(err, rule.ErrBlacklistReviewConflict) {
		t.Fatalf("re-ingest of removed entry: want ErrBlacklistReviewConflict, got %v", err)
	}

	revs, err := svc.History(ctx, rule.DefaultBlacklistListID, symbol)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(revs) != 2 || revs[0].Kind != rule.ReviewKindAppeal || revs[1].Kind != rule.ReviewKindRemoval {
		t.Fatalf("history must persist both records in order: %+v", revs)
	}
	if revs[0].DecidedBy != "carol" || revs[0].DecidedAt == nil {
		t.Fatalf("approval must be persisted on the appeal row: %+v", revs[0])
	}

	// 非事务入口（Store 端口上的直接读写）必须与事务入口同语义：Service 走 Tx，
	// 但端口本身也要能独立工作，否则换成别的调用方时才会发现「只有 Tx 内那条路通」。
	direct := fmt.Sprintf("000001.SZ/pg-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM risk.blacklist_reviews WHERE symbol = $1`, direct)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM risk.blacklist_entries WHERE symbol = $1`, direct)
	})
	store := NewBlacklistStore(db)
	if err := store.PutBlacklistEntry(ctx, rule.DefaultBlacklistListID, rule.BlacklistEntry{
		Symbol:        direct,
		Reason:        "股权变动",
		Source:        "szse.announcement",
		AnnounceTime:  now.Add(-48 * time.Hour),
		EffectiveFrom: now.Add(-24 * time.Hour),
		ExpiresAt:     now.Add(24 * time.Hour),
		Status:        rule.BlacklistStatusActive,
	}, now); err != nil {
		t.Fatalf("PutBlacklistEntry: %v", err)
	}
	if got, err := store.GetBlacklistEntry(ctx, rule.DefaultBlacklistListID, direct); err != nil || got.Symbol != direct {
		t.Fatalf("GetBlacklistEntry: %+v err=%v", got, err)
	}
	// 名单内容寻址的读面：全量条目必须能从库里读回（ListVersion / VerifyListVersion 的底）。
	all, err := store.ListBlacklistEntries(ctx, rule.DefaultBlacklistListID)
	if err != nil {
		t.Fatalf("ListBlacklistEntries: %v", err)
	}
	found := false
	for _, entry := range all {
		if entry.Symbol == direct {
			found = true
		}
	}
	if !found {
		t.Fatalf("ListBlacklistEntries 未返回刚写入的条目（共 %d 条）", len(all))
	}
	version, err := svc.ListVersion(ctx, "gov-pg")
	if err != nil || len(version) != 64 {
		t.Fatalf("ListVersion(PG) = %q err=%v（必须由库内内容派生 64 位 hash）", version, err)
	}
	if err := svc.VerifyListVersion(ctx, "gov-pg", version); err != nil {
		t.Fatalf("VerifyListVersion(PG): %v", err)
	}
	directSeq, err := store.AppendBlacklistReview(ctx, rule.BlacklistReview{
		ListID: rule.DefaultBlacklistListID,
		Symbol: direct, Kind: rule.ReviewKindAppeal, Status: rule.ReviewStatusPending,
		Reason: "误杀", Actor: "alice", At: now,
	})
	if err != nil {
		t.Fatalf("AppendBlacklistReview: %v", err)
	}
	appealRow, err := store.GetBlacklistReview(ctx, rule.DefaultBlacklistListID, direct, directSeq)
	if err != nil {
		t.Fatalf("GetBlacklistReview: %v", err)
	}
	appealRow.Status = rule.ReviewStatusApproved
	appealRow.DecidedBy = "carol"
	appealRow.DecidedAt = &now
	if err := store.PutBlacklistReview(ctx, appealRow); err != nil {
		t.Fatalf("PutBlacklistReview: %v", err)
	}
	if rows, err := store.ListBlacklistReviews(ctx, rule.DefaultBlacklistListID, direct); err != nil || len(rows) != 1 ||
		rows[0].Status != rule.ReviewStatusApproved || rows[0].DecidedAt == nil {
		t.Fatalf("ListBlacklistReviews: %+v err=%v", rows, err)
	}
	if _, err := store.GetBlacklistEntry(ctx, rule.DefaultBlacklistListID, direct+"-missing"); !errors.Is(err, rule.ErrBlacklistEntryNotFound) {
		t.Fatalf("missing entry: want ErrBlacklistEntryNotFound, got %v", err)
	}
	if _, err := store.GetBlacklistReview(ctx, rule.DefaultBlacklistListID, direct, directSeq+999); !errors.Is(err, rule.ErrBlacklistReviewNotFound) {
		t.Fatalf("missing review: want ErrBlacklistReviewNotFound, got %v", err)
	}
	if err := store.PutBlacklistReview(ctx, rule.BlacklistReview{Symbol: direct, Seq: directSeq + 999}); !errors.Is(err, rule.ErrBlacklistReviewNotFound) {
		t.Fatalf("put missing review: want ErrBlacklistReviewNotFound, got %v", err)
	}
}

// TestBlacklistListIDUpgradeOnRealPG 旧库升级（I-V31.P3）：
// 旧行必须归到明确定义的 default（不留空串让下游猜），主键换成 (list_id, symbol)，
// 之后同一 symbol 能同时属于两份名单且版本 hash 互不干扰；迁移重复执行不报错。
func TestBlacklistListIDUpgradeOnRealPG(t *testing.T) {
	dsn := requireTestDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 1) 退回本单之前的形状：主键回 (symbol)、没有 list_id 列。
	//    本库是 *_test：前序用例各自 t.Cleanup 清过自己的行；重建旧主键要求没有跨名单重复 symbol。
	for _, stmt := range []string{
		`DELETE FROM risk.blacklist_reviews`,
		`DELETE FROM risk.blacklist_entries`,
		`ALTER TABLE risk.blacklist_entries DROP CONSTRAINT IF EXISTS blacklist_entries_pkey`,
		`ALTER TABLE risk.blacklist_entries DROP CONSTRAINT IF EXISTS blacklist_entries_list_id_check`,
		`ALTER TABLE risk.blacklist_entries DROP COLUMN IF EXISTS list_id`,
		`ALTER TABLE risk.blacklist_entries ADD CONSTRAINT blacklist_entries_pkey PRIMARY KEY (symbol)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("退旧形状 %q: %v", stmt, err)
		}
	}

	now := time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)
	legacySymbol := fmt.Sprintf("600000.SH/legacy-%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, `
		INSERT INTO risk.blacklist_entries
			(symbol, reason, source, announce_time, effective_from, expires_at, severity, reviewer, status, updated_at)
		VALUES ($1, '立案调查（旧库行）', 'sse.announcement', $2, $2, $3, 'veto', 'risk-ops', 'active', $2)`,
		legacySymbol, now.Add(-24*time.Hour), now.Add(30*24*time.Hour)); err != nil {
		t.Fatalf("插入旧形状行: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM risk.blacklist_entries WHERE symbol = $1`, legacySymbol)
	})

	// 旧形状下根本没有 list_id：多名单内容寻址跑不了（这就是本单要补的缺口）。
	var probe string
	if err := db.QueryRowContext(ctx, `SELECT list_id FROM risk.blacklist_entries WHERE symbol = $1`, legacySymbol).
		Scan(&probe); err == nil {
		t.Fatalf("旧形状下不该有 list_id 列")
	}

	// 2) 迁移两遍（第二遍 = 重放），旧行必须归到 default 且原样可读。
	for round := 1; round <= 2; round++ {
		if err := Migrate(ctx, db); err != nil {
			t.Fatalf("migrate round %d: %v", round, err)
		}
	}
	var listID string
	if err := db.QueryRowContext(ctx,
		`SELECT list_id FROM risk.blacklist_entries WHERE symbol = $1`, legacySymbol).Scan(&listID); err != nil {
		t.Fatalf("读旧行 list_id: %v", err)
	}
	if listID != rule.DefaultBlacklistListID {
		t.Fatalf("旧行归属 = %q, want %q（明确定义的历史名单，不是空串）", listID, rule.DefaultBlacklistListID)
	}

	// 3) 列 NOT NULL 且没有默认值：新写入漏 list_id 必须被库拒（不靠应用层自觉）。
	_, err = db.ExecContext(ctx, `
		INSERT INTO risk.blacklist_entries
			(symbol, reason, source, announce_time, effective_from, expires_at, severity, reviewer, status, updated_at)
		VALUES ($1, '漏名单', 'test', $2, $2, $3, '', '', 'active', $2)`,
		legacySymbol+"-nolist", now.Add(-time.Hour), now.Add(time.Hour))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23502" {
		t.Fatalf("漏 list_id 的写入: want 23502 not_null_violation, got %v", err)
	}

	// 4) 主键已是 (list_id, symbol)。
	var pkDef string
	if err := db.QueryRowContext(ctx, `
		SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'risk.blacklist_entries'::regclass AND contype = 'p'`).Scan(&pkDef); err != nil {
		t.Fatalf("读主键: %v", err)
	}
	if !strings.Contains(pkDef, "list_id") || !strings.Contains(pkDef, "symbol") {
		t.Fatalf("主键定义 = %q, want (list_id, symbol)", pkDef)
	}

	// 5) 同一 symbol 能同时属于两份名单，且版本 hash 互不干扰。
	svc, err := rule.NewBlacklistService(rule.BlacklistOptions{
		Store: NewBlacklistStore(db), Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("rule.NewBlacklistService: %v", err)
	}
	for _, tc := range []struct{ listID, reason string }{
		{"gov-a", "A 名单：立案调查"},
		{"gov-b", "B 名单：交易所风险警示"},
	} {
		entry := rule.BlacklistEntry{
			Symbol: legacySymbol, Reason: tc.reason, Source: "test",
			AnnounceTime: now.Add(-48 * time.Hour), EffectiveFrom: now.Add(-24 * time.Hour),
			ExpiresAt: now.Add(30 * 24 * time.Hour), Status: rule.BlacklistStatusActive,
		}
		if _, err := svc.UpsertEntry(ctx, tc.listID, entry); err != nil {
			t.Fatalf("UpsertEntry(%s): %v", tc.listID, err)
		}
	}
	hashA, err := svc.ListVersion(ctx, "gov-a")
	if err != nil {
		t.Fatalf("ListVersion(gov-a): %v", err)
	}
	hashB, err := svc.ListVersion(ctx, "gov-b")
	if err != nil {
		t.Fatalf("ListVersion(gov-b): %v", err)
	}
	hashDefault, err := svc.ListVersion(ctx, rule.DefaultBlacklistListID)
	if err != nil {
		t.Fatalf("ListVersion(default): %v", err)
	}
	if hashA == hashB || hashA == hashDefault || hashB == hashDefault {
		t.Fatalf("三份名单派生出相同 hash: a=%s b=%s default=%s", hashA, hashB, hashDefault)
	}
	if err := svc.VerifyListVersion(ctx, "gov-b", hashA); !errors.Is(err, rule.ErrBlacklistHashMismatch) {
		t.Fatalf("用 gov-a 的 hash 验 gov-b: want ErrBlacklistHashMismatch, got %v", err)
	}
	if err := svc.VerifyListVersion(ctx, rule.DefaultBlacklistListID, hashDefault); err != nil {
		t.Fatalf("VerifyListVersion(default): %v", err)
	}
}

// TestBlacklistReviewSnapshotsOnRealPG 摘外键后留痕自带名单/标的/公告时刻快照（真库腿）：
// 申诉 → 移除 → 同 symbol 重建 → 历史仍指回原来那次（rebuilt）；条目删掉 → absent 不报错；
// 迁移前的旧留痕 list_id 归 default、entry_announce_time 为 NULL ⇒ unknown（不臆测）。
func TestBlacklistReviewSnapshotsOnRealPG(t *testing.T) {
	dsn := requireTestDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	svc, err := rule.NewBlacklistService(rule.BlacklistOptions{
		Store: NewBlacklistStore(db), Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("rule.NewBlacklistService: %v", err)
	}
	symbol := fmt.Sprintf("600001.SH/rebuild-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM risk.blacklist_reviews WHERE symbol = $1`, symbol)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM risk.blacklist_entries WHERE symbol = $1`, symbol)
	})

	entry := rule.BlacklistEntry{
		Symbol: symbol, Reason: "立案调查（第一次公告）", Source: "sse.announcement",
		AnnounceTime: now.Add(-48 * time.Hour), EffectiveFrom: now.Add(-48 * time.Hour),
		ExpiresAt: now.Add(30 * 24 * time.Hour), Status: rule.BlacklistStatusActive,
	}
	if _, err := svc.UpsertEntry(ctx, rule.DefaultBlacklistListID, entry); err != nil {
		t.Fatalf("UpsertEntry: %v", err)
	}
	appeal, err := svc.SubmitAppeal(ctx, rule.AppealRequest{Symbol: symbol, Reason: "误杀", Actor: "alice"})
	if err != nil {
		t.Fatalf("SubmitAppeal: %v", err)
	}
	if _, err := svc.ApproveAppeal(ctx, rule.ApproveAppealRequest{Symbol: symbol, Seq: appeal.Seq, Actor: "bob"}); err != nil {
		t.Fatalf("ApproveAppeal: %v", err)
	}
	if _, err := svc.Remove(ctx, rule.RemovalRequest{
		Symbol: symbol, Reason: "复核通过", Actor: "carol", ApprovalSeq: appeal.Seq,
	}); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// 同一 symbol 重建（公告时刻不同）：绕开 ingest 的「不得复活 removed」闸，直接落库模拟重建。
	rebuilt := entry
	rebuilt.Reason = "重建：第二次公告"
	rebuilt.AnnounceTime = entry.AnnounceTime.Add(72 * time.Hour)
	rebuilt.EffectiveFrom = rebuilt.AnnounceTime
	if err := NewBlacklistStore(db).PutBlacklistEntry(ctx, rule.DefaultBlacklistListID, rebuilt, now); err != nil {
		t.Fatalf("rebuild PutBlacklistEntry: %v", err)
	}

	views, err := svc.History(ctx, rule.DefaultBlacklistListID, symbol)
	if err != nil {
		t.Fatalf("History(重建后): %v", err)
	}
	if len(views) != 2 {
		t.Fatalf("历史条数 = %d, want 2", len(views))
	}
	for _, v := range views {
		if v.ListID != rule.DefaultBlacklistListID || v.Symbol != symbol {
			t.Fatalf("留痕快照丢了名单/标的: %+v", v.BlacklistReview)
		}
		if v.EntryAnnounceTime == nil || !v.EntryAnnounceTime.Equal(entry.AnnounceTime) {
			t.Fatalf("留痕快照的公告时刻被改写: %+v", v.EntryAnnounceTime)
		}
		if v.EntryState != rule.ReviewEntryRebuilt {
			t.Fatalf("seq=%d state = %q, want rebuilt（旧申诉不被新条目认领）", v.Seq, v.EntryState)
		}
	}

	// 条目彻底不在：历史照读、state=absent，不报错。
	if _, err := db.ExecContext(ctx, `DELETE FROM risk.blacklist_entries WHERE symbol = $1`, symbol); err != nil {
		t.Fatalf("delete entry: %v", err)
	}
	views, err = svc.History(ctx, rule.DefaultBlacklistListID, symbol)
	if err != nil {
		t.Fatalf("History(条目不存在): %v", err)
	}
	for _, v := range views {
		if v.EntryState != rule.ReviewEntryAbsent {
			t.Fatalf("seq=%d state = %q, want absent", v.Seq, v.EntryState)
		}
	}

	// 迁移前留痕：没有 entry_announce_time ⇒ unknown；list_id 由迁移归到 default。
	if _, err := db.ExecContext(ctx, `
		INSERT INTO risk.blacklist_reviews (list_id, symbol, kind, status, reason, actor, at)
		VALUES ('default', $1, 'appeal', 'pending', '迁移前留痕', 'legacy', $2)`, symbol, now); err != nil {
		t.Fatalf("insert legacy review: %v", err)
	}
	views, err = svc.History(ctx, rule.DefaultBlacklistListID, symbol)
	if err != nil {
		t.Fatalf("History(legacy): %v", err)
	}
	if last := views[len(views)-1]; last.EntryState != rule.ReviewEntryUnknown || last.EntryAnnounceTime != nil {
		t.Fatalf("无快照留痕 = %+v/%q, want unknown", last.EntryAnnounceTime, last.EntryState)
	}
}

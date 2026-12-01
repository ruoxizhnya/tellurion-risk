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
	"testing"
	"time"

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

	if _, err := svc.UpsertEntry(ctx, rule.BlacklistEntry{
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
	if revs, err := svc.History(ctx, symbol); err != nil || len(revs) != 1 {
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

	entry, err := svc.Entry(ctx, symbol)
	if err != nil {
		t.Fatalf("Entry: %v", err)
	}
	if entry.Status != rule.BlacklistStatusRemoved {
		t.Fatalf("entry status = %q, want removed", entry.Status)
	}
	// ingest 不得复活已移除条目（库侧既有行 + 审批历史都在）。
	if _, err := svc.UpsertEntry(ctx, rule.BlacklistEntry{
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

	revs, err := svc.History(ctx, symbol)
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
	if err := store.PutBlacklistEntry(ctx, rule.BlacklistEntry{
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
	if got, err := store.GetBlacklistEntry(ctx, direct); err != nil || got.Symbol != direct {
		t.Fatalf("GetBlacklistEntry: %+v err=%v", got, err)
	}
	// 名单内容寻址的读面：全量条目必须能从库里读回（ListVersion / VerifyListVersion 的底）。
	all, err := store.ListBlacklistEntries(ctx)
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
		Symbol: direct, Kind: rule.ReviewKindAppeal, Status: rule.ReviewStatusPending,
		Reason: "误杀", Actor: "alice", At: now,
	})
	if err != nil {
		t.Fatalf("AppendBlacklistReview: %v", err)
	}
	appealRow, err := store.GetBlacklistReview(ctx, direct, directSeq)
	if err != nil {
		t.Fatalf("GetBlacklistReview: %v", err)
	}
	appealRow.Status = rule.ReviewStatusApproved
	appealRow.DecidedBy = "carol"
	appealRow.DecidedAt = &now
	if err := store.PutBlacklistReview(ctx, appealRow); err != nil {
		t.Fatalf("PutBlacklistReview: %v", err)
	}
	if rows, err := store.ListBlacklistReviews(ctx, direct); err != nil || len(rows) != 1 ||
		rows[0].Status != rule.ReviewStatusApproved || rows[0].DecidedAt == nil {
		t.Fatalf("ListBlacklistReviews: %+v err=%v", rows, err)
	}
	if _, err := store.GetBlacklistEntry(ctx, direct+"-missing"); !errors.Is(err, rule.ErrBlacklistEntryNotFound) {
		t.Fatalf("missing entry: want ErrBlacklistEntryNotFound, got %v", err)
	}
	if _, err := store.GetBlacklistReview(ctx, direct, directSeq+999); !errors.Is(err, rule.ErrBlacklistReviewNotFound) {
		t.Fatalf("missing review: want ErrBlacklistReviewNotFound, got %v", err)
	}
	if err := store.PutBlacklistReview(ctx, rule.BlacklistReview{Symbol: direct, Seq: directSeq + 999}); !errors.Is(err, rule.ErrBlacklistReviewNotFound) {
		t.Fatalf("put missing review: want ErrBlacklistReviewNotFound, got %v", err)
	}
}

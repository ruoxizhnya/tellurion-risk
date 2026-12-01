package rule

import (
	"context"
	"errors"
	"testing"
	"time"
)

// 复核域（I-V31.P6）的判据：申诉/移除必须带理由与审批、历史 append-only、
// 名单入库不得「入库即生效」也不得绕过审批复活已移除条目。

func blacklistReviewNow() time.Time {
	return time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
}

func newBlacklistSvc(t *testing.T) *BlacklistService {
	t.Helper()
	svc, err := NewBlacklistService(BlacklistOptions{
		Store: NewMemoryBlacklistStore(),
		Now:   blacklistReviewNow,
	})
	if err != nil {
		t.Fatalf("NewBlacklistService: %v", err)
	}
	return svc
}

func blacklistEntryFixture(now time.Time) BlacklistEntry {
	return BlacklistEntry{
		Symbol:        "600000.SH",
		Reason:        "立案调查（公告 2026-11-29）",
		Source:        "sse.announcement",
		AnnounceTime:  now.Add(-48 * time.Hour),
		EffectiveFrom: now.Add(-24 * time.Hour),
		ExpiresAt:     now.Add(30 * 24 * time.Hour),
		Severity:      "veto",
		Reviewer:      "risk-ops",
		Status:        BlacklistStatusActive,
	}
}

func seedActiveEntry(t *testing.T, svc *BlacklistService) BlacklistEntry {
	t.Helper()
	return seedActiveEntryInList(t, svc, DefaultBlacklistListID)
}

// seedActiveEntryInList 把条目写进指定名单（多名单用例与「找错名单」反例用）。
func seedActiveEntryInList(t *testing.T, svc *BlacklistService, listID string) BlacklistEntry {
	t.Helper()
	entry := blacklistEntryFixture(blacklistReviewNow())
	got, err := svc.UpsertEntry(context.Background(), listID, entry)
	if err != nil {
		t.Fatalf("seed UpsertEntry(%s): %v", listID, err)
	}
	return got
}

// approveFlow 跑完「申诉 → 另一人审批」，返回申诉记录。
func approveFlow(t *testing.T, svc *BlacklistService) BlacklistReview {
	t.Helper()
	appeal, err := svc.SubmitAppeal(context.Background(), AppealRequest{
		Symbol: "600000.SH", Reason: "公告系同名标的，误杀", Actor: "alice",
	})
	if err != nil {
		t.Fatalf("SubmitAppeal: %v", err)
	}
	approved, err := svc.ApproveAppeal(context.Background(), ApproveAppealRequest{
		Symbol: "600000.SH", Seq: appeal.Seq, Actor: "carol",
	})
	if err != nil {
		t.Fatalf("ApproveAppeal: %v", err)
	}
	return approved
}

func TestBlacklistReviewDomain(t *testing.T) {
	ctx := context.Background()
	now := blacklistReviewNow()

	t.Run("service requires a store", func(t *testing.T) {
		if _, err := NewBlacklistService(BlacklistOptions{}); err == nil {
			t.Fatal("NewBlacklistService must reject a nil store")
		}
	})

	t.Run("ingest requires announce time", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		entry := blacklistEntryFixture(now)
		entry.AnnounceTime = time.Time{}
		if _, err := svc.UpsertEntry(ctx, DefaultBlacklistListID, entry); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams for missing announce_time, got %v", err)
		}
		// 拒收就等于没入库：读不到，历史也没有。
		if _, err := svc.Entry(ctx, DefaultBlacklistListID, entry.Symbol); !errors.Is(err, ErrBlacklistEntryNotFound) {
			t.Fatalf("rejected entry must not be stored, got %v", err)
		}
	})

	t.Run("ingest rejects announce time in the future", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		entry := blacklistEntryFixture(now)
		entry.AnnounceTime = now.Add(time.Minute)
		if _, err := svc.UpsertEntry(ctx, DefaultBlacklistListID, entry); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams for future announce_time（公告未发生不得入名单）, got %v", err)
		}
	})

	t.Run("removal needs reason and a different approver", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		seedActiveEntry(t, svc)

		appeal, err := svc.SubmitAppeal(ctx, AppealRequest{
			Symbol: "600000.SH", Reason: "同名标的误杀", Actor: "alice",
		})
		if err != nil {
			t.Fatalf("SubmitAppeal: %v", err)
		}
		if appeal.Status != ReviewStatusPending || appeal.Kind != ReviewKindAppeal || appeal.Seq == 0 {
			t.Fatalf("appeal record: %+v", appeal)
		}

		// 未审批直接移除：拒，且不落库、不改状态。
		if _, err := svc.Remove(ctx, RemovalRequest{
			Symbol: "600000.SH", Reason: "复核后撤销", ApprovalSeq: appeal.Seq, Actor: "carol",
		}); !errors.Is(err, ErrBlacklistReviewConflict) {
			t.Fatalf("removal without approved appeal: want ErrBlacklistReviewConflict, got %v", err)
		}
		if hist, err := svc.History(ctx, DefaultBlacklistListID, "600000.SH"); err != nil || len(hist) != 1 {
			t.Fatalf("rejected removal must not be recorded: len=%d err=%v", len(hist), err)
		}
		entry, err := svc.Entry(ctx, DefaultBlacklistListID, "600000.SH")
		if err != nil || entry.Status != BlacklistStatusActive {
			t.Fatalf("entry must stay active after rejected removal: %+v err=%v", entry, err)
		}

		// 自批：四眼原则，拒。
		if _, err := svc.ApproveAppeal(ctx, ApproveAppealRequest{
			Symbol: "600000.SH", Seq: appeal.Seq, Actor: "alice",
		}); !errors.Is(err, ErrBlacklistReviewConflict) {
			t.Fatalf("self approval: want ErrBlacklistReviewConflict, got %v", err)
		}

		approved, err := svc.ApproveAppeal(ctx, ApproveAppealRequest{
			Symbol: "600000.SH", Seq: appeal.Seq, Actor: "carol",
		})
		if err != nil {
			t.Fatalf("ApproveAppeal: %v", err)
		}
		if approved.Status != ReviewStatusApproved || approved.DecidedBy != "carol" {
			t.Fatalf("approved record: %+v", approved)
		}

		// 移除缺理由：即使审批齐备也拒，且不落库。
		if _, err := svc.Remove(ctx, RemovalRequest{
			Symbol: "600000.SH", Reason: "  ", ApprovalSeq: appeal.Seq, Actor: "carol",
		}); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("removal without reason: want ErrInvalidParams, got %v", err)
		}

		removal, err := svc.Remove(ctx, RemovalRequest{
			Symbol: "600000.SH", Reason: "复核成立：公告主体非本公司", ApprovalSeq: appeal.Seq, Actor: "carol",
		})
		if err != nil {
			t.Fatalf("Remove: %v", err)
		}
		if removal.Kind != ReviewKindRemoval || removal.Status != ReviewStatusApplied ||
			removal.ApprovalSeq != appeal.Seq || removal.Seq <= appeal.Seq {
			t.Fatalf("removal record: %+v", removal)
		}
		entry, err = svc.Entry(ctx, DefaultBlacklistListID, "600000.SH")
		if err != nil || entry.Status != BlacklistStatusRemoved {
			t.Fatalf("entry must be removed: %+v err=%v", entry, err)
		}
		if BlacklistEntryActiveAt(entry, now) {
			t.Fatal("removed entry must not be active")
		}

		// 同一审批只能消费一次：重复移除 = 冲突。
		if _, err := svc.Remove(ctx, RemovalRequest{
			Symbol: "600000.SH", Reason: "再次撤销", ApprovalSeq: appeal.Seq, Actor: "dave",
		}); !errors.Is(err, ErrBlacklistReviewConflict) {
			t.Fatalf("second removal: want ErrBlacklistReviewConflict, got %v", err)
		}

		// 历史 append-only：申诉（已批准）+ 移除，两条都在，顺序按 seq。
		hist, err := svc.History(ctx, DefaultBlacklistListID, "600000.SH")
		if err != nil {
			t.Fatalf("History: %v", err)
		}
		if len(hist) != 2 {
			t.Fatalf("history must keep both records, got %d: %+v", len(hist), hist)
		}
		if hist[0].Kind != ReviewKindAppeal || hist[0].Status != ReviewStatusApproved ||
			hist[1].Kind != ReviewKindRemoval || hist[1].Status != ReviewStatusApplied {
			t.Fatalf("history order/content: %+v", hist)
		}
	})

	t.Run("appeal requires reason and a known entry", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		seedActiveEntry(t, svc)

		if _, err := svc.SubmitAppeal(ctx, AppealRequest{Symbol: "600000.SH", Actor: "alice"}); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("appeal without reason: want ErrInvalidParams, got %v", err)
		}
		if _, err := svc.SubmitAppeal(ctx, AppealRequest{Symbol: "000001.SZ", Reason: "误杀", Actor: "alice"}); !errors.Is(err, ErrBlacklistEntryNotFound) {
			t.Fatalf("appeal on unknown entry: want ErrBlacklistEntryNotFound, got %v", err)
		}
		if _, err := svc.SubmitAppeal(ctx, AppealRequest{Symbol: "600000.SH", Reason: "   ", Actor: "alice"}); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("blank reason: want ErrInvalidParams, got %v", err)
		}
		if hist, err := svc.History(ctx, DefaultBlacklistListID, "600000.SH"); err != nil || len(hist) != 0 {
			t.Fatalf("rejected appeals must not be recorded: len=%d err=%v", len(hist), err)
		}
	})

	t.Run("duplicate pending appeal is rejected", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		seedActiveEntry(t, svc)
		if _, err := svc.SubmitAppeal(ctx, AppealRequest{Symbol: "600000.SH", Reason: "误杀", Actor: "alice"}); err != nil {
			t.Fatalf("first appeal: %v", err)
		}
		if _, err := svc.SubmitAppeal(ctx, AppealRequest{Symbol: "600000.SH", Reason: "再申诉", Actor: "bob"}); !errors.Is(err, ErrBlacklistReviewConflict) {
			t.Fatalf("second pending appeal: want ErrBlacklistReviewConflict, got %v", err)
		}
	})

	t.Run("unknown appeal cannot be approved", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		seedActiveEntry(t, svc)
		if _, err := svc.ApproveAppeal(ctx, ApproveAppealRequest{Symbol: "600000.SH", Seq: 99, Actor: "carol"}); !errors.Is(err, ErrBlacklistReviewNotFound) {
			t.Fatalf("want ErrBlacklistReviewNotFound, got %v", err)
		}
	})

	t.Run("removal by the appellant is rejected", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		seedActiveEntry(t, svc)
		approved := approveFlow(t, svc)
		if _, err := svc.Remove(ctx, RemovalRequest{
			Symbol: "600000.SH", Reason: "自己撤销", ApprovalSeq: approved.Seq, Actor: "alice",
		}); !errors.Is(err, ErrBlacklistReviewConflict) {
			t.Fatalf("appellant must not execute the removal: want ErrBlacklistReviewConflict, got %v", err)
		}
		if entry, err := svc.Entry(ctx, DefaultBlacklistListID, "600000.SH"); err != nil || entry.Status != BlacklistStatusActive {
			t.Fatalf("entry must stay active: %+v err=%v", entry, err)
		}
	})

	t.Run("ingest must not resurrect a removed entry", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		seedActiveEntry(t, svc)
		approved := approveFlow(t, svc)
		if _, err := svc.Remove(ctx, RemovalRequest{
			Symbol: "600000.SH", Reason: "复核成立", ApprovalSeq: approved.Seq, Actor: "carol",
		}); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		if _, err := svc.UpsertEntry(ctx, DefaultBlacklistListID, blacklistEntryFixture(now)); !errors.Is(err, ErrBlacklistReviewConflict) {
			t.Fatalf("re-ingest of a removed entry must be rejected（不许绕过审批复活）, got %v", err)
		}
		if entry, err := svc.Entry(ctx, DefaultBlacklistListID, "600000.SH"); err != nil || entry.Status != BlacklistStatusRemoved {
			t.Fatalf("entry must stay removed: %+v err=%v", entry, err)
		}
	})

	t.Run("approval of an unknown or already approved appeal", func(t *testing.T) {
		svc := newBlacklistSvc(t)
		seedActiveEntry(t, svc)
		approved := approveFlow(t, svc)
		if _, err := svc.ApproveAppeal(ctx, ApproveAppealRequest{
			Symbol: "600000.SH", Seq: approved.Seq, Actor: "dave",
		}); !errors.Is(err, ErrBlacklistReviewConflict) {
			t.Fatalf("re-approve: want ErrBlacklistReviewConflict, got %v", err)
		}
	})
}

// TestMemoryBlacklistStoreDirect 钉住 Memory Store 本身的读写契约（不经 Service 的事务视图）：
// 端口上每个方法都要能独立工作，否则换成 PG 实现时才会发现「只有 Tx 内那条路是通的」。
func TestMemoryBlacklistStoreDirect(t *testing.T) {
	ctx := context.Background()
	now := blacklistReviewNow()
	store := NewMemoryBlacklistStore()

	entry := blacklistEntryFixture(now)
	if err := store.PutBlacklistEntry(ctx, DefaultBlacklistListID, entry, now); err != nil {
		t.Fatalf("PutBlacklistEntry: %v", err)
	}
	got, err := store.GetBlacklistEntry(ctx, DefaultBlacklistListID, entry.Symbol)
	if err != nil || got.Symbol != entry.Symbol || got.EffectiveFrom.IsZero() {
		t.Fatalf("GetBlacklistEntry: %+v err=%v", got, err)
	}

	seq, err := store.AppendBlacklistReview(ctx, BlacklistReview{
		ListID: DefaultBlacklistListID, Symbol: entry.Symbol,
		Kind: ReviewKindAppeal, Status: ReviewStatusPending,
		Reason: "误杀", Actor: "alice", At: now,
	})
	if err != nil || seq == 0 {
		t.Fatalf("AppendBlacklistReview: seq=%d err=%v", seq, err)
	}
	rec, err := store.GetBlacklistReview(ctx, DefaultBlacklistListID, entry.Symbol, seq)
	if err != nil || rec.Status != ReviewStatusPending {
		t.Fatalf("GetBlacklistReview: %+v err=%v", rec, err)
	}
	rec.Status = ReviewStatusApproved
	rec.DecidedBy = "carol"
	decided := now
	rec.DecidedAt = &decided
	if err := store.PutBlacklistReview(ctx, rec); err != nil {
		t.Fatalf("PutBlacklistReview: %v", err)
	}
	revs, err := store.ListBlacklistReviews(ctx, DefaultBlacklistListID, entry.Symbol)
	if err != nil || len(revs) != 1 || revs[0].Status != ReviewStatusApproved {
		t.Fatalf("ListBlacklistReviews: %+v err=%v", revs, err)
	}

	if _, err := store.GetBlacklistEntry(ctx, DefaultBlacklistListID, "000001.SZ"); !errors.Is(err, ErrBlacklistEntryNotFound) {
		t.Fatalf("missing entry: want ErrBlacklistEntryNotFound, got %v", err)
	}
	if _, err := store.GetBlacklistReview(ctx, DefaultBlacklistListID, entry.Symbol, 99); !errors.Is(err, ErrBlacklistReviewNotFound) {
		t.Fatalf("missing review: want ErrBlacklistReviewNotFound, got %v", err)
	}
	if err := store.PutBlacklistReview(ctx, BlacklistReview{Symbol: entry.Symbol, Seq: 99}); !errors.Is(err, ErrBlacklistReviewNotFound) {
		t.Fatalf("put missing review: want ErrBlacklistReviewNotFound, got %v", err)
	}
}

// TestHistory_RemovedThenRebuiltEntryIsNotClaimed 摘掉外键后，历史必须自己回答归属：
// 申诉 → 条目 removed → 同 symbol 重建新条目 → 读历史，旧申诉仍指向原来那次（entry_state=rebuilt），
// 不被新条目认领；条目彻底不在时 state=absent 且不报错；迁移前无快照的留痕 state=unknown（不臆测）。
func TestHistory_RemovedThenRebuiltEntryIsNotClaimed(t *testing.T) {
	ctx := context.Background()
	svc := newBlacklistSvc(t)
	entry := seedActiveEntry(t, svc)
	mem := svc.store.(*MemoryBlacklistStore)

	appeal, err := svc.SubmitAppeal(ctx, AppealRequest{Symbol: entry.Symbol, Reason: "误杀，请复核", Actor: "alice"})
	if err != nil {
		t.Fatalf("SubmitAppeal: %v", err)
	}
	// 条目没动时必须是 current（反向控制：否则「一律 rebuilt」也能骗过下面的断言）。
	if views, err := svc.History(ctx, DefaultBlacklistListID, entry.Symbol); err != nil ||
		len(views) != 1 || views[0].EntryState != ReviewEntryCurrent {
		t.Fatalf("申诉后未动条目: views=%+v err=%v, want 单条 current", views, err)
	}
	if _, err := svc.ApproveAppeal(ctx, ApproveAppealRequest{Symbol: entry.Symbol, Seq: appeal.Seq, Actor: "bob"}); err != nil {
		t.Fatalf("ApproveAppeal: %v", err)
	}
	if _, err := svc.Remove(ctx, RemovalRequest{
		Symbol: entry.Symbol, Reason: "复核通过，移出名单", Actor: "carol", ApprovalSeq: appeal.Seq,
	}); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// 同一 symbol 重建：公告时刻不同 ⇒ 这是「新的一次条目」，旧申诉不该被它认领。
	// 走 store 直接写是刻意的：ingest 明确拒绝复活 removed 条目，重建属于复核后重新入库的另一条路。
	now := blacklistReviewNow()
	rebuilt := blacklistEntryFixture(now)
	rebuilt.Reason = "重建：第二批公告"
	rebuilt.AnnounceTime = entry.AnnounceTime.Add(72 * time.Hour)
	if err := mem.PutBlacklistEntry(ctx, DefaultBlacklistListID, rebuilt, now); err != nil {
		t.Fatalf("rebuild PutBlacklistEntry: %v", err)
	}

	views, err := svc.History(ctx, DefaultBlacklistListID, entry.Symbol)
	if err != nil {
		t.Fatalf("History(重建后): %v", err)
	}
	if len(views) != 2 {
		t.Fatalf("历史条数 = %d, want 2（申诉 + 移除）", len(views))
	}
	for _, v := range views {
		if v.ListID != DefaultBlacklistListID || v.Symbol != entry.Symbol {
			t.Fatalf("留痕快照丢了名单/标的: %+v", v.BlacklistReview)
		}
		if v.EntryAnnounceTime == nil || !v.EntryAnnounceTime.Equal(entry.AnnounceTime) {
			t.Fatalf("留痕快照的公告时刻被改写: %+v", v.EntryAnnounceTime)
		}
		if v.EntryState != ReviewEntryRebuilt {
			t.Fatalf("seq=%d 条目已被重建，state = %q, want %q（不许被新条目认领）",
				v.Seq, v.EntryState, ReviewEntryRebuilt)
		}
	}

	// 条目彻底不在：历史照样能读，state=absent，不报错、不静默当成新条目。
	mem.mu.Lock()
	delete(mem.entries, entryKey(DefaultBlacklistListID, entry.Symbol))
	mem.mu.Unlock()
	views, err = svc.History(ctx, DefaultBlacklistListID, entry.Symbol)
	if err != nil {
		t.Fatalf("History(条目不存在): %v", err)
	}
	if len(views) != 2 {
		t.Fatalf("条目消失后历史条数 = %d, want 2（历史不随条目消失）", len(views))
	}
	for _, v := range views {
		if v.EntryState != ReviewEntryAbsent {
			t.Fatalf("seq=%d state = %q, want %q", v.Seq, v.EntryState, ReviewEntryAbsent)
		}
	}

	// 迁移前留痕没有公告时刻快照：state=unknown，不猜归属。
	if _, err := mem.AppendBlacklistReview(ctx, BlacklistReview{
		ListID: DefaultBlacklistListID, Symbol: entry.Symbol,
		Kind: ReviewKindAppeal, Status: ReviewStatusPending, Reason: "迁移前留痕", Actor: "legacy", At: now,
	}); err != nil {
		t.Fatalf("AppendBlacklistReview(legacy): %v", err)
	}
	views, err = svc.History(ctx, DefaultBlacklistListID, entry.Symbol)
	if err != nil {
		t.Fatalf("History(legacy): %v", err)
	}
	if last := views[len(views)-1]; last.EntryState != ReviewEntryUnknown {
		t.Fatalf("无快照留痕 state = %q, want %q", last.EntryState, ReviewEntryUnknown)
	}
}

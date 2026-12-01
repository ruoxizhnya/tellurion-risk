package rule

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// 两族可选规则的夹具（E-V31-1 / E-V32-1）。键名与 ADR-046 D1 一致；
// 名单内容按 list_version_hash 内容寻址，不在快照里内联全量标的。
const (
	governanceListHash = "4711a83f1b0f2f3e0df3a44cc7f2b6b5d1c0e9f8a7b6c5d4e3f2a1b0c9d8e7f6"
	governanceParams   = `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov-2026w43","list_version_hash":"` +
		governanceListHash + `","source_policy":"fail_closed"}`
	overnightParams = `{"exposure_cap_multiplier":0.5,"leverage_cap":1.0,"threshold_set_version":"ts-v1"}`
)

// TestBlacklistEntry 覆盖名单模型（I-V31.P2）两件事：
//
//  1. `BlacklistEntry` 入库校验与 PIT 生效判定（缺原因 / 缺有效期即拒，未生效不得提前使用）；
//  2. `governance_blacklist` 的 params 契约：缺内容寻址三字段即拒、未知键 fail-closed、
//     `as_of` 不得为未来时间；两族同存时 version_hash 稳定。
func TestBlacklistEntry(t *testing.T) {
	now := fixedNow()
	valid := BlacklistEntry{
		Symbol:        "600000.SH",
		Reason:        "立案调查（公告 2026-10-20）",
		Source:        "sse.announcement",
		AnnounceTime:  now.Add(-48 * time.Hour),
		EffectiveFrom: now.Add(-24 * time.Hour),
		ExpiresAt:     now.Add(30 * 24 * time.Hour),
		Severity:      "veto",
		Reviewer:      "risk-ops",
		Status:        BlacklistStatusActive,
	}

	t.Run("valid entry is accepted and active in window", func(t *testing.T) {
		if err := ValidateBlacklistEntry(valid); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if !BlacklistEntryActiveAt(valid, now) {
			t.Fatal("entry must be active inside [effective_from, expires_at)")
		}
	})

	t.Run("missing reason is rejected", func(t *testing.T) {
		e := valid
		e.Reason = "  "
		if err := ValidateBlacklistEntry(e); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams, got %v", err)
		}
	})

	t.Run("missing validity window is rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			mutate func(*BlacklistEntry)
		}{
			{"missing effective_from", func(e *BlacklistEntry) { e.EffectiveFrom = time.Time{} }},
			{"missing expires_at", func(e *BlacklistEntry) { e.ExpiresAt = time.Time{} }},
			{"expires before effective", func(e *BlacklistEntry) {
				e.ExpiresAt = e.EffectiveFrom.Add(-time.Hour)
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := valid
				tc.mutate(&e)
				if err := ValidateBlacklistEntry(e); !errors.Is(err, ErrInvalidParams) {
					t.Fatalf("want ErrInvalidParams, got %v", err)
				}
			})
		}
	})

	t.Run("missing identity fields are rejected", func(t *testing.T) {
		for _, mutate := range []func(*BlacklistEntry){
			func(e *BlacklistEntry) { e.Symbol = "" },
			func(e *BlacklistEntry) { e.Source = "" },
			func(e *BlacklistEntry) { e.Status = "" },
			func(e *BlacklistEntry) { e.Status = "published" },
		} {
			e := valid
			mutate(&e)
			if err := ValidateBlacklistEntry(e); !errors.Is(err, ErrInvalidParams) {
				t.Fatalf("want ErrInvalidParams, got %v", err)
			}
		}
	})

	t.Run("not effective before effective_from", func(t *testing.T) {
		if BlacklistEntryActiveAt(valid, valid.EffectiveFrom.Add(-time.Nanosecond)) {
			t.Fatal("entry must not be active before effective_from（名单未生效不得提前使用）")
		}
	})

	t.Run("expired or removed entry is not active", func(t *testing.T) {
		if BlacklistEntryActiveAt(valid, valid.ExpiresAt) {
			t.Fatal("entry must not be active at expires_at（过期条目不得继续拦截）")
		}
		removed := valid
		removed.Status = BlacklistStatusRemoved
		if BlacklistEntryActiveAt(removed, now) {
			t.Fatal("removed entry must not be active")
		}
		noWindow := valid
		noWindow.EffectiveFrom, noWindow.ExpiresAt = time.Time{}, time.Time{}
		if BlacklistEntryActiveAt(noWindow, now) {
			t.Fatal("entry without validity window must not be active")
		}
	})

	t.Run("governance params require content addressing", func(t *testing.T) {
		p, err := ParseGovernanceListParams(json.RawMessage(governanceParams), now)
		if err != nil {
			t.Fatalf("ParseGovernanceListParams: %v", err)
		}
		if p.ListVersionHash != governanceListHash || p.ListID != "gov-2026w43" ||
			p.SourcePolicy != SourcePolicyFailClosed {
			t.Fatalf("parsed params: %+v", p)
		}
		if !p.AsOf.Equal(time.Date(2026, 10, 22, 15, 0, 0, 0, time.UTC)) {
			t.Fatalf("as_of: got %v", p.AsOf)
		}
	})

	t.Run("governance params reject missing or malformed keys", func(t *testing.T) {
		cases := []struct {
			name   string
			params string
		}{
			{"missing list_id", `{"as_of":"2026-10-22T15:00:00Z","list_version_hash":"` + governanceListHash + `","source_policy":"fail_closed"}`},
			{"missing list_version_hash", `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","source_policy":"fail_closed"}`},
			{"missing as_of", `{"list_id":"gov","list_version_hash":"` + governanceListHash + `","source_policy":"fail_closed"}`},
			{"missing source_policy", `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","list_version_hash":"` + governanceListHash + `"}`},
			{"unknown key", `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","list_version_hash":"` + governanceListHash + `","source_policy":"fail_closed","inline_symbols":["600000.SH"]}`},
			{"hash not sha256 hex", `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","list_version_hash":"abc123","source_policy":"fail_closed"}`},
			{"hash uppercase", `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","list_version_hash":"` + strings.ToUpper(governanceListHash) + `","source_policy":"fail_closed"}`},
			{"as_of not rfc3339", `{"as_of":"2026-10-22 15:00:00","list_id":"gov","list_version_hash":"` + governanceListHash + `","source_policy":"fail_closed"}`},
			{"source_policy not fail_closed", `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","list_version_hash":"` + governanceListHash + `","source_policy":"warn"}`},
			{"hash as number", `{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","list_version_hash":123,"source_policy":"fail_closed"}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := ParseGovernanceListParams(json.RawMessage(tc.params), now); !errors.Is(err, ErrInvalidParams) {
					t.Fatalf("want ErrInvalidParams, got %v", err)
				}
				// 写侧同一条口径：未知键 / 缺必填 / 格式不符都在 Revision.Validate 拒。
				rev := Revision{
					RuleID: "gov", Revision: 1, Scope: ScopeGlobal,
					Type: RuleTypeGovernanceBlacklist, Params: json.RawMessage(tc.params),
				}
				if err := rev.Validate(); !errors.Is(err, ErrInvalidParams) {
					t.Fatalf("write side: want ErrInvalidParams, got %v", err)
				}
			})
		}
	})

	t.Run("as_of in the future is rejected", func(t *testing.T) {
		future := `{"as_of":"` + now.Add(time.Hour).Format(time.RFC3339) +
			`","list_id":"gov","list_version_hash":"` + governanceListHash + `","source_policy":"fail_closed"}`
		if _, err := ParseGovernanceListParams(json.RawMessage(future), now); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams, got %v", err)
		}
	})

	t.Run("params must be a JSON object", func(t *testing.T) {
		if _, err := ParseGovernanceListParams(json.RawMessage(`["fail_closed"]`), now); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("want ErrInvalidParams, got %v", err)
		}
	})

	t.Run("read side accepts new families and rejects unknown keys", func(t *testing.T) {
		// 两族同存：读侧只拒未知键，不重校取值域（历史快照仍可读）。
		rules := []SnapshotRule{
			{RuleID: "gov", Revision: 1, Scope: ScopeGlobal, Type: RuleTypeGovernanceBlacklist,
				Params: json.RawMessage(governanceParams)},
			{RuleID: "on", Revision: 1, Scope: ScopeGlobal, Type: RuleTypeOvernightBudget,
				Params: json.RawMessage(overnightParams)},
		}
		for i := range rules {
			h, err := VersionHash(Revision{
				RuleID: rules[i].RuleID, Revision: rules[i].Revision, Scope: rules[i].Scope,
				Type: rules[i].Type, Params: rules[i].Params,
			})
			if err != nil {
				t.Fatalf("VersionHash(%s): %v", rules[i].RuleID, err)
			}
			rules[i].VersionHash = h
		}
		hash, err := SnapshotHash(rules)
		if err != nil {
			t.Fatalf("SnapshotHash: %v", err)
		}
		data, err := json.Marshal(Snapshot{RiskRulesHash: hash, Rules: rules, CreatedAt: now})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if _, err := ParseBundle(data); err != nil {
			t.Fatalf("ParseBundle must accept both optional families, got %v", err)
		}

		// 同一输入反复 derive 必须同 hash（两族同存时 version_hash 稳定）。
		again, err := SnapshotHash(rules)
		if err != nil {
			t.Fatalf("SnapshotHash again: %v", err)
		}
		if again != hash {
			t.Fatalf("snapshot hash drift: %s != %s", again, hash)
		}
		for i := range rules {
			rev := Revision{RuleID: rules[i].RuleID, Revision: 1, Scope: ScopeGlobal,
				Type: rules[i].Type, Params: rules[i].Params}
			h1, err := VersionHash(rev)
			if err != nil {
				t.Fatalf("VersionHash: %v", err)
			}
			if h1 != rules[i].VersionHash {
				t.Fatalf("version_hash drift for %s: %s != %s", rules[i].RuleID, h1, rules[i].VersionHash)
			}
		}

		// 未知键：读侧 fail-closed。
		bad := *new(Snapshot)
		badRules := []SnapshotRule{{RuleID: "gov", Revision: 1, Scope: ScopeGlobal,
			Type: RuleTypeGovernanceBlacklist, VersionHash: rules[0].VersionHash,
			Params: json.RawMessage(`{"as_of":"2026-10-22T15:00:00Z","list_id":"gov","list_version_hash":"` +
				governanceListHash + `","source_policy":"fail_closed","extra":1}`)}}
		badHash, err := SnapshotHash(badRules)
		if err != nil {
			t.Fatalf("SnapshotHash(bad): %v", err)
		}
		bad.RiskRulesHash, bad.Rules, bad.CreatedAt = badHash, badRules, now
		badData, err := json.Marshal(bad)
		if err != nil {
			t.Fatalf("marshal bad: %v", err)
		}
		if _, err := ParseBundle(badData); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("read side must reject unknown key, got %v", err)
		}
	})
}

// TestBlacklistListHash_DelegatesToContracts 名单内容 hash 只有 contracts 一份实现：
// 同一份黄金向量在本仓派生的 hex 必须与 `contracts/risk.BlacklistList.Hash()`
// （v0.13.0 实测取自 core 现实现）**逐字节**相同。
func TestBlacklistListHash_DelegatesToContracts(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	list := BlacklistList{
		ListID: "gl-golden",
		Entries: []BlacklistEntry{
			{
				Symbol:        "600519.SH",
				Reason:        "立案调查",
				Source:        "announcement",
				AnnounceTime:  time.Date(2026, 11, 20, 9, 30, 0, 0, cst),
				EffectiveFrom: time.Date(2026, 11, 21, 0, 0, 0, 0, cst),
				ExpiresAt:     time.Date(2027, 11, 21, 0, 0, 0, 0, cst),
				Status:        BlacklistStatusActive,
			},
			{
				Symbol:        "000001.SZ",
				Reason:        "审计保留意见",
				Source:        "announcement",
				AnnounceTime:  time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC),
				EffectiveFrom: time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC),
				ExpiresAt:     time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
				Severity:      "high",
				Reviewer:      "risk-desk",
				Status:        BlacklistStatusRemoved,
			},
		},
	}
	const want = "c25143abfda269889475e1ee0bf361190c860305ed96fc18c8eb6753513476a2"
	got, err := BlacklistListHash(list)
	if err != nil {
		t.Fatalf("BlacklistListHash: %v", err)
	}
	if got != want {
		t.Fatalf("hash = %s, want %s（与 contracts 黄金向量不同 = 编码漂移，已登记的 list_version_hash 会全部对不上）", got, want)
	}
	utc := list
	utc.Entries = append([]BlacklistEntry(nil), list.Entries...)
	for i := range utc.Entries {
		utc.Entries[i].AnnounceTime = utc.Entries[i].AnnounceTime.UTC()
		utc.Entries[i].EffectiveFrom = utc.Entries[i].EffectiveFrom.UTC()
		utc.Entries[i].ExpiresAt = utc.Entries[i].ExpiresAt.UTC()
	}
	if gotUTC, err := BlacklistListHash(utc); err != nil || gotUTC != want {
		t.Fatalf("折 UTC 后 hash = %s (%v)，want %s（同一时刻不同时区表示必须同 hash）", gotUTC, err, want)
	}
}

// TestListVersion_ContentSelfCheck 写入侧自校验：版本 hash 由本仓名单内容派生，
// 声称值与内容不符必须 fail-closed（不再只校验 64 位小写格式）。
func TestListVersion_ContentSelfCheck(t *testing.T) {
	ctx := context.Background()
	svc := newBlacklistSvc(t)
	seedActiveEntryInList(t, svc, "gov-2026w49")

	entries, err := svc.store.ListBlacklistEntries(ctx, "gov-2026w49")
	if err != nil {
		t.Fatalf("ListBlacklistEntries: %v", err)
	}
	derived, err := BlacklistListHash(BlacklistList{ListID: "gov-2026w49", Entries: entries})
	if err != nil {
		t.Fatalf("BlacklistListHash: %v", err)
	}

	got, err := svc.ListVersion(ctx, "gov-2026w49")
	if err != nil {
		t.Fatalf("ListVersion: %v", err)
	}
	if got != derived {
		t.Fatalf("ListVersion = %s, want %s（必须走 contracts 的同一份编码）", got, derived)
	}
	if err := svc.VerifyListVersion(ctx, "gov-2026w49", derived); err != nil {
		t.Fatalf("VerifyListVersion(正确 hash): %v", err)
	}
	if err := svc.VerifyListVersion(ctx, "gov-2026w49", strings.Repeat("0", 64)); !errors.Is(err, ErrBlacklistHashMismatch) {
		t.Fatalf("内容不符: want ErrBlacklistHashMismatch, got %v", err)
	}

	// 内容一变，旧 hash 立刻对不上（内容寻址，不原地改）。
	second := blacklistEntryFixture(blacklistReviewNow())
	second.Symbol = "000001.SZ"
	if _, err := svc.UpsertEntry(ctx, "gov-2026w49", second); err != nil {
		t.Fatalf("UpsertEntry(second): %v", err)
	}
	if err := svc.VerifyListVersion(ctx, "gov-2026w49", derived); !errors.Is(err, ErrBlacklistHashMismatch) {
		t.Fatalf("名单内容变化后旧 hash 必须失效, got %v", err)
	}
	if newer, err := svc.ListVersion(ctx, "gov-2026w49"); err != nil || newer == derived {
		t.Fatalf("ListVersion 未随内容变化: %s (%v)", newer, err)
	}
}

// TestListVersion_EmptyListIsAddressable 空名单是合法内容：得有稳定 64 位 hash，
// 且与「有一条条目」的名单不同 —— 「算不出来」与「空名单」必须可区分。
func TestListVersion_EmptyListIsAddressable(t *testing.T) {
	ctx := context.Background()
	svc := newBlacklistSvc(t)
	empty, err := svc.ListVersion(ctx, "gov")
	if err != nil {
		t.Fatalf("ListVersion(空名单): %v", err)
	}
	if len(empty) != 64 {
		t.Fatalf("空名单 hash 长度 = %d，want 64", len(empty))
	}
	seedActiveEntryInList(t, svc, "gov")
	nonEmpty, err := svc.ListVersion(ctx, "gov")
	if err != nil {
		t.Fatalf("ListVersion: %v", err)
	}
	if nonEmpty == empty {
		t.Fatal("空名单与非空名单同 hash")
	}
}

// TestCreate_RejectsFutureAsOfOnWritePath 写路径的时钟判定必须真的在路径上（不是函数躺在旁边）：
// 未来 as_of 的规则建不进来（0 行落库），先建合规的再改成未来同样被拒（head / revision / 审计都不动）。
func TestCreate_RejectsFutureAsOfOnWritePath(t *testing.T) {
	svc, store := newHarness(t)
	ctx := context.Background()
	future := `{"as_of":"` + fixedNow().Add(time.Hour).Format(time.RFC3339) + `","list_id":"gov-2026w43","list_version_hash":"` +
		governanceListHash + `","source_policy":"fail_closed"}`

	if _, _, _, err := svc.Create(ctx, CreateRequest{
		RuleID: "gov-future", Scope: ScopeGlobal, Type: RuleTypeGovernanceBlacklist,
		Params: json.RawMessage(future),
	}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Create(未来 as_of): want ErrInvalidParams, got %v", err)
	}
	if defs, err := store.ListDefinitions(ctx, Filter{}); err != nil || len(defs) != 0 {
		t.Fatalf("被拒的 Create 不该落任何行: defs=%+v err=%v", defs, err)
	}

	// 合规版本先落库，再把 as_of 改成未来：update 也必须在路径上拦。
	if _, _, _, err := svc.Create(ctx, CreateRequest{
		RuleID: "gov-ok", Scope: ScopeGlobal, Type: RuleTypeGovernanceBlacklist,
		Params: json.RawMessage(governanceParams),
	}); err != nil {
		t.Fatalf("Create(合规 as_of): %v", err)
	}
	before, err := store.GetDefinition(ctx, "gov-ok")
	if err != nil {
		t.Fatalf("GetDefinition(before): %v", err)
	}
	if _, _, err := svc.Update(ctx, UpdateRequest{
		RuleID: "gov-ok", BaseRevision: before.HeadRevision, Params: json.RawMessage(future),
	}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Update(未来 as_of): want ErrInvalidParams, got %v", err)
	}
	after, err := store.GetDefinition(ctx, "gov-ok")
	if err != nil {
		t.Fatalf("GetDefinition(after): %v", err)
	}
	if after.HeadRevision != before.HeadRevision || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("被拒的 Update 改动了定义: before=%+v after=%+v", before, after)
	}
	if revs, err := store.ListRevisions(ctx, "gov-ok"); err != nil || len(revs) != 1 {
		t.Fatalf("被拒的 Update 不该产生新 revision: len=%d err=%v", len(revs), err)
	}
	if audits, err := svc.Audit(ctx, "gov-ok"); err != nil || len(audits) != 1 {
		t.Fatalf("被拒的 Update 不该留审计: len=%d err=%v", len(audits), err)
	}
}

// seedListEntry 往指定名单写一条指定 symbol 的条目（多名单判据用）。
func seedListEntry(t *testing.T, svc *BlacklistService, ctx context.Context, listID, symbol, reason string) {
	t.Helper()
	entry := blacklistEntryFixture(blacklistReviewNow())
	entry.Symbol = symbol
	entry.Reason = reason
	if _, err := svc.UpsertEntry(ctx, listID, entry); err != nil {
		t.Fatalf("UpsertEntry(%s/%s): %v", listID, symbol, err)
	}
}

// TestListVersion_TwoListsDiffer 两份名单的 hash 必须不同 —— 这正是缺 list_id 时的真缺陷：
// 整表当一份内容，A={600000} 与 B={000001} 会派生出同一个 hash，格式对、内容错，
// consumer 验得过却拿到错的名单。
func TestListVersion_TwoListsDiffer(t *testing.T) {
	ctx := context.Background()
	svc := newBlacklistSvc(t)
	seedListEntry(t, svc, ctx, "gov-a", "600000.SH", "A 名单：立案调查")
	seedListEntry(t, svc, ctx, "gov-b", "000001.SZ", "B 名单：退市整理")

	hashA, err := svc.ListVersion(ctx, "gov-a")
	if err != nil {
		t.Fatalf("ListVersion(gov-a): %v", err)
	}
	hashB, err := svc.ListVersion(ctx, "gov-b")
	if err != nil {
		t.Fatalf("ListVersion(gov-b): %v", err)
	}
	if hashA == hashB {
		t.Fatalf("两份不同名单派生出同一个 hash: %s", hashA)
	}

	// 同一 symbol 可以同时属于两份名单（(list_id, symbol) 主键），互不覆盖。
	seedListEntry(t, svc, ctx, "gov-b", "600000.SH", "B 名单：同名标的另一来源")

	hashAAfter, err := svc.ListVersion(ctx, "gov-a")
	if err != nil {
		t.Fatalf("ListVersion(gov-a, after): %v", err)
	}
	if hashAAfter != hashA {
		t.Fatalf("给 gov-b 加条目污染了 gov-a 的 hash: %s -> %s", hashA, hashAAfter)
	}
	hashBAfter, err := svc.ListVersion(ctx, "gov-b")
	if err != nil {
		t.Fatalf("ListVersion(gov-b, after): %v", err)
	}
	if hashBAfter == hashB {
		t.Fatalf("gov-b 内容变了 hash 没变: %s", hashB)
	}
	if hashBAfter == hashAAfter {
		t.Fatalf("跨名单条目互相干扰：两份名单又同 hash 了: %s", hashBAfter)
	}

	// 拿 A 的 hash 去验 B 必须失败（错名单不许通过校验）。
	if err := svc.VerifyListVersion(ctx, "gov-b", hashA); !errors.Is(err, ErrBlacklistHashMismatch) {
		t.Fatalf("用 gov-a 的 hash 验 gov-b: want ErrBlacklistHashMismatch, got %v", err)
	}
	if err := svc.VerifyListVersion(ctx, "gov-b", hashBAfter); err != nil {
		t.Fatalf("VerifyListVersion(gov-b, 自身 hash): %v", err)
	}
}

// TestListVersion_EntryOrderDoesNotMatter 同一名单、条目书写顺序不同 ⇒ 同一 hash
// （内容寻址对顺序不敏感；顺序变了就换 hash 会让「同一份名单」无法对拍）。
func TestListVersion_EntryOrderDoesNotMatter(t *testing.T) {
	ctx := context.Background()
	svc := newBlacklistSvc(t)
	// 两份名单承载同一组条目，只是插入顺序相反。
	seedListEntry(t, svc, ctx, "order-asc", "600000.SH", "立案调查")
	seedListEntry(t, svc, ctx, "order-asc", "000001.SZ", "退市整理")
	seedListEntry(t, svc, ctx, "order-desc", "000001.SZ", "退市整理")
	seedListEntry(t, svc, ctx, "order-desc", "600000.SH", "立案调查")

	asc, err := svc.ListVersion(ctx, "order-asc")
	if err != nil {
		t.Fatalf("ListVersion(order-asc): %v", err)
	}
	desc, err := svc.ListVersion(ctx, "order-desc")
	if err != nil {
		t.Fatalf("ListVersion(order-desc): %v", err)
	}
	if asc != desc {
		t.Fatalf("同一组条目换书写顺序后 hash 变了: asc=%s desc=%s", asc, desc)
	}
}

// TestListVersion_RequiresListID 名单标识缺失必须拒：不设「空串 → default」的隐式兜底，
// 否则「这条属于哪份名单」又变回下游猜测（迁移给旧行的 default 只是历史归属）。
func TestListVersion_RequiresListID(t *testing.T) {
	ctx := context.Background()
	svc := newBlacklistSvc(t)
	for _, listID := range []string{"", "   ", "\t"} {
		if _, err := svc.ListVersion(ctx, listID); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("ListVersion(%q): want ErrInvalidParams, got %v", listID, err)
		}
		if err := svc.VerifyListVersion(ctx, listID, strings.Repeat("0", 64)); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("VerifyListVersion(%q): want ErrInvalidParams, got %v", listID, err)
		}
		entry := blacklistEntryFixture(blacklistReviewNow())
		if _, err := svc.UpsertEntry(ctx, listID, entry); !errors.Is(err, ErrInvalidParams) {
			t.Fatalf("UpsertEntry(%q): want ErrInvalidParams, got %v", listID, err)
		}
	}
	if entries, err := svc.store.ListBlacklistEntries(ctx, DefaultBlacklistListID); err != nil || len(entries) != 0 {
		t.Fatalf("被拒的写入不该落行: len=%d err=%v", len(entries), err)
	}
}

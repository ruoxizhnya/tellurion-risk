package rule

import (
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
		if err := valid.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if !valid.ActiveAt(now) {
			t.Fatal("entry must be active inside [effective_from, expires_at)")
		}
	})

	t.Run("missing reason is rejected", func(t *testing.T) {
		e := valid
		e.Reason = "  "
		if err := e.Validate(); !errors.Is(err, ErrInvalidParams) {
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
				if err := e.Validate(); !errors.Is(err, ErrInvalidParams) {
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
			if err := e.Validate(); !errors.Is(err, ErrInvalidParams) {
				t.Fatalf("want ErrInvalidParams, got %v", err)
			}
		}
	})

	t.Run("not effective before effective_from", func(t *testing.T) {
		if valid.ActiveAt(valid.EffectiveFrom.Add(-time.Nanosecond)) {
			t.Fatal("entry must not be active before effective_from（名单未生效不得提前使用）")
		}
	})

	t.Run("expired or removed entry is not active", func(t *testing.T) {
		if valid.ActiveAt(valid.ExpiresAt) {
			t.Fatal("entry must not be active at expires_at（过期条目不得继续拦截）")
		}
		removed := valid
		removed.Status = BlacklistStatusRemoved
		if removed.ActiveAt(now) {
			t.Fatal("removed entry must not be active")
		}
		noWindow := valid
		noWindow.EffectiveFrom, noWindow.ExpiresAt = time.Time{}, time.Time{}
		if noWindow.ActiveAt(now) {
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

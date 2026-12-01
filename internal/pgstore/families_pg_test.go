package pgstore

// 真 PG 腿：v2 另两族规则（`governance_blacklist` / `overnight_budget`）必须真的能落库。
//
// 库侧**不缺列**：两族的 params（名单寻址字段 / 阈值集）都装在 `risk.rule_revisions.params`
// JSONB 里，名单条目另有 `risk.blacklist_entries`；缺口只是两张表的 `type CHECK` 词表。
// 本腿同时钉住「能存 ≠ 能启用」：`overnight_budget` 写得进库，但阈值集未校准时
// `ValidateForActivation` 仍拒 —— 落库不该顺带把启用闸门打开。
//
// 需要 `RISK_TEST_DSN`（指向 `*_test` 库）；未设置时 skip（不是假绿）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"

	"tellurion-risk/internal/rule"
)

const (
	// pgGovHash 是 64 位小写 hex（内容寻址格式；由 blacklist_entries 派生，本腿只验格式与往返）。
	pgGovHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// pgGovParams 是 `governance_blacklist` 的完整合法形状（四个键全必填）。
	pgGovParams = `{"list_id":"gov-pg","list_version_hash":"` + pgGovHash + `","as_of":"2026-11-30T00:00:00Z","source_policy":"fail_closed"}`
	// pgOvernightParams 省略 `conservative_default`：缺省必须解析成最保守的 halt。
	pgOvernightParams  = `{"threshold_set_version":"ts-pg-2026w48","exposure_cap_multiplier":0.5,"leverage_cap":1.2}`
	pgOvernightDegrade = `{"threshold_set_version":"ts-pg-2026w48","exposure_cap_multiplier":0.5,` +
		`"leverage_cap":1.2,"conservative_default":"degrade"}`
)

// pgFixedNow 固定真库腿的时钟：写侧时钟判定与 as_of 夹具都按它算，用例不随真实日期过期。
func pgFixedNow() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }

func TestGovernanceBlacklistStoreOnRealPG(t *testing.T) {
	db, ctx := openTestDB(t)
	store := New(db)
	svc, err := rule.New(rule.Options{Store: store, Now: pgFixedNow})
	if err != nil {
		t.Fatalf("rule.New: %v", err)
	}
	now := pgFixedNow()

	t.Run("写入读回：四个字段原样", func(t *testing.T) {
		ruleID := fmt.Sprintf("pg-gov-ok-%d", time.Now().UnixNano())
		registerRuleCleanup(t, db, ruleID)
		if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
			RuleID: ruleID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeGovernanceBlacklist,
			Params: json.RawMessage(pgGovParams),
		}); err != nil {
			t.Fatalf("Create(governance_blacklist) on PG: %v（type CHECK 未纳入该取值时这里是 23514）", err)
		}
		def, err := store.GetDefinition(ctx, ruleID)
		if err != nil {
			t.Fatalf("GetDefinition: %v", err)
		}
		if def.Type != rule.RuleTypeGovernanceBlacklist {
			t.Fatalf("definition.type = %q, want %q", def.Type, rule.RuleTypeGovernanceBlacklist)
		}
		rev, err := store.GetRevision(ctx, ruleID, 1)
		if err != nil {
			t.Fatalf("GetRevision: %v", err)
		}
		p, err := rule.ParseGovernanceListParams(rev.Params, now)
		if err != nil {
			t.Fatalf("ParseGovernanceListParams(读回): %v", err)
		}
		if p.ListID != "gov-pg" || p.ListVersionHash != pgGovHash || p.SourcePolicy != rule.SourcePolicyFailClosed {
			t.Fatalf("读回的名单参数与写入不一致: %+v", p)
		}
		if !p.AsOf.Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("as_of = %s, want 2026-11-30T00:00:00Z", p.AsOf.Format(time.RFC3339))
		}
	})

	t.Run("as_of 为未来：写路径拒收且 0 行落库", func(t *testing.T) {
		// 时钟由 Service.Now 显式传入（与 ParseGovernanceListParams 同口径）：
		// 未来 as_of 必须在写入路径被拒，不能靠「读回来再判」兜底。
		ruleID := fmt.Sprintf("pg-gov-future-%d", time.Now().UnixNano())
		registerRuleCleanup(t, db, ruleID)
		future := `{"list_id":"gov-pg","list_version_hash":"` + pgGovHash +
			`","as_of":"2027-01-01T00:00:00Z","source_policy":"fail_closed"}`
		if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
			RuleID: ruleID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeGovernanceBlacklist,
			Params: json.RawMessage(future),
		}); !errors.Is(err, rule.ErrInvalidParams) {
			t.Fatalf("Create(未来 as_of): want ErrInvalidParams, got %v", err)
		}
		if n := countRuleDefs(t, ctx, db, ruleID); n != 0 {
			t.Fatalf("被拒的 Create 落下了 %d 行", n)
		}

		// 已有合规行不受影响：改成未来 as_of 同样被拒，head 与 revision 都不动。
		okID := fmt.Sprintf("pg-gov-upd-%d", time.Now().UnixNano())
		registerRuleCleanup(t, db, okID)
		if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
			RuleID: okID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeGovernanceBlacklist,
			Params: json.RawMessage(pgGovParams),
		}); err != nil {
			t.Fatalf("Create(合规 as_of): %v", err)
		}
		before, err := store.GetDefinition(ctx, okID)
		if err != nil {
			t.Fatalf("GetDefinition(before): %v", err)
		}
		if _, _, err := svc.Update(ctx, rule.UpdateRequest{
			RuleID: okID, BaseRevision: before.HeadRevision, Params: json.RawMessage(future),
		}); !errors.Is(err, rule.ErrInvalidParams) {
			t.Fatalf("Update(未来 as_of): want ErrInvalidParams, got %v", err)
		}
		after, err := store.GetDefinition(ctx, okID)
		if err != nil {
			t.Fatalf("GetDefinition(after): %v", err)
		}
		if after.HeadRevision != before.HeadRevision || !after.UpdatedAt.Equal(before.UpdatedAt) ||
			after.ActiveRevision != before.ActiveRevision {
			t.Fatalf("被拒的 Update 改动了库内定义: before=%+v after=%+v", before, after)
		}
		if revs, err := store.ListRevisions(ctx, okID); err != nil || len(revs) != 1 {
			t.Fatalf("被拒的 Update 产生了新 revision: len=%d err=%v", len(revs), err)
		}
	})

	t.Run("缺必填 / 未知键：写不进且不落行", func(t *testing.T) {
		cases := []struct{ name, params string }{
			{"缺 list_version_hash", `{"list_id":"gov-pg","as_of":"2026-11-30T00:00:00Z","source_policy":"fail_closed"}`},
			{"未知键", `{"list_id":"gov-pg","list_version_hash":"` + pgGovHash +
				`","as_of":"2026-11-30T00:00:00Z","source_policy":"fail_closed","symbols":["600000.SH"]}`},
			{"source_policy 非 fail_closed", `{"list_id":"gov-pg","list_version_hash":"` + pgGovHash +
				`","as_of":"2026-11-30T00:00:00Z","source_policy":"fail_open"}`},
		}
		for _, tc := range cases {
			ruleID := fmt.Sprintf("pg-gov-bad-%d", time.Now().UnixNano())
			registerRuleCleanup(t, db, ruleID)
			if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
				RuleID: ruleID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeGovernanceBlacklist,
				Params: json.RawMessage(tc.params),
			}); !errors.Is(err, rule.ErrInvalidParams) {
				t.Fatalf("%s: want ErrInvalidParams, got %v", tc.name, err)
			}
			if n := countRuleDefs(t, ctx, db, ruleID); n != 0 {
				t.Fatalf("%s: 被拒的写入留下了 %d 行", tc.name, n)
			}
		}
	})
}

func TestOvernightBudgetStoreOnRealPG(t *testing.T) {
	db, ctx := openTestDB(t)
	store := New(db)
	svc, err := rule.New(rule.Options{Store: store, Now: pgFixedNow})
	if err != nil {
		t.Fatalf("rule.New: %v", err)
	}

	t.Run("写入读回：缺省 conservative_default = halt，且仍不能启用", func(t *testing.T) {
		ruleID := fmt.Sprintf("pg-overnight-halt-%d", time.Now().UnixNano())
		registerRuleCleanup(t, db, ruleID)
		if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
			RuleID: ruleID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeOvernightBudget,
			Params: json.RawMessage(pgOvernightParams),
		}); err != nil {
			t.Fatalf("Create(overnight_budget) on PG: %v（type CHECK 未纳入该取值时这里是 23514）", err)
		}
		rev, err := store.GetRevision(ctx, ruleID, 1)
		if err != nil {
			t.Fatalf("GetRevision: %v", err)
		}
		p, err := rule.ParseOvernightBudgetParams(rev.Params)
		if err != nil {
			t.Fatalf("ParseOvernightBudgetParams(读回): %v", err)
		}
		if p.ConservativeDefault != rule.OvernightConservativeHalt {
			t.Fatalf("conservative_default = %q, want halt（缺省取最保守）", p.ConservativeDefault)
		}
		if p.ConservativeCapMultiplier() != 0 {
			t.Fatalf("ConservativeCapMultiplier = %v, want 0（halt 不给新增敞口）", p.ConservativeCapMultiplier())
		}
		// 落库 ≠ 能启用：阈值集未校准（白名单为空）时闸门必须照拒。
		if p.Calibrated {
			t.Fatalf("Calibrated = true（白名单为空，不该有已校准阈值集）")
		}
		if err := p.ValidateForActivation(); !errors.Is(err, rule.ErrInvalidParams) {
			t.Fatalf("未校准阈值集: want ErrInvalidParams, got %v", err)
		}
	})

	t.Run("写入读回：显式 degrade 保持原值", func(t *testing.T) {
		ruleID := fmt.Sprintf("pg-overnight-degrade-%d", time.Now().UnixNano())
		registerRuleCleanup(t, db, ruleID)
		if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
			RuleID: ruleID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeOvernightBudget,
			Params: json.RawMessage(pgOvernightDegrade),
		}); err != nil {
			t.Fatalf("Create(overnight_budget, degrade): %v", err)
		}
		rev, err := store.GetRevision(ctx, ruleID, 1)
		if err != nil {
			t.Fatalf("GetRevision: %v", err)
		}
		p, err := rule.ParseOvernightBudgetParams(rev.Params)
		if err != nil {
			t.Fatalf("ParseOvernightBudgetParams(读回): %v", err)
		}
		if p.ConservativeDefault != rule.OvernightConservativeDegrade {
			t.Fatalf("conservative_default = %q, want degrade", p.ConservativeDefault)
		}
		if p.ConservativeCapMultiplier() != 0.5 {
			t.Fatalf("ConservativeCapMultiplier = %v, want 0.5", p.ConservativeCapMultiplier())
		}
	})

	t.Run("越域：写不进且不落行", func(t *testing.T) {
		cases := []struct{ name, params string }{
			{"exposure_cap_multiplier 超过 1", `{"threshold_set_version":"ts-pg","exposure_cap_multiplier":1.5,"leverage_cap":1.2}`},
			{"leverage_cap 为 0", `{"threshold_set_version":"ts-pg","exposure_cap_multiplier":0.5,"leverage_cap":0}`},
			{"conservative_default 越出枚举", `{"threshold_set_version":"ts-pg","exposure_cap_multiplier":0.5,` +
				`"leverage_cap":1.2,"conservative_default":"release"}`},
		}
		for _, tc := range cases {
			ruleID := fmt.Sprintf("pg-overnight-bad-%d", time.Now().UnixNano())
			registerRuleCleanup(t, db, ruleID)
			if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
				RuleID: ruleID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeOvernightBudget,
				Params: json.RawMessage(tc.params),
			}); !errors.Is(err, rule.ErrInvalidParams) {
				t.Fatalf("%s: want ErrInvalidParams, got %v", tc.name, err)
			}
			if n := countRuleDefs(t, ctx, db, ruleID); n != 0 {
				t.Fatalf("%s: 被拒的写入留下了 %d 行", tc.name, n)
			}
		}
	})

	t.Run("approve 未校准：拒且库内状态不变", func(t *testing.T) {
		ruleID := fmt.Sprintf("pg-overnight-approve-%d", time.Now().UnixNano())
		registerRuleCleanup(t, db, ruleID)
		if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
			RuleID: ruleID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeOvernightBudget,
			Params: json.RawMessage(pgOvernightParams),
		}); err != nil {
			t.Fatalf("Create(overnight_budget): %v", err)
		}
		before, err := store.GetDefinition(ctx, ruleID)
		if err != nil {
			t.Fatalf("GetDefinition(before): %v", err)
		}

		if _, _, err := svc.Approve(ctx, rule.ApproveRequest{RuleID: ruleID, Revision: 1}); !errors.Is(err, rule.ErrInvalidParams) {
			t.Fatalf("approve 未校准阈值集: want ErrInvalidParams, got %v", err)
		}

		after, err := store.GetDefinition(ctx, ruleID)
		if err != nil {
			t.Fatalf("GetDefinition(after): %v", err)
		}
		if after.ActiveRevision != 0 || after.Status != rule.StatusDraft || after.HeadRevision != before.HeadRevision {
			t.Fatalf("被拒的 approve 改动了库内定义: before=%+v after=%+v", before, after)
		}
		rev, err := store.GetRevision(ctx, ruleID, 1)
		if err != nil {
			t.Fatalf("GetRevision: %v", err)
		}
		if rev.Status != rule.StatusDraft || rev.ApprovedAt != nil {
			t.Fatalf("被拒的 approve 改动了库内 revision: %+v", rev)
		}
		var audits int
		if err := db.QueryRowContext(ctx,
			`SELECT count(*) FROM risk.audit_logs WHERE rule_id = $1`, ruleID).Scan(&audits); err != nil {
			t.Fatalf("count audit rows: %v", err)
		}
		if audits != 1 {
			t.Fatalf("被拒的 approve 留下了审批审计: audit rows = %d, want 1（只有 create）", audits)
		}
	})
}

// TestRuleFamiliesTypeCheckUpgradeOnRealPG 本单之前的库形状（词表 = 旧四类 + parameter_bounds）：
// 两族写不进；跑一遍迁移后旧行原样可读、两族可写、重复执行 no-op。
func TestRuleFamiliesTypeCheckUpgradeOnRealPG(t *testing.T) {
	db, ctx := openTestDB(t)
	store := New(db)
	svc, err := rule.New(rule.Options{Store: store, Now: pgFixedNow})
	if err != nil {
		t.Fatalf("rule.New: %v", err)
	}

	stamp := time.Now().UnixNano()
	legacyID := fmt.Sprintf("pg-fam-legacy-%d", stamp)
	boundsID := fmt.Sprintf("pg-fam-bounds-%d", stamp)
	govID := fmt.Sprintf("pg-fam-gov-%d", stamp)
	overnightID := fmt.Sprintf("pg-fam-overnight-%d", stamp)
	// 两族候选行在建旧形状前先登记清理：被约束拒收时本就没有行，失败也不留残渣。
	registerRuleCleanup(t, db, legacyID, boundsID, govID, overnightID)

	// 1) 升级前已有旧四类与 parameter_bounds 行：收窄/放宽都不能让它们失效。
	if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
		RuleID: legacyID, Scope: rule.ScopeGlobal, Type: rule.RuleTypePositionSizing,
		Params: json.RawMessage(pgPositionSizingParams),
	}); err != nil {
		t.Fatalf("Create(legacy position_sizing): %v", err)
	}
	if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
		RuleID: boundsID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeParameterBounds,
		Params: json.RawMessage(pgBoundsBase),
	}); err != nil {
		t.Fatalf("Create(parameter_bounds): %v", err)
	}

	// 2) 退回本单之前的形状：词表 = 旧四类 + parameter_bounds。
	//    先清掉可能残留的两族行，否则收窄约束的既有行校验会失败（那是别的用例没清干净）。
	for _, typ := range []string{"governance_blacklist", "overnight_budget"} {
		if _, err := db.ExecContext(ctx, `
			DELETE FROM risk.audit_logs
			WHERE rule_id IN (SELECT rule_id FROM risk.rule_defs WHERE type = $1)`, typ); err != nil {
			t.Fatalf("cleanup %s audit rows: %v", typ, err)
		}
		if _, err := db.ExecContext(ctx, `
			DELETE FROM risk.rule_revisions
			WHERE rule_id IN (SELECT rule_id FROM risk.rule_defs WHERE type = $1)`, typ); err != nil {
			t.Fatalf("cleanup %s revisions: %v", typ, err)
		}
		if _, err := db.ExecContext(ctx,
			`DELETE FROM risk.rule_defs WHERE type = $1`, typ); err != nil {
			t.Fatalf("cleanup %s defs: %v", typ, err)
		}
	}
	const priorShape = "'position_sizing','stop_loss','regime','take_profit','parameter_bounds'"
	for _, table := range []string{"rule_defs", "rule_revisions"} {
		if _, err := db.ExecContext(ctx, fmt.Sprintf(
			`ALTER TABLE risk.%s DROP CONSTRAINT IF EXISTS %s_type_check`, table, table)); err != nil {
			t.Fatalf("drop %s_type_check: %v", table, err)
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf(
			`ALTER TABLE risk.%s ADD CONSTRAINT %s_type_check CHECK (type IN (%s))`, table, table, priorShape)); err != nil {
			t.Fatalf("narrow %s_type_check: %v", table, err)
		}
	}

	// 3) 缺口自证：旧形状下两族都写不进。
	for _, tc := range []struct {
		ruleID string
		typ    rule.RuleType
		params string
	}{
		{govID, rule.RuleTypeGovernanceBlacklist, pgGovParams},
		{overnightID, rule.RuleTypeOvernightBudget, pgOvernightParams},
	} {
		_, _, _, err := svc.Create(ctx, rule.CreateRequest{
			RuleID: tc.ruleID, Scope: rule.ScopeGlobal, Type: tc.typ, Params: json.RawMessage(tc.params),
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("旧形状下写 %s: want 23514 check_violation, got %v", tc.typ, err)
		}
		if pgErr.ConstraintName != "rule_defs_type_check" {
			t.Fatalf("%s 检查约束 = %q, want rule_defs_type_check", tc.typ, pgErr.ConstraintName)
		}
		if n := countRuleDefs(t, ctx, db, tc.ruleID); n != 0 {
			t.Fatalf("%s 被拒后留下 %d 行（事务应整体回滚）", tc.typ, n)
		}
	}

	// 4) 迁移两遍（第二遍 = 重放），旧行必须原样可读。
	for round := 1; round <= 2; round++ {
		if err := Migrate(ctx, db); err != nil {
			t.Fatalf("migrate round %d: %v", round, err)
		}
	}
	for _, id := range []string{legacyID, boundsID} {
		if _, err := store.GetDefinition(ctx, id); err != nil {
			t.Fatalf("旧行 %s 升级后读不回: %v", id, err)
		}
		rev, err := store.GetRevision(ctx, id, 1)
		if err != nil {
			t.Fatalf("旧行 %s revision 升级后读不回: %v", id, err)
		}
		if len(rev.Params) == 0 {
			t.Fatalf("旧行 %s params 被清空", id)
		}
	}

	// 5) 迁移后两族可写，且约束仍只有一条（重复执行不得堆约束）。
	if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
		RuleID: govID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeGovernanceBlacklist,
		Params: json.RawMessage(pgGovParams),
	}); err != nil {
		t.Fatalf("迁移后写 governance_blacklist: %v", err)
	}
	if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
		RuleID: overnightID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeOvernightBudget,
		Params: json.RawMessage(pgOvernightParams),
	}); err != nil {
		t.Fatalf("迁移后写 overnight_budget: %v", err)
	}
	for _, id := range []string{govID, overnightID} {
		rev, err := store.GetRevision(ctx, id, 1)
		if err != nil {
			t.Fatalf("GetRevision(%s): %v", id, err)
		}
		if len(rev.Params) == 0 {
			t.Fatalf("%s params 未落库", id)
		}
	}
	assertTypeCheckDefinition(t, ctx, db, "rule_defs")
	assertTypeCheckDefinition(t, ctx, db, "rule_revisions")
}

// countRuleDefs 数某 rule_id 在 risk.rule_defs 的行数（被拒的写入应为 0）。
func countRuleDefs(t *testing.T, ctx context.Context, db *sql.DB, ruleID string) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM risk.rule_defs WHERE rule_id = $1`, ruleID).Scan(&n); err != nil {
		t.Fatalf("count risk.rule_defs(%s): %v", ruleID, err)
	}
	return n
}

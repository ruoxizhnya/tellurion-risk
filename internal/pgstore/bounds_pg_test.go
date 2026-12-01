package pgstore

// 真 PG 腿：`parameter_bounds`（V-33.P2 / I-V36.P2）必须真的能落库。
//
// 背景：内存 Store 与快照读路径早就能用，DDL 的 `type CHECK` 却只列旧四类，
// 于是「规则算得出来、库里写不进去」。本腿补的就是这段缺口：
//
//  1. 四态（缺键 / `null` / 部分登记 / 全部登记）走真库写 → 读回 →
//     `MissingCircuitThresholds()` 判定，不只内存 Store；
//  2. 老库升级：把库退回本单之前的约束形状后，`parameter_bounds` 必须真的写不进
//     （证明缺口真实存在），跑一遍 `Migrate` 后旧四类行仍在、新类型可写、
//     重复执行不报错。
//
// 需要 `RISK_TEST_DSN`（指向 `*_test` 库）；未设置时 skip（不是假绿）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"

	"tellurion-risk/internal/rule"
)

// pgBoundsBase 是边界基线：硬边界全部必填，三个熔断阈值一个都不登记。
const pgBoundsBase = `{"max_position_weight":0.1,"max_leverage":1,"stop_loss_min":0,"stop_loss_max":0.1,` +
	`"industry_exposure_cap":0.3,"style_exposure_cap":0.3,"daily_turnover_cap":0.5,"bounds_version":"pg-2026w48"}`

// pgBoundsWith 在基线上并入额外键（熔断阈值子用例用）。
func pgBoundsWith(extra string) string {
	return strings.TrimSuffix(pgBoundsBase, "}") + "," + extra + "}"
}

// pgPositionSizingParams 是旧四类的合法参数（升级不能让旧行失效的对照）。
const pgPositionSizingParams = `{"target_volatility":0.15,"max_position_weight":0.2,"min_position_weight":0.01,` +
	`"lookback_days":20,"annualization_factor":16.0}`

// openTestDB 打开统一 DSN 的测试库并跑两遍迁移（第二遍即重放自证）。
func openTestDB(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	dsn := requireTestDSN(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 可重放：迁移是启动时逐条跑的幂等 DDL，跑第二遍不得报错。
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate replay: %v", err)
	}
	return db, ctx
}

// registerRuleCleanup 收尾删掉本腿造的行（审计 → revision → 定义，外键顺序）。
func registerRuleCleanup(t *testing.T, db *sql.DB, ruleIDs ...string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range ruleIDs {
			_, _ = db.ExecContext(ctx, `DELETE FROM risk.audit_logs WHERE rule_id = $1`, id)
			_, _ = db.ExecContext(ctx, `DELETE FROM risk.rule_revisions WHERE rule_id = $1`, id)
			_, _ = db.ExecContext(ctx, `DELETE FROM risk.rule_defs WHERE rule_id = $1`, id)
		}
	})
}

// TestParameterBoundsStoreOnRealPG 四态在真库上写 → 读回 → 判定。
func TestParameterBoundsStoreOnRealPG(t *testing.T) {
	db, ctx := openTestDB(t)
	store := New(db)
	svc, err := rule.New(rule.Options{Store: store})
	if err != nil {
		t.Fatalf("rule.New: %v", err)
	}

	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }

	cases := []struct {
		name        string
		key         string
		params      string
		nullKeys    []string
		wantMissing []string
		wantDraw    *float64
		wantDaily   *float64
		wantConsec  *int
	}{
		{
			name:        "缺键：三个阈值都没登记",
			key:         "absent",
			params:      pgBoundsBase,
			wantMissing: []string{"max_drawdown_limit", "daily_loss_limit", "consecutive_loss_limit"},
		},
		{
			name:        "null：等同缺键（库里必须留得住显式 null）",
			key:         "null",
			params:      pgBoundsWith(`"max_drawdown_limit":null,"daily_loss_limit":null,"consecutive_loss_limit":null`),
			nullKeys:    []string{"max_drawdown_limit", "daily_loss_limit", "consecutive_loss_limit"},
			wantMissing: []string{"max_drawdown_limit", "daily_loss_limit", "consecutive_loss_limit"},
		},
		{
			name:        "部分登记：只报剩下的两个",
			key:         "partial",
			params:      pgBoundsWith(`"max_drawdown_limit":0.2`),
			wantMissing: []string{"daily_loss_limit", "consecutive_loss_limit"},
			wantDraw:    f(0.2),
		},
		{
			name:        "全部登记：Missing 为 nil",
			key:         "all",
			params:      pgBoundsWith(`"max_drawdown_limit":0.2,"daily_loss_limit":0.03,"consecutive_loss_limit":5`),
			wantMissing: nil,
			wantDraw:    f(0.2),
			wantDaily:   f(0.03),
			wantConsec:  i(5),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ruleID := fmt.Sprintf("pg-bounds-%s-%d", tc.key, time.Now().UnixNano())
			registerRuleCleanup(t, db, ruleID)

			if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
				RuleID: ruleID,
				Scope:  rule.ScopeGlobal,
				Type:   rule.RuleTypeParameterBounds,
				Params: json.RawMessage(tc.params),
			}); err != nil {
				t.Fatalf("Create(%s) on PG: %v（DDL type CHECK 未纳入 parameter_bounds 时这里是 23514 check_violation）",
					tc.params, err)
			}

			def, err := store.GetDefinition(ctx, ruleID)
			if err != nil {
				t.Fatalf("GetDefinition: %v", err)
			}
			if def.Type != rule.RuleTypeParameterBounds {
				t.Fatalf("definition.type = %q, want %q", def.Type, rule.RuleTypeParameterBounds)
			}
			if def.Status != rule.StatusDraft || def.HeadRevision != 1 {
				t.Fatalf("definition = %+v, want draft head_revision=1", def)
			}

			rev, err := store.GetRevision(ctx, ruleID, 1)
			if err != nil {
				t.Fatalf("GetRevision: %v", err)
			}
			if rev.Type != rule.RuleTypeParameterBounds {
				t.Fatalf("revision.type = %q, want %q", rev.Type, rule.RuleTypeParameterBounds)
			}

			// 显式 null 必须在库里留得住：被静默丢成缺键，就分不清「没登记过」与
			// 「登记了但被库吃掉」。
			if len(tc.nullKeys) > 0 {
				var stored map[string]json.RawMessage
				if err := json.Unmarshal(rev.Params, &stored); err != nil {
					t.Fatalf("decode stored params: %v", err)
				}
				for _, key := range tc.nullKeys {
					raw, ok := stored[key]
					if !ok || string(raw) != "null" {
						t.Fatalf("入库后 %q = %s（present=%v），want 显式 null", key, raw, ok)
					}
				}
			}

			bounds, err := rule.ParseParameterBounds(rev.Params)
			if err != nil {
				t.Fatalf("ParseParameterBounds(读回): %v", err)
			}
			got := rule.CircuitThresholdsOf(bounds)
			if len(got.Missing) != len(tc.wantMissing) {
				t.Fatalf("Missing = %v, want %v", got.Missing, tc.wantMissing)
			}
			for idx, want := range tc.wantMissing {
				if got.Missing[idx] != want {
					t.Fatalf("Missing[%d] = %q, want %q（冻结顺序，告警文本要可对拍）", idx, got.Missing[idx], want)
				}
			}
			assertSameFloat(t, "MaxDrawdownLimit", got.MaxDrawdownLimit, tc.wantDraw)
			assertSameFloat(t, "DailyLossLimit", got.DailyLossLimit, tc.wantDaily)
			if (got.ConsecutiveLossLimit == nil) != (tc.wantConsec == nil) {
				t.Fatalf("ConsecutiveLossLimit = %v, want %v", got.ConsecutiveLossLimit, tc.wantConsec)
			}
			if tc.wantConsec != nil && *got.ConsecutiveLossLimit != *tc.wantConsec {
				t.Fatalf("ConsecutiveLossLimit = %d, want %d", *got.ConsecutiveLossLimit, *tc.wantConsec)
			}
		})
	}
}

func assertSameFloat(t *testing.T, name string, got, want *float64) {
	t.Helper()
	if (got == nil) != (want == nil) {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
	if want != nil && *got != *want {
		t.Fatalf("%s = %v, want %v", name, *got, *want)
	}
}

// TestParameterBoundsTypeCheckUpgradesLegacySchemaOnRealPG 老库升级：
// 旧行不受影响、重复执行不报错、升级后新类型才写得进。
func TestParameterBoundsTypeCheckUpgradesLegacySchemaOnRealPG(t *testing.T) {
	db, ctx := openTestDB(t)
	store := New(db)
	svc, err := rule.New(rule.Options{Store: store})
	if err != nil {
		t.Fatalf("rule.New: %v", err)
	}

	stamp := time.Now().UnixNano()
	legacyID := fmt.Sprintf("pg-bounds-legacy-%d", stamp)
	boundsID := fmt.Sprintf("pg-bounds-upgraded-%d", stamp)
	registerRuleCleanup(t, db, legacyID, boundsID)

	// 1) 升级前先有一条旧四类规则：收窄/放宽约束都不能让它失效。
	if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
		RuleID: legacyID, Scope: rule.ScopeGlobal, Type: rule.RuleTypePositionSizing,
		Params: json.RawMessage(pgPositionSizingParams),
	}); err != nil {
		t.Fatalf("Create(legacy position_sizing): %v", err)
	}

	// 2) 把库退回本单之前的形状（两张表的 type CHECK 只列旧四类）。
	//    先清掉本腿可能残留的 parameter_bounds 行：收窄约束会校验既有行，
	//    残留是别的用例没清干净，不该混进本用例的判据。
	if _, err := db.ExecContext(ctx, `
		DELETE FROM risk.audit_logs
		WHERE rule_id IN (SELECT rule_id FROM risk.rule_defs WHERE type = 'parameter_bounds')`); err != nil {
		t.Fatalf("cleanup stale bounds audit rows: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		DELETE FROM risk.rule_revisions
		WHERE rule_id IN (SELECT rule_id FROM risk.rule_defs WHERE type = 'parameter_bounds')`); err != nil {
		t.Fatalf("cleanup stale bounds revisions: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`DELETE FROM risk.rule_defs WHERE type = 'parameter_bounds'`); err != nil {
		t.Fatalf("cleanup stale bounds defs: %v", err)
	}
	for _, table := range []string{"rule_defs", "rule_revisions"} {
		if _, err := db.ExecContext(ctx, fmt.Sprintf(
			`ALTER TABLE risk.%s DROP CONSTRAINT IF EXISTS %s_type_check`, table, table)); err != nil {
			t.Fatalf("drop %s_type_check: %v", table, err)
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf(
			`ALTER TABLE risk.%s ADD CONSTRAINT %s_type_check
			 CHECK (type IN ('position_sizing','stop_loss','regime','take_profit'))`, table, table)); err != nil {
			t.Fatalf("narrow %s_type_check: %v", table, err)
		}
	}

	// 3) 缺口自证：旧形状下 parameter_bounds 写不进库（这就是本单要补的那一段）。
	_, _, _, err = svc.Create(ctx, rule.CreateRequest{
		RuleID: boundsID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeParameterBounds,
		Params: json.RawMessage(pgBoundsBase),
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("旧形状下写 parameter_bounds: want 23514 check_violation, got %v", err)
	}
	if pgErr.ConstraintName != "rule_defs_type_check" {
		t.Fatalf("检查约束 = %q, want rule_defs_type_check", pgErr.ConstraintName)
	}
	var rejected int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM risk.rule_defs WHERE rule_id = $1`, boundsID).Scan(&rejected); err != nil {
		t.Fatalf("count rejected row: %v", err)
	}
	if rejected != 0 {
		t.Fatalf("被约束拒收的写入留下了 %d 行（事务应整体回滚）", rejected)
	}

	// 4) 跑迁移（两遍 = 可重放），旧行必须原样可读。
	for round := 1; round <= 2; round++ {
		if err := Migrate(ctx, db); err != nil {
			t.Fatalf("migrate round %d: %v", round, err)
		}
	}
	def, err := store.GetDefinition(ctx, legacyID)
	if err != nil {
		t.Fatalf("旧行升级后读不回: %v", err)
	}
	if def.Type != rule.RuleTypePositionSizing || def.HeadRevision != 1 {
		t.Fatalf("旧行被改动: %+v", def)
	}
	legacyRev, err := store.GetRevision(ctx, legacyID, 1)
	if err != nil {
		t.Fatalf("旧行 revision 升级后读不回: %v", err)
	}
	if !strings.Contains(string(legacyRev.Params), `"lookback_days"`) {
		t.Fatalf("旧行 params 被改写: %s", legacyRev.Params)
	}

	// 5) 迁移后：新类型写得进，且约束仍只有一条（重复执行不得堆约束）。
	if _, _, _, err := svc.Create(ctx, rule.CreateRequest{
		RuleID: boundsID, Scope: rule.ScopeGlobal, Type: rule.RuleTypeParameterBounds,
		Params: json.RawMessage(pgBoundsBase),
	}); err != nil {
		t.Fatalf("迁移后写 parameter_bounds: %v", err)
	}
	rev, err := store.GetRevision(ctx, boundsID, 1)
	if err != nil {
		t.Fatalf("GetRevision(parameter_bounds): %v", err)
	}
	bounds, err := rule.ParseParameterBounds(rev.Params)
	if err != nil {
		t.Fatalf("ParseParameterBounds: %v", err)
	}
	if got := bounds.MissingCircuitThresholds(); len(got) != 3 {
		t.Fatalf("Missing = %v, want 三个阈值全未登记", got)
	}

	assertTypeCheckDefinition(t, ctx, db, "rule_defs")
	assertTypeCheckDefinition(t, ctx, db, "rule_revisions")
}

// assertTypeCheckDefinition 断言某表的 type CHECK 恰有一条且已纳入 parameter_bounds。
func assertTypeCheckDefinition(t *testing.T, ctx context.Context, db *sql.DB, table string) {
	t.Helper()
	var (
		count int
		def   string
	)
	if err := db.QueryRowContext(ctx, `
		SELECT count(*), COALESCE(max(pg_get_constraintdef(oid)), '')
		FROM pg_constraint
		WHERE conrelid = ('risk.' || $1)::regclass AND conname = $1 || '_type_check'`,
		table).Scan(&count, &def); err != nil {
		t.Fatalf("read %s_type_check: %v", table, err)
	}
	if count != 1 {
		t.Fatalf("%s_type_check 条数 = %d, want 1", table, count)
	}
	for _, want := range []string{"'position_sizing'", "'stop_loss'", "'regime'", "'take_profit'",
		"'parameter_bounds'", "'governance_blacklist'", "'overnight_budget'"} {
		if !strings.Contains(def, want) {
			t.Fatalf("%s_type_check 缺 %s: %s", table, want, def)
		}
	}
}

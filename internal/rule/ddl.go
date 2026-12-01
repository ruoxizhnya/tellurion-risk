package rule

// migrationStatements 是本仓 DDL 的唯一真相（取向 ①：Go 数组 + 启动时按序执行、幂等、
// 无版本表）。每条都必须能在空库上一次跑完，且可重入。
// 执行入口：cmd/riskservice 启动时调 pgstore.Migrate（= 按序跑本数组）。
// 结构变更必须同步 docs/db-schema.md，结构级变更还要立 ADR。
var migrationStatements = []string{
	`CREATE SCHEMA IF NOT EXISTS risk`,

	`CREATE TABLE IF NOT EXISTS risk.rule_defs (
		rule_id          TEXT PRIMARY KEY,
		scope            TEXT NOT NULL CHECK (scope IN ('global','account','strategy','symbol')),
		type             TEXT NOT NULL CHECK (type IN ('position_sizing','stop_loss','regime','take_profit','parameter_bounds')),
		description      TEXT NOT NULL DEFAULT '',
		head_revision    INTEGER NOT NULL CHECK (head_revision > 0),
		status           TEXT NOT NULL CHECK (status IN ('draft','approved','active','deprecated')),
		active_revision  INTEGER,
		created_at       TIMESTAMPTZ NOT NULL,
		updated_at       TIMESTAMPTZ NOT NULL,
		CHECK ((status = 'active') = (active_revision IS NOT NULL))
	)`,

	`CREATE TABLE IF NOT EXISTS risk.rule_revisions (
		rule_id      TEXT NOT NULL REFERENCES risk.rule_defs(rule_id),
		revision     INTEGER NOT NULL CHECK (revision > 0),
		scope        TEXT NOT NULL CHECK (scope IN ('global','account','strategy','symbol')),
		type         TEXT NOT NULL CHECK (type IN ('position_sizing','stop_loss','regime','take_profit','parameter_bounds')),
		params       JSONB NOT NULL,
		description  TEXT NOT NULL DEFAULT '',
		status       TEXT NOT NULL CHECK (status IN ('draft','approved','active','deprecated')),
		version_hash CHAR(64) NOT NULL,
		created_at   TIMESTAMPTZ NOT NULL,
		approved_at  TIMESTAMPTZ,
		PRIMARY KEY (rule_id, revision),
		UNIQUE (rule_id, version_hash),
		CHECK ((status IN ('approved','active','deprecated')) = (approved_at IS NOT NULL))
	)`,

	`CREATE TABLE IF NOT EXISTS risk.audit_logs (
		seq       BIGSERIAL PRIMARY KEY,
		rule_id   TEXT NOT NULL,
		revision  INTEGER NOT NULL,
		action    TEXT NOT NULL CHECK (action IN ('create','update','approve','deprecate')),
		actor     TEXT NOT NULL DEFAULT '',
		detail    JSONB,
		at        TIMESTAMPTZ NOT NULL
	)`,

	`CREATE INDEX IF NOT EXISTS rule_revisions_status_idx
		ON risk.rule_revisions (rule_id, status)`,

	`CREATE INDEX IF NOT EXISTS audit_logs_rule_idx
		ON risk.audit_logs (rule_id, seq)`,

	// rule_snapshots 是 run 前下发的规则快照（内容寻址；回测结果记 risk_rules_hash）。
	// 同 hash 重复写 = no-op，同 hash 不同内容 = fail-loud（应用层双头 derive 校验）。
	`CREATE TABLE IF NOT EXISTS risk.rule_snapshots (
		risk_rules_hash CHAR(64) PRIMARY KEY CHECK (risk_rules_hash ~ '^[0-9a-f]{64}$'),
		rules           JSONB NOT NULL CHECK (jsonb_typeof(rules) = 'array' AND jsonb_array_length(rules) > 0),
		created_at      TIMESTAMPTZ NOT NULL
	)`,

	// limits 是账户 / 策略 / 标的级限额。本切片只建表：读写路径与端点尚未冻结，
	// 形状按「scope + subject + 限额键」最小键值设计（docs/db-schema.md §1）。
	`CREATE TABLE IF NOT EXISTS risk.limits (
		scope        TEXT NOT NULL CHECK (scope IN ('global','account','strategy','symbol')),
		subject      TEXT NOT NULL DEFAULT '',
		limit_key    TEXT NOT NULL,
		limit_value  NUMERIC NOT NULL,
		updated_at   TIMESTAMPTZ NOT NULL,
		PRIMARY KEY (scope, subject, limit_key),
		CHECK ((scope = 'global') = (subject = ''))
	)`,

	// risk_events 是 run 后异步回传的裁决事件留痕。去重键 (run_id, order_id, event_seq)；
	// raw 保存事件原文（未知字段不丢），payload 是调用方显式给的审计载荷。
	// actor（QT-80）是调用方身份留痕：来自鉴权 claims，不由请求体自报；可空（老行 NULL）。
	`CREATE TABLE IF NOT EXISTS risk.risk_events (
		run_id      TEXT NOT NULL,
		order_id    TEXT NOT NULL,
		event_seq   BIGINT NOT NULL CHECK (event_seq >= 0),
		symbol      TEXT NOT NULL DEFAULT '',
		verdict     TEXT NOT NULL DEFAULT '',
		reason      TEXT NOT NULL DEFAULT '',
		payload     JSONB,
		event_ts    TIMESTAMPTZ NOT NULL,
		raw         JSONB NOT NULL,
		received_at TIMESTAMPTZ NOT NULL,
		actor       TEXT,
		PRIMARY KEY (run_id, order_id, event_seq)
	)`,

	// 老库补列（可空、不回填）：CREATE TABLE IF NOT EXISTS 不会改已存在的表。
	`ALTER TABLE risk.risk_events ADD COLUMN IF NOT EXISTS actor TEXT`,

	// 监控聚合按 event_ts 取时间窗；没有索引时每次读都是全表扫描。
	`CREATE INDEX IF NOT EXISTS risk_events_ts_idx
		ON risk.risk_events (event_ts DESC)`,

	// circuit_orders 是熔断指令下发记录。幂等键 breaker_id = 主键；
	// 载荷身份（action + scope + reason）由应用层比对，command_ts 不参与（重试可换时间）。
	// status 今天只写 'applied'；执行方 ACK 状态待升格 ADR 后再扩。
	`CREATE TABLE IF NOT EXISTS risk.circuit_orders (
		breaker_id  TEXT PRIMARY KEY,
		action      TEXT NOT NULL CHECK (action IN ('halt','cancel_all')),
		scope       TEXT NOT NULL CHECK (scope IN ('global','account','strategy','symbol')),
		reason      TEXT NOT NULL DEFAULT '',
		command_ts  TIMESTAMPTZ NOT NULL,
		status      TEXT NOT NULL DEFAULT 'applied',
		received_at TIMESTAMPTZ NOT NULL
	)`,

	// blacklist_entries 是治理黑名单的名单真相（V-31.P2/P6，ADR-046 D4）。
	// 入库硬约束与 BlacklistEntry.Validate 同口径：原因 / 来源 / 公告时间 / 有效期缺一不可；
	// effective_from/expires_at 构成左闭右开生效窗口——「入库」不等于「已生效」。
	`CREATE TABLE IF NOT EXISTS risk.blacklist_entries (
		list_id         TEXT NOT NULL CHECK (btrim(list_id) <> ''),
		symbol          TEXT NOT NULL CHECK (btrim(symbol) <> ''),
		reason          TEXT NOT NULL CHECK (btrim(reason) <> ''),
		source          TEXT NOT NULL CHECK (btrim(source) <> ''),
		announce_time   TIMESTAMPTZ NOT NULL,
		effective_from  TIMESTAMPTZ NOT NULL,
		expires_at      TIMESTAMPTZ NOT NULL,
		severity        TEXT NOT NULL DEFAULT '',
		reviewer        TEXT NOT NULL DEFAULT '',
		status          TEXT NOT NULL CHECK (status IN ('active','removed')),
		updated_at      TIMESTAMPTZ NOT NULL,
		CHECK (expires_at > effective_from),
		PRIMARY KEY (list_id, symbol)
	)`,

	// blacklist_reviews 是复核留痕（V-31.P6）：append-only，申诉与移除共用一张表。
	// removal 必须带 approval_seq 指向已批准的申诉 ⇒「无审批移除」在库层也不可表达。
	//
	// 不引用 risk.blacklist_entries(symbol)：`I-V31.P3` 起条目主键是 (list_id, symbol)，
	// symbol 单独不再唯一，FK 无法表达「留痕属于哪份名单的哪个 symbol」；而且留痕是审计记录，
	// 不该因为条目被 removed / 重建而受引用约束（历史不能被级联或拒写）。
	`CREATE TABLE IF NOT EXISTS risk.blacklist_reviews (
		seq          BIGSERIAL PRIMARY KEY,
		list_id      TEXT NOT NULL CHECK (btrim(list_id) <> ''),
		symbol       TEXT NOT NULL,
		kind         TEXT NOT NULL CHECK (kind IN ('appeal','removal')),
		status       TEXT NOT NULL CHECK (status IN ('pending','approved','applied')),
		reason       TEXT NOT NULL CHECK (btrim(reason) <> ''),
		approval_seq BIGINT,
		actor        TEXT NOT NULL DEFAULT '',
		decided_by   TEXT NOT NULL DEFAULT '',
		at           TIMESTAMPTZ NOT NULL,
		decided_at   TIMESTAMPTZ,
		-- 留痕自带「那一次条目」的公告时刻快照（条目身份）；迁移前留痕为 NULL（读时 unknown，不臆测）。
		entry_announce_time TIMESTAMPTZ,
		CHECK ((kind = 'removal') = (approval_seq IS NOT NULL)),
		CHECK (kind <> 'appeal' OR status IN ('pending','approved'))
	)`,

	`CREATE INDEX IF NOT EXISTS blacklist_reviews_symbol_idx
		ON risk.blacklist_reviews (symbol, seq)`,

	// parameter_bounds 纳入 `type CHECK`（V-33.P2 / I-V36.P2 的落库面，2026-12-01）：
	// 上面两条 CREATE TABLE 只管空库；已存在的库 `CREATE TABLE IF NOT EXISTS` 不会改约束，
	// 所以旧库靠下面两条 ALTER 放宽词表。**只加词表值**，不动列的语义与其它取值域。
	//
	// 可重放 / 兼容：
	//   - 旧四类行仍在新词表内，`ADD CONSTRAINT` 的既有行校验必然通过 ⇒ 旧行不受影响；
	//   - 整个 DO 块是一个隐式事务：drop 与 add 之间没有「约束缺失」的时间窗，
	//     并发写入不会在窗口里塞进非法 type；
	//   - DO 块先看约束定义是否已含 parameter_bounds，已含即 no-op ⇒ 重复执行不报错、
	//     不重建约束、不每次启动重扫表。
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.rule_defs'::regclass
			  AND conname = 'rule_defs_type_check'
			  AND pg_get_constraintdef(oid) LIKE '%parameter_bounds%'
		) THEN
			ALTER TABLE risk.rule_defs DROP CONSTRAINT IF EXISTS rule_defs_type_check;
			ALTER TABLE risk.rule_defs ADD CONSTRAINT rule_defs_type_check
				CHECK (type IN ('position_sizing','stop_loss','regime','take_profit','parameter_bounds'));
		END IF;
	END
	$$`,

	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.rule_revisions'::regclass
			  AND conname = 'rule_revisions_type_check'
			  AND pg_get_constraintdef(oid) LIKE '%parameter_bounds%'
		) THEN
			ALTER TABLE risk.rule_revisions DROP CONSTRAINT IF EXISTS rule_revisions_type_check;
			ALTER TABLE risk.rule_revisions ADD CONSTRAINT rule_revisions_type_check
				CHECK (type IN ('position_sizing','stop_loss','regime','take_profit','parameter_bounds'));
		END IF;
	END
	$$`,

	// governance_blacklist / overnight_budget 纳入 `type CHECK`（V-31.P2 / V-32.P2 的落库面，2026-12-01）：
	// 与上面两条 parameter_bounds 迁移同模式（只前滚：不改已合并的迁移与更早的 CREATE TABLE，
	// 靠新的 DO 块把旧库与空库都收敛到同一形状）。
	//
	// 库侧**不缺列**：两族的 params（名单寻址字段 `list_id`/`list_version_hash`/`as_of`/`source_policy`，
	// 阈值集的 `threshold_set_version`/乘数/`conservative_default`）都装在 `rule_revisions.params` JSONB 里；
	// 名单条目本身另有 `risk.blacklist_entries`。所以这里只放宽词表，不新增列
	// （不塞没有写入方认领的列：`list_id` 列归 `I-V31.P3/P5`，见 docs/db-schema.md §7.5）。
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.rule_defs'::regclass
			  AND conname = 'rule_defs_type_check'
			  AND pg_get_constraintdef(oid) LIKE '%governance_blacklist%'
			  AND pg_get_constraintdef(oid) LIKE '%overnight_budget%'
		) THEN
			ALTER TABLE risk.rule_defs DROP CONSTRAINT IF EXISTS rule_defs_type_check;
			ALTER TABLE risk.rule_defs ADD CONSTRAINT rule_defs_type_check
				CHECK (type IN ('position_sizing','stop_loss','regime','take_profit','parameter_bounds',
				                'governance_blacklist','overnight_budget'));
		END IF;
	END
	$$`,

	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.rule_revisions'::regclass
			  AND conname = 'rule_revisions_type_check'
			  AND pg_get_constraintdef(oid) LIKE '%governance_blacklist%'
			  AND pg_get_constraintdef(oid) LIKE '%overnight_budget%'
		) THEN
			ALTER TABLE risk.rule_revisions DROP CONSTRAINT IF EXISTS rule_revisions_type_check;
			ALTER TABLE risk.rule_revisions ADD CONSTRAINT rule_revisions_type_check
				CHECK (type IN ('position_sizing','stop_loss','regime','take_profit','parameter_bounds',
				                'governance_blacklist','overnight_budget'));
		END IF;
	END
	$$`,

	// blacklist_entries 加 list_id（I-V31.P3 名单版本内容寻址，2026-12-01）：
	// 旧行归到 'default'（`rule.DefaultBlacklistListID`）——**明确定义的历史归属**，不留空串
	// 让下游猜名单归属；加完立刻撤掉默认值，新写入必须显式给 list_id（空串由 CHECK 拒）。
	// 可重放：ADD COLUMN IF NOT EXISTS / ALTER COLUMN DROP DEFAULT 都是幂等的。
	`ALTER TABLE risk.blacklist_entries ADD COLUMN IF NOT EXISTS list_id TEXT NOT NULL DEFAULT 'default'`,
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'risk' AND table_name = 'blacklist_entries'
			  AND column_name = 'list_id' AND column_default IS NULL
		) THEN
			ALTER TABLE risk.blacklist_entries ALTER COLUMN list_id DROP DEFAULT;
		END IF;
	END
	$$`,
	// 旧库的 ADD COLUMN 不会带上列级 CHECK：补一条同名的（空库由上面 CREATE TABLE 自动生成同名约束）。
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.blacklist_entries'::regclass
			  AND conname = 'blacklist_entries_list_id_check'
		) THEN
			ALTER TABLE risk.blacklist_entries
				ADD CONSTRAINT blacklist_entries_list_id_check CHECK (btrim(list_id) <> '');
		END IF;
	END
	$$`,
	// 复核留痕自带名单与条目快照（I-V31.P3 摘外键的配套，2026-12-01）：
	// `list_id` 旧行归 `default`（迁移前复核面只寻址默认名单），`entry_announce_time`
	// 迁移前无法回填（当时的留痕没记过条目公告时刻），保持 NULL ⇒ 读时 state=unknown，不臆测。
	`ALTER TABLE risk.blacklist_reviews ADD COLUMN IF NOT EXISTS list_id TEXT NOT NULL DEFAULT 'default'`,
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'risk' AND table_name = 'blacklist_reviews'
			  AND column_name = 'list_id' AND column_default IS NULL
		) THEN
			ALTER TABLE risk.blacklist_reviews ALTER COLUMN list_id DROP DEFAULT;
		END IF;
	END
	$$`,
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.blacklist_reviews'::regclass
			  AND conname = 'blacklist_reviews_list_id_check'
		) THEN
			ALTER TABLE risk.blacklist_reviews
				ADD CONSTRAINT blacklist_reviews_list_id_check CHECK (btrim(list_id) <> '');
		END IF;
	END
	$$`,
	`ALTER TABLE risk.blacklist_reviews ADD COLUMN IF NOT EXISTS entry_announce_time TIMESTAMPTZ`,
	// 复核留痕对条目 symbol 的外键随主键换复合而不可表达（symbol 单独不再唯一），
	// 且留痕是审计记录不该被条目生命周期约束：旧库显式摘掉（新库已不再建）。
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.blacklist_reviews'::regclass
			  AND conname = 'blacklist_reviews_symbol_fkey'
		) THEN
			RETURN;
		END IF;
		ALTER TABLE risk.blacklist_reviews DROP CONSTRAINT blacklist_reviews_symbol_fkey;
	END
	$$`,
	// 主键从 (symbol) 换成 (list_id, symbol)：同一标的可以同时属于多份名单（互不覆盖）。
	// 可重放：先看现有主键定义是否已含 list_id，已含即 no-op；drop+add 在同一隐式事务里，
	// 没有「无主键」的时间窗；旧行全在同一份名单内，故复合主键必然可建。
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'risk.blacklist_entries'::regclass
			  AND contype = 'p'
			  AND pg_get_constraintdef(oid) LIKE '%list_id%'
		) THEN
			ALTER TABLE risk.blacklist_entries DROP CONSTRAINT IF EXISTS blacklist_entries_pkey;
			ALTER TABLE risk.blacklist_entries
				ADD CONSTRAINT blacklist_entries_pkey PRIMARY KEY (list_id, symbol);
		END IF;
	END
	$$`,
}

// Migrations 返回迁移语句的副本（调用方不能改到内部数组）。
func Migrations() []string {
	out := make([]string, len(migrationStatements))
	copy(out, migrationStatements)
	return out
}

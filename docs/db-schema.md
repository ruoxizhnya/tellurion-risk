---
status: active
last-verified: 2026-12-01
verified-by: 2026-12-01 `contracts v0.13.0` 对齐（§7.5 增 `parameter_bounds` 第三族与熔断阈值「未登记 ≠ 0」口径；名单内容 hash 委托 contracts 唯一编码）；此前 2026-11-11 文档对齐审计 —— 限额双 owner 已收口（`SVC-CORE-RISK-RETIRE` 2026-11-09 + `SVC-RISK-G3` 2026-11-10）：core `risk_manager.*` / `alert.*` 阈值已删、`resolve_enabled` 出厂 `true`、消费走 `contracts/risk` + `risk.PolicyFromSnapshot`；此前 SVC-RISK-G2（迁移重放腿 + 跨 schema 写护栏 + `risk.limits` 未启用定死）
---

# DB Schema — tellurion-risk

> **所有权声明**：本仓**拥有 `risk` schema 的 DDL**：规则定义、版本、快照、限额、裁决事件、熔断指令、审计。是这组表的唯一写者。
> 上级依据：`tellurion:docs/design/qt-decoupling/data-service-contract-and-ownership.md` §1 —— **DDL 只有一个 owner**，同一个 PG 实例、每服务一个 schema，将来拆库是"按 schema 搬走"而不是重写。
> 本文件是本仓表结构的**唯一真相源**：代码里的建表语句与它不一致时，**改代码**；要改表结构，先改本文件（结构级变更还要立 ADR）。

## 1. 归属表

| 表 | 内容 | 现状 |
|---|---|---|
| `risk.rule_defs` | 规则定义（类型 / 参数归属 / 适用范围），`head_revision` 指向当前 head，`active_revision` 指向生效版本 | ✅ DDL + Memory/PG Store（2026-10-24） |
| `risk.rule_revisions` | 版本追加 + 审批状态（draft→approved→active→deprecated）+ `version_hash` | ✅ 同上 |
| `risk.rule_snapshots` | run 前下发的规则快照（内容寻址；回测结果记 `risk_rules_hash`） | ✅ DDL + Memory/PG 读写（`internal/rule/snapshot.go` / `store.go` / `internal/pgstore`） |
| `risk.limits` | 账户 / 策略 / 标的级限额 | 🔶 DDL 已落（2026-10-24）；**未启用、无写者**（2026-11-07 SVC-RISK-G2 定死，见 §7.4）：限额走 `rule_snapshots`；启用前置 = 本仓限额端点（另立单）；消费方已于 2026-11-09 就位（走 resolve 内联快照），但端点仍未建 ⇒ 不启用 |
| `risk.risk_events` | 裁决事件留痕（run 后异步批量回传；去重键 `run_id + order_id + event_seq`，`raw` 保留原文）；监控的**唯一读源**（敞口 / 告警 / evaluate） | ✅ DDL + Memory/PG（2026-10-24，X3c；监控读取 2026-10-24） |
| `risk.circuit_orders` | 熔断指令下发记录（幂等键 `breaker_id`；载荷身份 action + scope + reason） | ✅ DDL + Memory/PG（2026-10-24，X3d） |
| `risk.audit_logs` | **规则与审批的操作审计**（谁改了哪条规则、谁批的） | 🔶 DDL 已落（**新表**，与现 `audit_logs` 无关、不复用——后者是 ADR-017 鉴权访问审计（`tellurion:pkg/auth` 写入），留 core） |
| `risk.blacklist_entries` | 治理黑名单的**名单真相**（V-31.P2）：`list_id` + `symbol` / `reason` / `source` / `announce_time` / 生效窗口 / `status` | ✅ DDL + Memory/PG（2026-12-01，`RISK-V2-W2-BLACKLIST-REVIEW`；`list_id` 同日补落，`I-V31.P3` 名单版本内容寻址） |
| `risk.blacklist_reviews` | 复核留痕（V-31.P6）：申诉与移除**共用一张 append-only 表**，移除必须引用已批准申诉 | ✅ DDL + Memory/PG（2026-12-01，同上） |

**约束（2026-10-23 落地）**：

- `rule_defs`：`PRIMARY KEY (rule_id)`；`CHECK (scope IN (...))` 与 Go 侧冻结枚举**同源**；
  `CHECK (type IN (...))` 是 Go 侧 `ruleTypes` 的**子集**——能解析 ≠ 能落库，词表外取值在库层就写不进（§7.5）；
  `CHECK ((status = 'active') = (active_revision IS NOT NULL))` —— 定义级 status 只表达「有没有生效 revision」。
  **2026-12-01（v2 三族落库）**：`type` 词表新增 `parameter_bounds`、`governance_blacklist`、`overnight_budget`
  （分两笔迁移、同 `DO` 块模式，见 §4），旧四类取值与其它列语义一字未改；词表现与 Go 侧 `ruleTypes` 七值**逐项一致**。
- `rule_revisions`：`PRIMARY KEY (rule_id, revision)` + `UNIQUE (rule_id, version_hash)`；
  `CHECK ((status IN ('approved','active','deprecated')) = (approved_at IS NOT NULL))` —— 未批准过的 revision 不得带批准时间。
- `audit_logs`：`seq BIGSERIAL PRIMARY KEY`；`action CHECK IN ('create','update','approve','deprecate')`；**不设更新路径**（只追加）。
- `rule_snapshots`：`PRIMARY KEY (risk_rules_hash)`;
  `CHECK (risk_rules_hash ~ '^[0-9a-f]{64}$')`;
  `CHECK (jsonb_typeof(rules) = 'array' AND jsonb_array_length(rules) > 0)` —— 快照至少含一条生效规则。
  应用层双头护栏：写入与读取都重新 derive hash 比对（`ErrSnapshotMismatch` fail-loud）；
  同 hash 重复写 = no-op，同 hash 不同内容 = 拒收（不许静默覆盖，docs/ARCHITECTURE.md §9.5）。
- `limits`（2026-10-24 建表）：`PRIMARY KEY (scope, subject, limit_key)`；
  `CHECK (scope IN (...))` 与 Go 侧冻结枚举同源；`CHECK ((scope = 'global') = (subject = ''))` ——
  `global` 无主体，其余 scope 必须给主体（账户 id / 策略 id / 标的代码）。
  **2026-10-26（QT-74 ⑤）定性为遗留空表**：限额的真相是 `rule_snapshots.rules[].params`（§7），
  本表**无生产者、无读方**，不冻结 `limit_key`；将来若要启用，先立单 + 改本节。
- `risk_events`（2026-10-24，X3c）：`PRIMARY KEY (run_id, order_id, event_seq)` —— 去重键即主键；
  `CHECK (event_seq >= 0)`；`raw JSONB NOT NULL` 保存事件原文（未知字段不丢），
  `payload JSONB` 是调用方显式给的审计载荷；`received_at` 由服务端盖，`event_ts` 是调用方时间。
  写入按批事务：任何一条失败整批回滚；主键冲突 = duplicate（`ON CONFLICT DO NOTHING` 计数，不算失败）。
  **监控读取（2026-10-24）**：按 `event_ts` 时间窗读取，新增索引
  `risk_events_ts_idx ON risk.risk_events (event_ts DESC)`；告警投影只认 `verdict='alert'` 且 `payload`
  合法（`rule` / `severity` / `message`），非法投影计入 `invalid_events` 而不是静默丢弃。
  **actor 留痕（2026-11-07，QT-80）**：新增 `actor TEXT`（可空，老行 NULL，**不回填**；`ALTER TABLE ... ADD COLUMN IF NOT EXISTS` 与建表语句同走 `rule.Migrations()`）。取值来自鉴权 claims（`username` 优先、缺失退 `subject`；open-access 取常量 `open-access`），**不由请求体自报**；空串落库为 NULL。`actor` 不参与去重键、不做鉴权。**不写 `risk.audit_logs` 审计行**：那张表的 `action` 枚举只允许规则动作，事件不是规则动作。
- `circuit_orders`（2026-10-24，X3d）：`PRIMARY KEY (breaker_id)` —— 幂等键即主键；
  `CHECK (action IN ('halt','cancel_all'))` 与 Go 侧冻结枚举同源；`scope` 复用规则的冻结枚举；
  `status` 今天只写 `'applied'`（执行方 ACK 状态待升格 ADR）；`received_at` 与 `command_ts` 分开存。
- `version_hash` 由 `rule_id + revision + scope + type + 规范化 params` 派生（域 `tellurion.risk_rule_version_hash.v1`），
  不含 `description` / `status` / 时间（见 `docs/adr/0002-规则版本-hash-与审批状态机的裁决.md`）。
- `blacklist_entries`（2026-12-01，V-31.P2/P6；`I-V31.P3` 起加 `list_id`）：
  `PRIMARY KEY (list_id, symbol)` —— 同一标的可以同时属于多份名单、互不覆盖（`list_id` 缺失时是单表一份，
  多名单会共用同一个内容 hash）。`list_id` `NOT NULL` 且 `CHECK (btrim(list_id) <> '')`、**无列默认值**：
  新写入漏 `list_id` 被库拒（23502），不靠应用层自觉；迁移给旧行的 `'default'`（`rule.DefaultBlacklistListID`）
  是**明确定义的历史归属**，不是新写入的兜底。
  `CHECK (btrim(symbol) <> '')` / `CHECK (btrim(reason) <> '')` / `CHECK (btrim(source) <> '')`
  与 `BlacklistEntry.Validate` 同口径（缺原因 / 来源 / 公告时间即拒入库）；
  `CHECK (expires_at > effective_from)` 保证生效窗口非空。**生效判定不在库层**：
  消费方按 `[effective_from, expires_at)` 左闭右开判 PIT——入库 ≠ 已生效。
  `status` 只有 `active` / `removed`；`removed` **只能**由复核流程产生，ingest 不得复活（服务层拒，`ErrBlacklistReviewConflict`）。
- `blacklist_reviews`（2026-12-01，V-31.P6）：`seq BIGSERIAL PRIMARY KEY` 是全局单调的历史序号；
  `symbol` **不引用** `blacklist_entries`：复合主键后 `symbol` 单独不再唯一，且留痕是审计记录，
  不该被条目 removed / 重建约束（旧库该外键由迁移显式摘除）。
  摘外键的配套是**留痕自带快照**：`list_id`（旧行归 `default`）+ `symbol` + `entry_announce_time`
  （那一次条目的公告时刻 = 条目身份；迁移前留痕为 `NULL`，无法回填也不臆测）。
  读历史时据此给出 `entry_state`：`current`（条目仍是那一次且 active）/ `removed`（条目已被移除）/
  `rebuilt`（同名单同 symbol 又有条目但公告时刻不同 ⇒ 旧留痕不被新条目认领）/
  `absent`（条目已不在，历史照读不报错）/ `unknown`（迁移前留痕无快照）。
  `CHECK (kind IN ('appeal','removal'))`；
  `CHECK ((kind = 'removal') = (approval_seq IS NOT NULL))` —— **「无审批移除」在库层不可表达**；
  `CHECK (kind <> 'appeal' OR status IN ('pending','approved'))` —— 申诉只有待决/已批准两态（`applied` 只属移除）。
  本表**只追加**：审批是 `pending → approved` 的状态跃迁（`decided_by` / `decided_at` 回填），不删行、不改内容。

**红线**：`risk` schema 只有本仓能写；内核与实盘只经 port 读快照、经端口回传事件。

> **两个 "audit" 不是一回事**（容易混）：
> - `audit` **schema**（`audit.message_log`）＝ **事件存储**，由 core 的 `pkg/eventstore` / `pkg/msgbus` 写，用于消息重放；**不出仓**（repo-inventory U4）。
> - `risk.audit_logs` ＝ **人操作审计**（规则变更 / 审批 / 熔断指令），由本仓写。
> 不要因为都叫 audit 就把它们合并——一个是"系统发生了什么"，一个是"人做了什么"。

## 2. 只读输入（不属于本仓，禁止写入）

| 数据 | 真实 owner |
|---|---|
| 订单 / 成交 / 持仓 | core（实盘运行域） |
| 回测结果 | core / `run` |
| 账户资金 | 券商柜台（经 broker 网关） |

本仓**不持有**订单与持仓真相 —— 它只裁决"这单能不能下"。

## 3. 红线

1. **同步裁决不出仓**：`CheckOrder` 永不走 HTTP（每笔多一次网络跳 = 实盘不可接受）。
2. **规则必须版本化**：任何生效变更都产生新 `version_hash`；回测结果记 `risk_rules_hash`。
3. **快照内容寻址、永不失效**：`/snapshots/{hash}` 的缓存按 hash，不按时间。
4. **熔断指令幂等**：重复下发不重复执行（幂等键）。
5. **审批不可绕过**：`draft → approved → active` 状态机之外没有第二条路。

## 4. 建表与迁移

**现状（必须先知道）**：core 的迁移是「**启动时按序执行一组幂等 DDL**」——唯一真相是 `pkg/storage/postgres.go` 的 `migrationStatements()` 数组（`migrate()` 在服务启动时逐条跑）；**没有版本表、没有 down、没有执行记录**（有意取舍，理由见 core 的 `migrations/README.md`）。`migrations/`（14 个）与 `docs/migrations/`（25 个）里的 `.sql` 是**历史镜像，不执行**——改它们不会改库。

**本仓约定**（从建仓第一天执行）：

- **执行机制已定（取向 ①，2026-10-23）**：Go 数组 + 启动执行、幂等、无版本表 —— 语句本体在
  `internal/rule/ddl.go` 的 `migrationStatements`，由 `rule.Migrations()` 交出副本。
  **执行入口（2026-10-24）**：`internal/pgstore.Migrate` 按序执行该数组；`cmd/riskservice` 在 DSN 非空时
  启动即 Ping → Migrate → 装配 PG Store（空 DSN 退回 Memory 并告警）。
  取向 ② 的重估条件不变（服务数 ≥3 或出现"必须先降级"需求）。
- 不另建 `migrations/*.sql`：本仓 DDL 的唯一真相是 `internal/rule/ddl.go` 的 Go 数组；`.sql` 会把真相劈成两份。
  （本节原先的「迁移文件只放 `migrations/`」随取向 ① 作废。）
- **只前滚**：已合并的迁移不改；修错靠新增一条。
- 每条必须可重入（`IF NOT EXISTS` / `IF EXISTS`），且能在空库上一次跑完。
- **放宽既有 `CHECK` 的写法（2026-12-01，`parameter_bounds` 首个实例）**：`CREATE TABLE IF NOT EXISTS`
  改不了已存在的表，所以旧库的 `type CHECK` 靠 `DO $$ … $$` 块放宽——先查 `pg_constraint`
  （约束定义是否已含新取值），未含才在**同一个隐式事务**里 `DROP CONSTRAINT IF EXISTS` + `ADD CONSTRAINT`。
  这样：重复执行 no-op（不报错、不重建约束、不每次启动重扫表）、旧行仍在新词表内故迁移必然通过、
  drop 与 add 之间没有「约束缺失」的时间窗（并发写入塞不进非法 type）。
- 跨 schema 取数只走**只读视图或 API**；出现 `join` 别人的表就是边界腐化的第一信号。
- 结构变更的同步义务：本文件 + `docs/ARCHITECTURE.md` 的「数据归属」节必须同一次提交里更新。

## 5. 已裁决

- **迁移取向 ①（2026-10-23）**：Go 数组 + 启动执行、幂等、无版本表（见 §4）。
- **rule_defs 双指针（2026-10-23）**：`head_revision`（编辑头）+ `active_revision`（生效版本）分开存。
  新建 draft 修订**不清空** `active_revision`：runtime 仍应拿到当前生效版本，直到新版本被批准。
  定义级 `status` 因此只表达「有没有生效 revision」（`active` / `draft`），**head 自身的 draft/active 由 revision 行表达**
  （API 列表的 `status` 取 head revision 的状态）。裁决落 `docs/adr/0002-规则版本-hash-与审批状态机的裁决.md`。
- **`version_hash` 域（2026-10-23）**：`tellurion.risk_rule_version_hash.v1`，本仓暂为唯一 owner
  （contracts 的 canonical 域表没有 risk 域）。
- **`risk_rules_hash` 域（2026-10-23，X3b）**：`tellurion.risk_snapshot_hash.v1`。**2026-11-11 起该常量、
  快照形状与编码器唯一真相在 `contracts/risk`**（ADR-040；本仓 `SnapshotHash` 委托 `Snapshot.Hash()`，
  `DomainSnapshotHash` 是契约常量别名）。由**排序后的 active revision 内容**（rule_id / revision / scope / type /
  规范化 params / version_hash）派生，**不含 `created_at`**——同一内容永远同一 hash，缓存按 hash 永不失效；
  hash 算法变更 = 域标签 v2，全历史作废（改契约侧常量同样触发作废，须走 ADR 级裁决）。
- **审计表不复用 core 的 `audit_logs`（2026-10-23）**：`risk.audit_logs` 是新表，只记人与规则/审批的操作；
  core 的 `audit_logs` 是 ADR-017 鉴权访问审计，两者语义不同，不做迁移合并。
- **PG 事务边界（2026-10-24）**：Service 的读-改-写全部经 `Store.Tx`；PG 事务内 `GetDefinition` 用
  `SELECT ... FOR UPDATE` 行锁，Memory 用「全量状态快照 + 失败还原」模拟同一回滚语义。
  Service 不再持有进程内互斥锁。裁决见 `docs/adr/0003-pg-store-与事务边界.md`。
- **事件写入路径定为服务侧批量回传（2026-10-24，X3c）**：内核 / 实盘在 run 后调 `POST /events`，
  去重键 `(run_id, order_id, event_seq)`；未知字段保留在 `raw`，不丢原文。
  R2 的「服务侧异步收集 vs 内核回调」按此落地为**批量回传 + 服务端原子落库**。
- **监控读取口径定为 `risk_events` 单源（2026-10-24，ADR-0004）**：`monitor/exposure` / `alerts` / `evaluate`
  只读 `risk.risk_events`；告警 = `verdict='alert'` 的事件投影；检测器不搬出 core，`evaluate` 只做报表。
  敞口缺 `notional` / `qty+price` 时计入 `unpriced_events`，**不补零**；超过 5000 条事件拒绝而不是截断。
- **熔断载荷身份不含 `ts`（2026-10-24，X3d）**：`breaker_id` 是幂等键，载荷身份 = `action + scope + reason`。
  `command_ts` 是投递时间，重试可重新生成；把它算进载荷身份会让正常重试变成 409。
  同键不同 `action/scope/reason` → 409（不许静默成功）。
- **出厂规则集 seed（2026-11-12，RISK-RULE-SEED）**：`cmd/riskservice` 在迁移之后、开始监听之前调
  `Service.SeedFactory` 灌入 4 条 `global` 规则（`global-position-sizing-v1` / `global-regime-v1` /
  `global-stop-loss-v1` / `global-take-profit-v1`）。语义：**只对不存在的 `rule_id` 写入**；已存在（含人工修改）
  一律跳过，绝不 update。每条规则在单个 `Store.Tx` 内走与手工相同的 `create → approve` 状态机，终态 `active`；
  失败则拒绝启动（fail-closed）。seed 的审计 `actor` 固定为常量 `factory-seed`，人工操作取 claims 身份 /
  `open-access`，库里据此区分：`SELECT DISTINCT rule_id FROM risk.audit_logs WHERE action='create' AND actor='factory-seed'`。
  参数值 2026-11-12 从部署库 1:1 捕获（工程默认，不是投资建议）；空库 seed 后的 `risk_rules_hash`
  固定向量 = `84a95d7d…`（见 `docs/TASKS.md` 归档 `RISK-RULE-SEED`）。被删除的 seed 规则下次启动补回，
  其余规则不动。**不改表结构**。

## 6. 待定

- **审计 actor 来源（2026-10-25 已落，2026-11-07 扩到事件）**：鉴权挂在全部端点（ADR-0005），`actor` 从 claims 取 `username`
  （缺失退 `subject`）；显式 open-access（无 secret + 回环）记常量 `open-access`，**不再写空串**。
  `risk.risk_events.actor`（QT-80）复用同一套 `actorOf`：服务 token 无 `username` ⇒ 落 `sub`（如 `service:core`）。
- **`risk.limits` 的读写路径（2026-10-26 已定，QT-74 ⑤；2026-11-07 G2 再次定死）**：表保留为**未启用、无写者**；
  限额走 `rule_snapshots.rules[].params`（§7），**不**冻结 `limit_key`、**不**开端点。
  启用前置见 §7.4；「限额真相」今天由 core 配置临时承担，双 owner 登记见 §8。
- **事件监控聚合（读取侧）**：~~随 U7 未裁~~ ✅ 2026-10-24（ADR-0004）——三端点只读 `risk_events`。
  生产侧接线 ✅（2026-10-25）：core 的告警按 `POST /events` 回传（`verdict:"alert"`、
  `run_id="core:alert-loop"`、`order_id=Alert.ID`、`event_seq=0`；落点
  `core:cmd/analysis/wiring/risk_events.go`，开关 `risk_service.events_enabled` 默认关）。
  仍未落：外部推送通道（webhook / 消息平台）；**事件回传不落 `risk.audit_logs` 审计行**（动作枚举只含规则动作），
  但 `risk.risk_events.actor` 已留调用方身份（QT-80，2026-11-07）。
- **熔断执行方与 ACK**：`circuit_orders.status` 今天只写 `'applied'`；谁执行、如何回报 `acknowledged/failed` 随升格 ADR（R3 同源）。

## 7. 规则参数字典（`rule_snapshots.rules[].params`）

> **本节是 `params` 的唯一真相源**（2026-10-26，QT-74）。`docs/api-schema.md` §1.1 有同一张表，
> 两处**同名同序**；代码侧唯一实现在 `internal/rule/params.go` 的 `paramsByType`，
> `TestParamsDictionary_IsPinned` 把旧四类的 14 个标量逐项钉死，
> v2 两族可选规则（§7.5）由 `TestParamsDictionary_OptionalFamiliesPinned` 钉住。三处任一漂移都应被打回。

### 7.1 14 个标量（按 `type` 分组）

| `type` | 字段 | 类型 | 单位 / 口径 | 取值域 | 必填 |
|---|---|---|---|---|---|
| `position_sizing` | `target_volatility` | float | 年化小数（0.15 = 15%） | `> 0` | ✅ |
| | `max_position_weight` | float | 组合净值小数占比（0.10 = 10%） | `(0, 1]` | ✅ |
| | `min_position_weight` | float | 组合净值小数占比 | `[0, 1]`，且 `<= max_position_weight` | ✅ |
| | `lookback_days` | int | 交易日 | `> 0` | ✅ |
| | `annualization_factor` | float | 年化因子（√252 ≈ 16.0） | `> 0` | ✅ |
| `stop_loss` | `atr_period` | int | bar 数 | `> 0` | ✅ |
| | `base_multiplier` | float | ATR 倍数 | `> 0` | ✅ |
| | `bull_multiplier` | float | ATR 倍数 | `> 0` | ✅ |
| | `bear_multiplier` | float | ATR 倍数 | `> 0` | ✅ |
| | `sideways_multiplier` | float | ATR 倍数 | `> 0` | ✅ |
| `take_profit` | `atr_multiplier` | float | ATR 倍数 | `> 0` | ✅ |
| `regime` | `fast_ma_period` | int | bar 数 | `> 0`，且 `fast < slow` | ✅ |
| | `slow_ma_period` | int | bar 数 | `> 0` | ✅ |
| | `vol_lookback` | int | bar 数 | `> 0` | ✅ |

**单位是唯一会让人算错钱的列**：权重一律**小数**（`0.10` = 10%），禁止 `pct` / 百分数形态。
反例：`max_pct = 10` 按小数读是 10 倍净值、按百分数读是 10%，差两个数量级——这正是 QT-74 立项的原因。

### 7.2 写侧严格，读侧只拒未知键

- **写侧**（`POST /rules`、`PUT /rules/{id}` → `Revision.Validate`）：未知键 / 缺必填 /
  类型不符（int 给小数）/ `NaN` / `Inf` / 越出取值域 / `fast_ma_period >= slow_ma_period` /
  `min_position_weight > max_position_weight` 一律 `ErrInvalidParams` → `400 invalid_params`，
  **不落库、不推进 head**。
- **读侧**（`ParseBundle`）：只拒**词典外的键名**（fail-closed：未知字段消费方无从解释，不许猜），
  **不**重校必填与取值域。历史快照是按当年词典写入的，用今天的取值域卡它会让钉住的历史
  `risk_rules_hash` 不可读（`docs/dataflow.md` §4 不变量 8）。
- `SnapshotHash` / `canonicalParams` 的编码**不变**：词典只参与写侧准入，不参与 hash。

### 7.3 变更规则

| 变更 | 级别 | 后果 |
|---|---|---|
| 新增字段 / 新增 `RuleType` / 新增 `ParamKind`（如 v2 的 `string`） | MINOR | 旧快照仍可读（读侧不校验必填）；消费方按新键映射 |
| 删字段 / 改名 / **改单位口径** | **breaking** | 必须升域标签（`DomainSnapshotHash` / `DomainVersionHash` 升 `v2`）——单位改了而键名没变时 **hash 一个字节都不变**，历史 run 的含义会静默漂移 |

### 7.4 `risk.limits` 的处置

限额的真相在 `rule_snapshots.rules[].params`（本节）；`risk.limits` 保留 DDL 但**未启用、无写者**，
不冻结 `limit_key`（与 §1 约束、§6 同条）。

**2026-11-07（SVC-RISK-G2）二选一定死 = 「显式声明本表暂不启用」**，启用前置两条缺一不可：

1. 本仓新增限额**端点**与写路径（另立单；本单不建端点）；
2. **消费方**就位：`tellurion:SVC-CORE-RISK-RETIRE`（2026-11-09）已让 core 真正消费本仓快照
   （`resolve` 内联 `snapshot` → `contracts/risk.Verify()` + `risk.PolicyFromSnapshot`；**不经** `ParseBundle`）。

第 2 条已满足，第 1 条未满足 ⇒ `risk.limits` 继续不启用。至此 §7 的规则快照既是限额的**目标**真相，
也是**当前运行时**真相；双 owner 登记已收口，见 §8。

### 7.5 v2 可选规则族（`governance_blacklist` / `overnight_budget` / `parameter_bounds`）

> 来源：ADR-046 D1/D2/D4/D5（Accepted 2026-12-01）+ v2 设计 §V-31 / §V-32 / §V-33 / §V-36；
> 契约形状随 `contracts v0.11.0` / `v0.13.0` 发版，risk 侧解析与校验在
> `internal/rule/{blacklist,overnight,bounds}.go`。
> 三族是**可选**规则：至多一条/类/scope，缺失不破坏旧四类的「各恰好一条」（`ValidateScope` 行为不变）。

| `type` | 字段 | 类型 | 单位 / 口径 | 取值域 | 必填 |
|---|---|---|---|---|---|
| `governance_blacklist` | `list_id` | string | 名单标识（人工可读，不是 hash） | 非空白 | ✅ |
| | `list_version_hash` | string | 名单内容 sha256（hex，64 位小写） | `^[0-9a-f]{64}$` | ✅ |
| | `as_of` | string | 名单快照时点（RFC3339） | RFC3339，且**不得为未来**（按时钟判定） | ✅ |
| | `source_policy` | string | 源失败策略（ADR-046 D4：仅 fail_closed） | 枚举 `{fail_closed}` | ✅ |
| `overnight_budget` | `threshold_set_version` | string | 阈值集版本（校准登记键） | 非空白 | ✅ |
| | `exposure_cap_multiplier` | float | 触发后仓位上限乘数（0.5 = 腰斩） | `(0, 1]` | ✅ |
| | `leverage_cap` | float | 触发后总杠杆上限（倍数；上界归 `parameter_bounds`） | `> 0` | ✅ |
| | `conservative_default` | string | 缺数据降级姿态（缺省 `halt`） | 枚举 `{degrade, halt}` | ❌ |
| `parameter_bounds` | `max_position_weight` | float | 单票权重上限（组合净值小数占比） | `(0, 1]` | ✅ |
| | `max_leverage` | float | 组合杠杆上限（1 = 不允许杠杆） | `>= 1` | ✅ |
| | `stop_loss_min` / `stop_loss_max` | float | 止损比例允许区间 | `[0, 1)`，且 `min <= max` | ✅ |
| | `industry_exposure_cap` | float | 单行业暴露上限 | `(0, 1]` | ✅ |
| | `style_exposure_cap` | float | 单风格暴露上限 | `(0, 1]` | ✅ |
| | `daily_turnover_cap` | float | 日换手上限（相对组合净值） | `> 0` | ✅ |
| | `bounds_version` | string | 边界版本号（改边界必须换版本） | 非空白 | ✅ |
| | `max_drawdown_limit` | float | 最大回撤熔断阈值 | `(0, 1]` | ❌ |
| | `daily_loss_limit` | float | 单日亏损熔断阈值 | `(0, 1]` | ❌ |
| | `consecutive_loss_limit` | int | 连续亏损笔数阈值 | `>= 1` | ❌ |

**四条判定（不在词典里、在家族解析函数里）**：

1. `as_of` 不得为未来：名单未生效不得提前使用（`ParseGovernanceListParams(raw, now)`，时钟显式传入）。
   写路径（`create` / `update`）已接线，`now` 取 `Service.Now`（2026-12-01）。
2. `source_policy` 只有 `fail_closed` 一个合法值：名单缺失 / 哈希不符 / 解析失败一律拒绝，
   **不得**静默当作「无名单」（ADR-046 D4）；扩值 = 改语义，须 ADR。
3. 隔夜阈值**未校准拒绝启用**：`overnight_budget` 的 `threshold_set_version` 必须在
   `calibratedOvernightThresholdSets` 白名单里（今天的白名单为空——`I-V32.P6` 事件研究属 W2），
   否则 `ValidateForActivation` 返回 `ErrInvalidParams`（`approve` 路径已接线，2026-12-01；只拦即将激活的两态，
   已 active 的重放保持幂等，被拒时库内定义与 revision 不变）；`conservative_default` 缺省解析为
   `halt`（最保守），结构性上无法表达「缺数据即放行」。判据与现状见
   `reports/v2/E-V32-1/thresholds.md`。
4. 熔断阈值**未登记 ≠ 0**：`parameter_bounds` 的键集 / 取值域不进本仓 `paramsByType`，
   由 `contracts/risk.ParseParameterBounds` 唯一裁定（`internal/rule/bounds.go` 委托调用）。
   缺键 / `null` ⇒ 未登记（nil，`MissingCircuitThresholds()` 可判定），消费路径**不补默认值**；
   显式 `0` 拒收（比例阈值写 0 = 一有亏损就熔断，与「停用」相反）。
   流动性上限 `participation_cap` 同口径（I-V34.P6）：缺键 / `null` ⇒ `LiquidityParamsOf`
   的 `ParticipationCap` 为 nil、`Missing` 点名，门不在适用集，**未登记 ≠ 0、≠ 参与率无限**；
   显式 `0` / 负 / NaN / Inf / `>1` 写侧拒。治理面登记表 `rule.LiquidityParamSpecs()`
   与契约域由 `TestLiquidityParams` 逐边界对拍。

**落库现状（2026-12-01 更新，逐族列，不再笼统写「三族」）**：

- **三族都已在 `type` 词表内、都能落 `risk.rule_*`**（`parameter_bounds` / `governance_blacklist` /
  `overnight_budget`；两笔 `DO $$ … $$` 迁移，可重放、旧行不受影响，写法见 §4）。
- **库侧不缺列**：三族的内容全在 `rule_revisions.params` JSONB 里（硬边界 + 熔断阈值 / 名单寻址四字段 /
  阈值集与降级姿态）；名单**条目**另有 `risk.blacklist_entries` + `risk.blacklist_reviews`（§1）。本单未新增列，
  也不塞没有写入方认领的列。
- `parameter_bounds` 判据：写 → 读回 → `MissingCircuitThresholds()` 四态（缺键 / `null` / 部分登记 / 全部登记），
  真库腿 `internal/pgstore/bounds_pg_test.go`；流动性上限三态与域由 `TestLiquidityParams` 覆盖。
- `governance_blacklist` / `overnight_budget` 判据：写入 → 读回 → 家族解析函数逐字段对拍；被词典拒的参数不落行；
  `overnight_budget` 另证「能存 ≠ 能启用」（未校准阈值集 `ValidateForActivation` 仍拒）。
  真库腿 `internal/pgstore/families_pg_test.go`。
- **两道闸门（不在落库面，2026-12-01 已接线）**：
  ① `governance_blacklist.as_of` 不得为未来：写路径（`create` / `update`）过 `Service` 的时钟判定，
  时钟取 `Service.Now`、与 `ParseGovernanceListParams` 同口径 → 未来 `as_of` 拒绝且 0 行落库、既有行不动；
  ② `overnight_budget` 未校准不得启用：`approve` 调 `ValidateForActivation`（只拦即将激活的两态，已 active 的重放保持幂等），
  错误文本点名阈值集版本 / 当前白名单 / 该版本负责的阈值 / 补法，被拒时库内定义与 revision 均不变。
  两处都有反证用例：摘掉接线必红（`TestCreate_RejectsFutureAsOfOnWritePath`、`TestApprove_RejectsUncalibratedThresholdSet`）。
- **`list_id` 列（`I-V31.P3` 名单版本内容寻址）已落（2026-12-01 实测）**：`risk.blacklist_entries` 加了
  `list_id`（旧行归 `'default'`，列非空、无默认值）与复合主键 `(list_id, symbol)`；
  `ListVersion` / `VerifyListVersion` 按 `list_id` 过滤后再派生内容 hash。
  半耦合关系仍在、但已被正向利用：hash 帧里不含 `list_id`（`contracts/risk.BlacklistList.Hash()` 只编码条目），
  所以加列没有让历史 hash 失效；同时取数口径已按名单过滤，多份名单不再共用同一个 hash。
  判据：内存腿 `TestListVersion_TwoListsDiffer` / `TestListVersion_EntryOrderDoesNotMatter` /
  `TestListVersion_RequiresListID`；真库腿 `TestBlacklistListIDUpgradeOnRealPG`。
  仍未覆盖（归 `I-V31.P3/P5`）：盘前扫描作业本身、多名单复核 URL（复核面今天钉在 `default` 名单，
  `rule.DefaultBlacklistListID`，见 `internal/rule/blacklist_review.go` 注释）。

## 8. 「限额真相」双 owner 登记（2026-11-07 登记 · **2026-11-11 已收口**）

> ADR-036 §5.2 要求：限额这种**非表形态**的归属，必须写成一条可反查的临时双 owner 行，直到收口。
> 本节是这条登记的**唯一真相源**；core 侧按 `risk:docs/db-schema.md` §8 反查。
> **状态：已收口**（`SVC-CORE-RISK-RETIRE` 2026-11-09 + `SVC-RISK-G3` 2026-11-10）。下表保留历史写者
> 以便反查旧 run；**收口后的写者只有本仓快照**。

| 项 | 内容 |
|---|---|
| **当前写者** | 本仓 `risk.rule_snapshots.rules[].params`（§7 十四标量）。core `config/analysis-service.yaml` 的 `risk_manager:` 段已**整段删除**、`alert.*` 的 5 个限额阈值也已删除。 |
| **历史写者（已退役，留档）** | 2026-11-09 前：core 配置 `risk_manager.*` 的 14 个标量（`tellurion:pkg/bootstrap/engine.go` 的 `BuildRiskManager`）+ `alert.*` 5 阈值（`max_position_weight` 0.20 / `max_sector_weight` 0.40 / `max_drawdown` 0.15 / `daily_loss_limit` -50000 / `failure_rate_limit` 0.10）。 |
| **收口条件（均已满足）** | `tellurion:SVC-CORE-RISK-RETIRE`（2026-11-09：core 配置真退、消费改走 `contracts/risk` + `risk.PolicyFromSnapshot`）**且**本仓 `SVC-RISK-G3`（2026-11-10：逐字段映射 + 数值换算对拍通过）。⚠️ 映射**不走**本仓 `ParseBundle`（CT-03 ④ 已把快照 Go 类型迁 `contracts/risk v0.9.0`）；`ParseBundle` 仍是仓内边界与测试基准。 |
| **今天的运行时事实** | `risk_service.resolve_enabled` 出厂 **`true`**：core 启动期调 `POST /api/risk/resolve` 取快照 → `Verify()` → `PolicyFromSnapshot`；取不到即**启动失败**，不回落。只有部署显式 `false` 才用 `risk.BuiltinPolicy()` 常量并打 Warn（= 明确声明未接入）。 |
| **告警 5 阈值** | **不属于限额真相**：检测器参数固定为 core `pkg/alert` 代码常量（U7：检测器留 core；`SVC-CORE-RISK-RETIRE` 代裁，待主任追认），快照里没有对应规则类型。 |
| **纪律** | 收口后改限额**只改本仓快照**；core 配置不得再出现同义键（core 侧已有护栏测试），出现即回归。 |


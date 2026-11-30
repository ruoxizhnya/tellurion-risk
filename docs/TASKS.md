---
status: active
last-verified: 2026-12-01
verified-by: 2026-12-01 `RISK-V2-W1-RULE-CONTRACT-EXT` 收口（risk 侧两族可选规则 `governance_blacklist` / `overnight_budget` + `E-V31-1`/`E-V32-1` 证据，`27fbc02`，六字段见「## 二」）；此前：2026-11-30 `RISK-EVENTS-COVERAGE` 重开条件复核（不成立：`tellurion:config/analysis-service.yaml:213` 仍 `events_enabled: false`，仓内无任何部署默认开的覆盖）；此前：2026-11-13 `RISK-CI-GATES` 施工收口（CI 起 `postgres:16` + 迁移步 + 覆盖率门 69，实测 total 74.6%；见 `completed-2026-11-13`）；此前：2026-11-13 五角审查档 4 立单（只立单不施工）——新立 `RISK-CI-GATES`；此前：2026-11-12 挂起任务处置批次（主任指令）——`RISK-RULE-SEED` ✅ 完成（启动时 seed 4 条出厂 `global` 规则；幂等 / 不覆盖人工改动 / 删除单条重启补回；空库真 PG + 真二进制 resolve 复现 `84a95d7d…`，见归档 §五）、`RISK-CREDENTIAL-PATH` ✅ 收口（与 core 侧同一证据批次，200/401/403，证据落 core 归档 `a916a51`）；`RISK-EVENTS-COVERAGE` 维持 ⏸（events_enabled 出厂 false）。此前： 2026-11-12 `X-DEP-BUMP-CONSUMERS` 回补 `govulncheck` 门（首轮 `c19634a` 只升 pin 未加门；本次补 CI 步并真做降版破坏验证，归档条目状态由「部分完成」改回 ✅）；W7 四单收口（`RISK-GRACEFUL-SHUTDOWN` / `RISK-PGDOWN-503` / `RISK-TEST-DSN-UNIFY` / `RISK-GOMOD-DIRECT`：代码 + 文档 + 破坏验证 + 真栈演练，原文与施工记录移入 archive）——此前 2026-11-11 全面审查 W7 台账立单（A5 授权）——新立 4 条六字段单（`RISK-GRACEFUL-SHUTDOWN` / `RISK-PGDOWN-503` / `RISK-TEST-DSN-UNIFY` / `RISK-GOMOD-DIRECT`），证据坐标引 ODR-069 / ODR-072（`tellurion-docs:docs/archive/odr/`）；本轮只立单不修复。此前 2026-11-11 新增 `RISK-CONTRACTS-SNAPSHOT-MIGRATION`（跨仓 ADR-040：`contracts/risk` 为形状唯一真相，本仓改别名引用，`Bundle`/`ParseBundle` 留本仓）；`QT-42` ✅ 订正（2026-11-10：正文「收口记录」早已判 ✅，标题漏改；四条未落项均在 ⑥ 边界外且由 CT-03 / SVC-CORE-RISK-RETIRE / 数值口径裁决 / `risk.limits` 遗留空表裁决关闭，本仓零代码改动）；`SVC-RISK-G3` 收口（2026-11-10：core `risk_manager.*` 读点 14→0、core 新增新旧限额逐字段对拍测试、真 PG + 真 risk 进程的告警回传跑出 `risk.risk_events` 真实行与 `monitor/alerts count:1`、停服后 outbox `failed/attempts=3` 不静默丢；本仓零代码改动）；`SVC-RISK-G4` 收口（2026-11-10：core 侧停服前后各一次真退出码，补齐 ⑤③）；`QT-74` 收口（2026-11-10：迁 contracts 由 CT-03、core 消费由 SVC-CORE-RISK-RETIRE 关掉，数值口径 1:1 零换算，`risk.limits` 遗留空表）；`SVC-RISK-G1` 收口（2026-11-10：Docker 引擎 29.8.0 起来后 `docker compose up --wait` EXIT=0、pg/risk 双 healthy，`/healthz` 200、`/readyz` 200，PG 停→503、恢复→200，翻 ✅）；QT-42 补丁 —— PG Store 审批跃迁修复（`updateRule` 先覆盖后插入）+ 首条真 PG 回归腿 `internal/pgstore/approve_pg_test.go`（2026-11-07，破坏验证真做真还原）；QT-80 施工 —— risk_events.actor 留痕（claims 取值 + 两条用例 + 破坏验证 + 真 PG 两条集成腿，2026-11-07 补齐后 ✅）；SVC-RISK-G4 施工（2026-11-07）—— 失败语义五类 / 超时重试口径 / monitor `configured` 判别位 / runbook / 本仓侧停服演练；此前 SVC-RISK-G0 完成（Dockerfile + deploy/compose + 默认 8089 与 TCP 探针）；**2026-11-10**：本机 PostgreSQL 16.15 @ `127.0.0.1:5432` 上补齐真 PG 腿（`internal/pgstore` 全量用例全 PASS、`go test ./...` 6 包 ok、runbook 的 psql 审计/熔断/表存在三条腿）；Docker/compose 腿随后（同日）补跑通过，见 `SVC-RISK-G1`
completed-2026-12-01: `RISK-V2-W1-RULE-CONTRACT-EXT` ✅（`27fbc02`；risk 侧两族可选规则解析 + 参数词典 + `E-V31-1`/`E-V32-1` 证据，六字段原文见「## 二、v2.0 W1 已收口」；三条未覆盖重开条件随条目登记）
completed-2026-11-13: `RISK-CI-GATES` ✅（提交见 `git log --grep RISK-CI-GATES`；实测库侧 4 条 SKIP→PASS、覆盖率 74.6% → 门 69%），原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
completed-2026-11-12: `RISK-RULE-SEED`（`feat(risk): RISK-RULE-SEED 出厂规则集 seed`）/ `RISK-GRACEFUL-SHUTDOWN`（`b547110`）/ `RISK-PGDOWN-503`（`d94358e`）/ `RISK-TEST-DSN-UNIFY`（`27a3e48`）/ `RISK-GOMOD-DIRECT`（`4a14b9c`）✅，原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
completed-2026-11-11: `RISK-CONTRACTS-SNAPSHOT-MIGRATION` ✅（快照形状 / 冻结词表 / `DomainSnapshotHash` / 四个跨仓哨兵改 `contracts/risk` 别名 + `SnapshotHash` 委托；`go.mod` pin `v0.10.0`；对拍腿 `TestSnapshotHash_DelegatesToContracts`；原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`）
---

# TASKS — tellurion-risk 未完成项

> **归档说明（2026-11-11）**：本文件已瘦身为「只装未做的事」。2026-11-10 及以前已收口（✅）的任务原文、施工记录、验收输出与破坏验证，已逐字移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md)；该文件顶部有「检索索引」表（ID / 标题 / 收口日期 / commit / 证据链接）。检索：`grep -n "<任务ID或commit>" docs/archive/tasks-archive-2026-11.md`。
>
> 状态：`⬜ 待做` / `🔶 进行中` / `⛔ 阻塞（有未解除前置）` / `⏸ 挂起（外部依赖或已裁决暂不实施；**不计入开放项**，重开须另立单并满足该条「重开条件」）` / `✅ 完成（附日期，随即移入归档）`

## 一、未做 / 挂起 / 外部依赖

> 本节 = 本轮（2026-11-11）台账重整时登记的遗留边界。此前已收口单的正文与施工记录全部在归档文件里。

### RISK-EVENTS-COVERAGE · 事件回传链路（`risk_service.events_enabled`）未覆盖 [P2] ⏸

- **① 目标**：把「core 打开 `risk_service.events_enabled` → 事件投递到本仓 `/api/risk/events`」这条链真跑一次。
- **② 上下文**：出厂 `events_enabled=false`（`tellurion:config/analysis-service.yaml:211`），本仓 `internal/httpapi/monitor.go` 的 `configured:false` 分支与 `api.go` 的「本仓看不见 core 的开关」注释都说明这条链默认不在场上；`SVC-RISK-G3` 只验证了告警 outbox 的 `pending → sent / failed`，**没有**验证 core 真把事件 POST 过来。
- **③ 要求**：① 真栈打开 `events_enabled=true`，跑一次告警事件从 core outbox 到本仓落库；② 覆盖 401 / 超限 / 重投三种边界；③ 结果写进本节或另立收口记录。
- **④ 约束与非目标**：不改报文形状与状态词表；不引入 MQ。
- **⑤ 验收**：本仓侧能看到 core 投递的真实事件行；破坏验证 = 关掉开关 ⇒ 本仓 `/monitor` 报 `configured:false`。
- **⑥ 边界**：接收面归本仓；投递面归 `tellurion`（`cmd/analysis/wiring/risk_events.go`）。
- **重开条件**：事件回传从「默认关」转为任一部署默认开。
- **最近复核（2026-11-30）：不成立**。出厂默认仍是关——`tellurion:config/analysis-service.yaml:213` 为 `events_enabled: false`（`:196` 的注释同口径：「`events_enabled=false` ⇒ 不注册通道，本部署视为未接入 risk 服务」），仓内示例/部署清单也无任何默认开的覆盖 ⇒ 事件回传链路仍未被任何部署的真实流量覆盖。

#### 2026-11-30 v2.0 门禁：本仓不新立单（附理由）

> 来源：v2 目标 §4/§6。本仓增量 = **仅当 V2 触发时**扩展选包保持 / 防抖、切换预算与防守回退的规则真相；**逐笔同步裁决仍留 core**。

- **选包规则（P2b 相关）**：未触发（需 P2a 通过 + 动态选包 ADR Accepted），今天立单只能造空规则类型；不立。
- **逐笔裁决**：不在本仓。目标 §2/§5.4 与 core `AGENTS.md:29` 都把同步裁决放在 core 的 `risk.RiskEngine.CheckOrder`；该边界**已裁定接线**（ODR-075 D1），施工在 core，见 `tellurion:CORE-V2-P1A-CHECKORDER-ZERO-BROKER`（✅ 2026-11-30，`862e657`）。本仓只提供规则真相与快照。
- **`RISK-EVENTS-COVERAGE`**：维持 ⏸，与本轮门禁无关。

## 二、v2.0 W1 已收口（2026-12-01，待并入归档）

### RISK-V2-W1-RULE-CONTRACT-EXT · v2 两族可选规则（`governance_blacklist` / `overnight_budget`）risk 侧 [P0] ✅ 2026-12-01（`27fbc02`）

> 档 5（v2 门禁）· 来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W1 ⑧⑨（`I-V31.P2` + `I-V32.P2`）、§3 `E-V31-1`/`E-V32-1`；派单：`tellurion:reports/v2-0-w1-dispatch-prep-2026-12-01.md` §8 R-01 step2（B6）；裁决：ADR-046 D1/D2/D4（Accepted 2026-12-01）；前置：W1-01 契约 `v0.11.0` 已发版（本仓 pin 升版 `ee83fc4`）

- **① 目标**：风控快照在冻结四类之外新增两族**可选**规则——`governance_blacklist`（名单真相与审批面在本仓）与 `overnight_budget`（含 `conservative_default`）——本仓能解析、能校验，且该拒的都拒：缺内容寻址字段、未知键、`as_of` 为未来、名单缺原因/缺有效期、阈值未校准，一律 fail-closed。
- **② 上下文（实测 2026-12-01）**：契约半边已随 `contracts v0.11.0` 发版（`risk/snapshot.go` 的 `RuleTypeGovernanceBlacklist`/`RuleTypeOvernightBudget` 与 `ruleTypes`）；本仓改动前 `internal/rule/model.go:26` 的 `ruleTypes` 只有四类、`params.go:43` 的 `paramsByType` 只有旧四类 14 个标量（`ParamKind` 仅 `float`/`int`），无 `blacklist.go`/`overnight.go`；`internal/repoguard` 证据门禁与 `reports/v2/` 骨架由 W1-00 落地（`E-V32-1` 当时登记为未覆盖）。
- **③ 要求**（逐条落地）：① `model.go` 补两族的 `RuleType` 别名与 `ruleTypes` 词条；② `params.go` 新增第三种 `ParamKind=string`（MINOR）与 `Allowed`/`Format` 约束，落两族 8 个词条（`list_id`/`list_version_hash`/`as_of`/`source_policy`；`threshold_set_version`/`exposure_cap_multiplier`/`leverage_cap`/`conservative_default`），**旧四类 14 个标量一字未改**；③ 新增 `blacklist.go`：`BlacklistEntry`（缺原因/缺有效期拒绝入库，`ActiveAt` 以 `[effective_from, expires_at)` 做 PIT 判定）+ `ParseGovernanceListParams`（未知键 fail-closed、`as_of` 不得为未来，时钟显式传入以保持词典纯判定）；④ 新增 `overnight.go`：`OvernightBudgetParams` + `ValidateForActivation`（校准白名单派生「未校准拒绝启用」）+ `ConservativeCapMultiplier`（`halt → 0`，结构性不可表达「缺数据即放行」）；⑤ 证据 `reports/v2/E-V31-1/`、`reports/v2/E-V32-1/` 与 `COVERAGE.md` 登记；⑥ 文档三处同步：`db-schema.md` §7.5、`api-schema.md` §1.1（同名同序）、`ARCHITECTURE.md` 词典口径与 §9.6。
- **④ 约束与非目标**：`DomainSnapshotHash` 域标签保持 `v1`；旧四类语义与 `ValidateScope`（各恰好一条）不变；`Snapshot.Hash()`/`Verify()` 帧结构不变；**不改** `internal/rule/{ddl.go,store.go,service.go,snapshot.go}`（盘前扫描归 W2 `I-V31.P3`）；不写生产快照（先升读者）；不引入 core → risk 运行时依赖；两族不内联全量名单标的（只按 `list_version_hash` 内容寻址）。
- **⑤ 验收（实测 2026-12-01）**：① `go test ./internal/rule -run 'TestBlacklistEntry|TestOvernightBudgetParams' -v` → exit 0（缺 `list_version_hash`/`as_of`/`source_policy` 任一、未知键、`as_of` 未来、hash 非 64 位小写 hex、`source_policy` 非 `fail_closed`、缺原因/缺有效期、阈值越域/未校准启用全部拒绝；两族同存时 `VersionHash`/`SnapshotHash` 稳定）；② `go test ./internal/rule -run TestParamsDictionary` → exit 0（旧 14 标量仍钉死 + 两族词条新钉）；③ `go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿，`staticcheck v0.8.2 ./...` 0 问题；④ 覆盖率 `internal/rule` 87.6%（改前 87.0%），新增两文件语句覆盖 93.0%；⑤ 破坏验证两轮（改坏即红、逐字节还原复绿，三处 SHA256 实测）：`reports/v2/E-V31-1/mutation.log`（摘掉「缺原因拒绝入库」⇒ `TestBlacklistEntry` 红）、`reports/v2/E-V32-1/mutation.log`（未校准改放行 ⇒ `TestOvernightBudgetParams` 红）；⑥ `go test ./internal/repoguard -run TestV2Evidence -count=1` → exit 0（`E-V32-1` 转正式产物、`E-V31-1` 按设计 `T` 类登记、`UNCOVERED.md` 删除）。
- **⑥ 边界**：本仓 `internal/rule/{model,params,blacklist,overnight}.go` 及其测试、`reports/v2/**`、`docs/{db-schema,api-schema,ARCHITECTURE}.md`；契约形状与发版归 `tellurion-contracts`（`v0.11.0` 已发，本仓只升 pin）；名单事件源归 data `I-V31.P1`，订单闸门/PIT 回测归 core `I-V31.P4/P5`。
- **重开条件（三条未覆盖，如实登记）**：
  1. **落库待 W2（PG CHECK）**：`risk.rule_defs.type` / `risk.rule_revisions.type` 的 `CHECK` 仍只列旧四类（`internal/rule/ddl.go:13`、`:27`），即两族规则**尚不能落 PG**（内存 Store 与快照读路径可用）；改 `ddl.go` 属 W2（新增两族取值 + 迁移三件套），本任务单明列禁改。重开 = W2 立单改 DDL 并同步 `docs/db-schema.md`。
  2. **阈值校准属 `I-V32.P6`（W2）**：`calibratedOvernightThresholdSets` 为空，任何 `overnight_budget` 阈值集启用都会被 `ValidateForActivation` 拒绝（这是预期行为，不是缺陷）；阈值须由历史分位 + 样本外校准得出。重开 = W2 产出 `reports/v2/E-V32-4/event-study.md` 后把版本登记进白名单，并在 `reports/v2/E-V32-1/thresholds.md` 更新校准状态。
  3. **盘前扫描属 `I-V31.P3~P6` + core `I-V31.P4/P5`**：名单生成、盘前扫描/漏扫告警、订单闸门、PIT 回测、复核与移除流程均未实现；名单条目表与按 `list_version_hash` 的内容寻址存储同样待立数据面单。重开 = 各自仓任务单承接；本仓只提供名单模型与规则参数真相。

## 三、跨仓指针（不在本仓，勿双写）

| 事项 | 去哪 |
|---|---|
| core 侧风控快照消费、热更新与凭证路径 | `tellurion:docs/TASKS.md` → `CORE-RISK-SNAPSHOT-RELOAD` / `CORE-RISK-CREDENTIAL-PATH` |
| 快照形状与冻结词表 | `tellurion-contracts:docs/TASKS.md` |

## 维护本文件

- **新增单**：写全六字段；六字段里必须显式引用**冻结契约的路径与节号**（契约仓的包路径、设计文档的节号），不许写"参考相关实现"。
- **派工前先证伪前提**：读码核对工单写的前提；不符就停下回报 + 给拆法，不硬做、不扩范围。
- **跨仓引用写 `repo:path`**（如 `tellurion:docs/TASKS.md`），不做可点击相对链接。
- **顺序纪律**：同一波次内撞同一批文件的单按单号串行，一单一 commit。
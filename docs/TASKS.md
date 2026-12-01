---
status: active
last-verified: 2026-12-01
verified-by: 2026-12-01 `E-V35-3` core 接线落地并真跑对拍（回测侧 + `trading.LiveEngine` 路径，观察点 + 写死期望 + 五刀破坏验证；证据 `tellurion:reports/v2/E-V35-3/`），`RISK-V35-COOLDOWN-UNWIRED` 缺口缩小但未收口（`LiveEngine` 仍无生产构造点）；`RISK-V36-SINGLE-EQUITY-GUARD` 销单（core `c63c7ed` 已落 `TestSingleEquitySource`）；此前：2026-12-01 `RISK-V35-COOLDOWN-UNWIRED`（P0 缺陷登记：`NewFirewall`/`NewCooldownState`/`NewTurnoverBudget` 无生产构造点）与 `RISK-V36-SINGLE-EQUITY-GUARD`（跨仓依赖，文稿 `docs/requests/`）立单；同批落 `I-V35.P6` risk 侧审计腿（`internal/event` 增 `cooldown_freeze`/`cooldown_release`/`turnover_budget` 受校验载荷 + `TestCooldownAudit`，破坏验证=摘掉校验 ⇒ 红）；此前：2026-12-01 `RISK-V2-W2-BLACKLIST-REVIEW` 收口（risk 侧名单复核面：条目入库 + 申诉/审批/移除/历史 + `E-V31-4` 证据，`eee0e2f`，六字段见「## 二」；同批 core 三条腿挂起见「## 三 §3.1」）；此前：2026-12-01 `RISK-V2-W1-RULE-CONTRACT-EXT` 收口（risk 侧两族可选规则 `governance_blacklist` / `overnight_budget` + `E-V31-1`/`E-V32-1` 证据，`27fbc02`，六字段见「## 二」）；此前：2026-11-30 `RISK-EVENTS-COVERAGE` 重开条件复核（不成立：`tellurion:config/analysis-service.yaml:213` 仍 `events_enabled: false`，仓内无任何部署默认开的覆盖）；此前：2026-11-13 `RISK-CI-GATES` 施工收口（CI 起 `postgres:16` + 迁移步 + 覆盖率门 69，实测 total 74.6%；见 `completed-2026-11-13`）；此前：2026-11-13 五角审查档 4 立单（只立单不施工）——新立 `RISK-CI-GATES`；此前：2026-11-12 挂起任务处置批次（主任指令）——`RISK-RULE-SEED` ✅ 完成（启动时 seed 4 条出厂 `global` 规则；幂等 / 不覆盖人工改动 / 删除单条重启补回；空库真 PG + 真二进制 resolve 复现 `84a95d7d…`，见归档 §五）、`RISK-CREDENTIAL-PATH` ✅ 收口（与 core 侧同一证据批次，200/401/403，证据落 core 归档 `a916a51`）；`RISK-EVENTS-COVERAGE` 维持 ⏸（events_enabled 出厂 false）。此前： 2026-11-12 `X-DEP-BUMP-CONSUMERS` 回补 `govulncheck` 门（首轮 `c19634a` 只升 pin 未加门；本次补 CI 步并真做降版破坏验证，归档条目状态由「部分完成」改回 ✅）；W7 四单收口（`RISK-GRACEFUL-SHUTDOWN` / `RISK-PGDOWN-503` / `RISK-TEST-DSN-UNIFY` / `RISK-GOMOD-DIRECT`：代码 + 文档 + 破坏验证 + 真栈演练，原文与施工记录移入 archive）——此前 2026-11-11 全面审查 W7 台账立单（A5 授权）——新立 4 条六字段单（`RISK-GRACEFUL-SHUTDOWN` / `RISK-PGDOWN-503` / `RISK-TEST-DSN-UNIFY` / `RISK-GOMOD-DIRECT`），证据坐标引 ODR-069 / ODR-072（`tellurion-docs:docs/archive/odr/`）；本轮只立单不修复。此前 2026-11-11 新增 `RISK-CONTRACTS-SNAPSHOT-MIGRATION`（跨仓 ADR-040：`contracts/risk` 为形状唯一真相，本仓改别名引用，`Bundle`/`ParseBundle` 留本仓）；`QT-42` ✅ 订正（2026-11-10：正文「收口记录」早已判 ✅，标题漏改；四条未落项均在 ⑥ 边界外且由 CT-03 / SVC-CORE-RISK-RETIRE / 数值口径裁决 / `risk.limits` 遗留空表裁决关闭，本仓零代码改动）；`SVC-RISK-G3` 收口（2026-11-10：core `risk_manager.*` 读点 14→0、core 新增新旧限额逐字段对拍测试、真 PG + 真 risk 进程的告警回传跑出 `risk.risk_events` 真实行与 `monitor/alerts count:1`、停服后 outbox `failed/attempts=3` 不静默丢；本仓零代码改动）；`SVC-RISK-G4` 收口（2026-11-10：core 侧停服前后各一次真退出码，补齐 ⑤③）；`QT-74` 收口（2026-11-10：迁 contracts 由 CT-03、core 消费由 SVC-CORE-RISK-RETIRE 关掉，数值口径 1:1 零换算，`risk.limits` 遗留空表）；`SVC-RISK-G1` 收口（2026-11-10：Docker 引擎 29.8.0 起来后 `docker compose up --wait` EXIT=0、pg/risk 双 healthy，`/healthz` 200、`/readyz` 200，PG 停→503、恢复→200，翻 ✅）；QT-42 补丁 —— PG Store 审批跃迁修复（`updateRule` 先覆盖后插入）+ 首条真 PG 回归腿 `internal/pgstore/approve_pg_test.go`（2026-11-07，破坏验证真做真还原）；QT-80 施工 —— risk_events.actor 留痕（claims 取值 + 两条用例 + 破坏验证 + 真 PG 两条集成腿，2026-11-07 补齐后 ✅）；SVC-RISK-G4 施工（2026-11-07）—— 失败语义五类 / 超时重试口径 / monitor `configured` 判别位 / runbook / 本仓侧停服演练；此前 SVC-RISK-G0 完成（Dockerfile + deploy/compose + 默认 8089 与 TCP 探针）；**2026-11-10**：本机 PostgreSQL 16.15 @ `127.0.0.1:5432` 上补齐真 PG 腿（`internal/pgstore` 全量用例全 PASS、`go test ./...` 6 包 ok、runbook 的 psql 审计/熔断/表存在三条腿）；Docker/compose 腿随后（同日）补跑通过，见 `SVC-RISK-G1`
completed-2026-12-01: `RISK-V36-SINGLE-EQUITY-GUARD` ✅（core `c63c7ed`：`TestSingleEquitySource` 17 个生产文件 / 白名单 9 条 / 产出类与反向依赖恒红，同批修 `TestV2Evidence` R-F 误报；本仓只留结论，见「## 一」原节）
completed-2026-12-01: `RISK-V2-W2-BLACKLIST-REVIEW` ✅（`eee0e2f`；V-31.P6 复核面：名单条目入库 + 申诉/审批/移除/历史 + 两表落库 + `E-V31-4` 证据，六字段原文见「## 二、v2.0 W1/W2 已收口」；同批三条 core 腿挂起，见「## 三」§3.1）
completed-2026-12-01: `RISK-V2-W1-RULE-CONTRACT-EXT` ✅（`27fbc02`；risk 侧两族可选规则解析 + 参数词典 + `E-V31-1`/`E-V32-1` 证据，六字段原文见「## 二、v2.0 W1/W2 已收口」；三条未覆盖重开条件随条目登记）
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

### RISK-V35-COOLDOWN-UNWIRED · 冷静期 / 防火墙 / 换手预算在生产代码中无构造点（V-35 承诺当前不生效）[P0] ⛔

- **① 目标**：让 V-35 的冷静期、防火墙与换手预算在**生产代码**里真的被装配、真的参与裁决；在此之前，不得以「库可用 / 用例通过」表述为「已生效」。
- **② 上下文（发现于 2026-12-01，E-V35-3 落点核）**：原本以为只是「回测绕过冷静期」，实测是**两条路都没接**——`CooldownState` / `Firewall` / `TurnoverBudget` 只在定义处出现，没有任何装配点；`pkg/risk/manager.go` 无冷静期触发。这不是「未测试」，是「不存在」。
- **判定口径（可复现，在 `tellurion` 仓根执行；输出只列定义处，无调用点）**：

  ```
  $ git grep -n -E "NewFirewall|NewCooldownState|CooldownConfig\{" -- '*.go' ':!*_test.go'
  pkg/risk/cooldown.go:55:// NewCooldownState 构造状态机；配置不可用即失败。
  pkg/risk/cooldown.go:56:func NewCooldownState(cfg CooldownConfig) (*CooldownState, error) {
  pkg/risk/firewall.go:14://  1. `NewFirewall` 缺任何一道闸门的配置 ⇒ 装配失败（少一道门 ≠ 这道门放行）；
  pkg/risk/firewall.go:52:// NewFirewall 装配防火墙；任何一道闸门配置不可用即失败。
  pkg/risk/firewall.go:53:func NewFirewall(cfg FirewallConfig) (*Firewall, error) {
  pkg/risk/firewall.go:57:	cooldown, err := NewCooldownState(cfg.Cooldown)   ← 定义内部调用
  （此外无任何装配点）

  $ git grep -n -E "Cooldown|Firewall" -- 'pkg/backtest/*.go'
  （仅命中 qt30_state_machine_test.go / qt31_symbol_scope_test.go 里同名的 wasm i32 全局变量，与冷静期无关）

  $ git grep -n -E "[Cc]ooldown|ConsecutiveLoss|Trigger" -- pkg/risk/manager.go
  （无匹配）

  $ git grep -n -E "NewTurnoverBudget|TurnoverBudget\{" -- '*.go' ':!*_test.go'
  pkg/risk/turnover_budget.go:38:// NewTurnoverBudget 构造预算；`dailyFraction` 是日度换手上限（权益比例，(0,1]）。
  pkg/risk/turnover_budget.go:39:func NewTurnoverBudget(dailyFraction float64) (*TurnoverBudget, error) {
  （此外无任何装配点）
  ```

- **影响（哪些承诺落空）**：
  - 冷静期（`I-V35.P1/P2`）：无构造点 ⇒ 连续止损后不会冻结，`CheckOpen` 永不执行；
  - 回测同规则（`I-V35.P5`）：`pkg/backtest` 未接这两个类型，回测连「绕过」都谈不上——它从未走过这道闸；
  - 换手预算（`I-V35.P3`）：无构造点 ⇒ 日度预算不约束任何下单；
  - 因而 `E-V35-1`（`TestCooldown`）只证明库自洽、`E-V35-2` 只证明预算算法对，**均不代表线上生效**；`E-V35-3` 的对拍在当前状态下无意义（两侧同库、同进程）。
- **③ 要求**：① 实盘装配：在 `tellurion` 的 live wiring 里构造 `Firewall` / `CooldownState` / `TurnoverBudget` 并接入 `CheckOrder` / 开仓路径；② 回测装配：`pkg/backtest/engine.go` 用**同一构造**接入（禁回测自建）；③ 对拍：`e2e/v2` 新增 `TestCooldownParity`（逐 tick 期望表；不一致须点名触发类型与发生在哪一侧）；④ 审计：本仓 `internal/event` 记冻结 / 解除 / 预算（`I-V35.P6`，2026-12-01 已落，见下条）。
- **④ 约束与非目标**：不在本仓造「生效」证据；不改报文形状与状态词表；不引入墙钟（`Advance` 逻辑 tick 口径）。
- **⑤ 验收**：构造点与触发点的 grep 由「零」变为「有且只在装配层」；`TestCooldownParity` 真跑（含到期边界同一答案）；破证：摘掉任一引擎的装配 ⇒ 该侧对拍红。
- **⑥ 边界**：①②③归 `tellurion`（core）；④归本仓。
- **重开条件**：`pkg/backtest` 释放后由主任通知，按 ①②③ 施工；在此之前本条保持 ⛔，任何「冷静期 / 预算已生效」的说法须以本条否定。
- **2026-12-01 进展（E-V35-3 接线后，缺口缩小，仍未收口）**：core 侧已按 `I-V35.P5` 完成接线并真跑对拍
  （`tellurion:e2e/v2/cooldown_parity_test.go`，证据 `tellurion:reports/v2/E-V35-3/{parity.md,mutation.log}`，
  登记 `reports/v2/COVERAGE.d/w2-cooldown-parity.md`）：
  - 回测侧**已接**：`pkg/backtest/engine.go` 日循环推进时钟 + 止损成交触发、`engine_daily.go` 开仓前唯一闸门
    `cooldownAdmitOpen` → `risk.CooldownState.CheckOpen`；装配点在 `pkg/bootstrap.BuildBacktestEngine`
    （symbol / 3 交易日，配置不可用即装配失败）。实测构造点：
    `git grep -n "risk.NewCooldownState(" -- "*.go" ":!*_test.go"` → `pkg/backtest/engine.go`、`pkg/backtest/run_context.go` 两处。
  - 实盘路径**已接**：`pkg/trading/engine.go` 的 `SubmitOrder`（开仓方向）过 `CheckOpen`、保护性止损/跟踪止损
    成交后 `Trigger`；`AdvanceCooldown` 由会话按交易日推进。
  - 对拍证据口径：两侧各装同一个 `risk.CooldownObserver`（事件长在状态机内部，一侧自抄逻辑 ⇒ 无事件 ⇒ 红）；
    期望序列为写死字面量（改 `pkg/risk` 边界一处，两侧同时移位 ⇒ 同时撞红）；五刀破坏验证各自红、还原复绿、
    前后 SHA256 逐字节一致。
  - **仍缺（本条保持 ⛔ 的理由）**：① `trading.LiveEngine` **依然没有生产构造点**
    （`git grep -n "NewLiveEngine(" -- "*.go" | grep -v _test.go` 只有定义），「实盘路径已接线」≠「生产已生效」；
    ② 冷静期参数（范围 / 窗口）尚未进 run spec / provenance（参数版本化未做），今天只有内置默认值；
    ③ `Firewall` 四闸门与 `TurnoverBudget` 仍无生产构造点（本条 ①② 只覆盖了冷静期）。
- **收口判据（更新）**：`NewLiveEngine` 出现且只在生产装配层构造；`TurnoverBudget` / `Firewall` 同；
  冷静期窗口进 provenance 且能被 run spec 覆写；届时本条移入归档。
- **2026-12-01 收口（能力已建、生产未生效；本条保持 ⛔）**：
  - **已建（core `tellurion`）**：`pkg/trading.NewWiredLiveEngine` 是 `LiveEngine` 的**唯一生产构造入口**——
    缺 `CooldownStore` / `CooldownTriggerPolicy` / 权益口径 / 持久化 `Scope` / 交易时钟任一即**构造失败**
    （不返回半接线引擎）；内部固定走 `risk.NewPersistentCooldownController`（落库）并在构造时
    `pc.Restore(ctx, asOf)`（读不到库里的冷却行就不许开市）；权益改为 `func() (float64, error)`，
    取不到即上报「判据未执行，冷却未生效」并**不观测**（不用 0 / 上次值 / 初始资金顶替）。
    守卫 `internal/repoguard.TestLiveEngineOnlyBuiltThroughWiredConstructor`：生产代码直接调
    `NewLiveEngine(` 即红（唯一豁免是那个入口自己）。
  - **口径写死**：`Broker.GetAccountBalance` 的契约改为「**账户总权益**（现金 + 持仓市值）的点值」，
    判据分母取「处理该笔止损成交那一刻」的读数，不是曲线、不是可用资金、不是初始资金
    （与回测侧 `pkg/backtest` 的分母同源）。
  - **仍未满足（为何不标 ✅）**：① `LiveEngine` 在 core 全仓**零生产构造点**，真实实盘链是
    `trading.LiveTrader` + `cmd/analysis.ExecutionHandler`；② 那条链**没有成交回报流**，所以
    「止损成交 → 已实现盈亏」在真实路径上不产生 —— 冷静期、熔断、换手预算三道门在真实链上**不可达**
    （不是没接线，是缺数据面）；③ `Firewall` / `TurnoverBudget` 仍无生产构造点。
    ①②已单独立账：core `docs/TASKS.md` 的 `CORE-V2-W5-LIVE-FILL-FEED`（**明确写了本条不得以
    「LiveEngine 已接冷却」为由关闭**）。
  - **重开条件（本条）**：CORE-V2-W5-LIVE-FILL-FEED 的成交回报流落地，且真实栈能读到
    `quant.risk_cooldown_state` 的生产写入行（active / 已解除）；届时再把 `Firewall` / `TurnoverBudget`
    与冷却一起接在同一个成交回报点上。

### RISK-V36-SINGLE-EQUITY-GUARD · E-V36-4「risk 内不得重算净值 / 回撤」守卫须落 core 门禁 [P1] ✅ 2026-12-01

- **实测结论（2026-12-01 销单，core `c63c7ed`）**：core 侧已落地 `TestSingleEquitySource`
  （`go test ./internal/repoguard -run TestSingleEquitySource -v`）：扫 `pkg/risk` 17 个生产文件，
  白名单 9 条（「文件 + 行内形态」双限定），产出侧（报告/证据目录）与反向依赖（risk → core 取数）
  恒红。同批修掉本单 `③` 附带的 `TestV2Evidence` R-F 误报（`v2ParseCoverage` 改为只认行首登记条目，
  正文里的 `reports/v2/<E-ID>/…` 证据路径不再被数成第二次登记），反判据已随门禁用例落地。
  本仓侧不再需要跟踪；若将来 core 守卫被移除或白名单被放宽，另立单重开。

- **① 目标**：`E-V36-4`（`I-V36.P1`，ADR-048 D1/D2）建立可红的 `TestSingleEquitySource` 守卫：`pkg/risk/**` 出现「自行派生权益 / 回撤」即红。
- **② 上下文**：判据归口在 core `internal/repoguard`（`go test ./internal/repoguard -run TestSingleEquitySource -v`，设计 §3 原文）；本仓 `internal/repoguard` 只有证据台账（`evidence_test.go`）与 `no_future_access_test.go`，无架构守卫族，且门禁文件归门禁维护者。**本仓不改 core 的 `internal/repoguard/**` 与 `docs/TASKS.md`**。
- **③ 要求**：门禁维护者按 [`docs/requests/core-repoguard-single-equity-source.md`](requests/core-repoguard-single-equity-source.md) 施工（判什么 / 白名单与理由 / 行为侧用例已写全）；**同文稿第二条**附带 `TestV2Evidence` 的 R-F 误报：`v2ParseCoverage` 按整行收 E-ID，正文里写 `reports/v2/<E-ID>/…` 证据路径会被数成二次登记（门禁在惩罚正确写法），需改为只认行首登记条目，附正负反判据；行为侧用例（注入 `Portfolio` 假实现返回 `Equity=0` ⇒ 必须拒绝）随该单在 core `pkg/risk` 落。
- **④ 约束与非目标**：不新增 contracts 规则族；不得把 `ParameterBounds.MaxDrawdownLimit`（阈值）误判为实测回撤；白名单须「文件 + 行内形态」双限定。
- **⑤ 验收**：`TestSingleEquitySource` 真实存在且能红（在 `pkg/risk/checkorder.go` 里把 `view.Equity` 换成本地累加 ⇒ 守卫红）；白名单内只读位形不得误报。
- **⑥ 边界**：守卫与行为用例归 `tellurion`（core）；本仓只登记并提供消费侧事实（本仓不持有权益 / 回撤数据源）。
- **重开条件**：门禁维护者接单并给出守卫文件路径；或 `E-V36-4` 在 core 台账被重新指派。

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

## 二、v2.0 W1/W2 已收口（2026-12-01，待并入归档）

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
     > 2026-12-01 更新：**第三族 `parameter_bounds` 已可落库**——两条 `DO $$ … $$` 迁移把该取值纳入两张表的 `type CHECK`（旧四类行不受影响、重复执行不报错；真库四态判据 `internal/pgstore/bounds_pg_test.go`，写法见 `docs/db-schema.md` §4/§7.5）。本条剩余部分只指 `governance_blacklist` / `overnight_budget` 两族**仍不可落** `risk.rule_*`；重开条件不变（各自立单放宽词表）。
     > 2026-12-01 更新（第三笔）：**两处闸门已接线**（不只是函数在旁边）：`governance_blacklist.as_of` 不得为未来 → `create`/`update` 写路径拒（时钟取 `Service.Now`，0 行落库、既有行 head/审计不动）；`overnight_budget` 未校准 → `approve` 调 `ValidateForActivation` 拒（错误点名阈值集 / 白名单 / 负责的阈值 / 补法；已 active 的重放保持幂等）。两处各有「摘掉接线必红」的反证用例：`internal/rule` 单测 + 真库腿 `internal/pgstore/families_pg_test.go`。
     > 2026-12-01 更新（同批第二笔）：**`governance_blacklist` / `overnight_budget` 也已落库**，本条「落库待 W2」**整条关闭**（词表 7 值、库侧不缺列，判据 `internal/pgstore/families_pg_test.go`）；当时登记的两处「校验写了没人调」缺口已由第三笔接线关闭。
  2. **阈值校准属 `I-V32.P6`（W2）**：`calibratedOvernightThresholdSets` 为空，任何 `overnight_budget` 阈值集启用都会被 `ValidateForActivation` 拒绝（这是预期行为，不是缺陷）；阈值须由历史分位 + 样本外校准得出。重开 = W2 产出 `reports/v2/E-V32-4/event-study.md` 后把版本登记进白名单，并在 `reports/v2/E-V32-1/thresholds.md` 更新校准状态。
  3. **盘前扫描属 `I-V31.P3~P6` + core `I-V31.P4/P5`**：名单生成、盘前扫描/漏扫告警、订单闸门、PIT 回测、复核与移除流程均未实现；名单条目表与按 `list_version_hash` 的内容寻址存储同样待立数据面单。重开 = 各自仓任务单承接；本仓只提供名单模型与规则参数真相。
     > 2026-12-01 更新：**复核与移除流程已由 `RISK-V2-W2-BLACKLIST-REVIEW` 落地**（名单条目表 + 复核留痕表 + 四端点）；仍未做的是**盘前扫描作业**（`I-V31.P3`）与 **core 侧订单闸门 / PIT 回测**（见 §3.1）。名单版本内容寻址（`list_id` 列 + 按名单过滤派生 hash）已于同日补落，见 §二重开条件 1。

### RISK-V2-W2-BLACKLIST-REVIEW · v2 治理黑名单复核面（申诉 / 审批 / 移除 / 历史）[P0] ✅ 2026-12-01（`eee0e2f`）

> 档 5（v2 门禁）· 来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W2 ⑰（`I-V31.P3~P6`）、§3 `E-V31-4`（矩阵第 1054 行，类别 `T`）、行 683 落点 `risk:internal/httpapi`；裁决：ADR-046 D4（risk 是名单真相与审批面）；前置：`RISK-V2-W1-RULE-CONTRACT-EXT`（`27fbc02`）已交付名单模型与规则参数

- **① 目标**：误杀可申诉、可移除，且「移除须理由 + 审批」不是自报布尔位——没有理由或没有已批准申诉，**在库层与领域层都落不下去**；复核历史 append-only、可审计；名单入库不得「入库即生效」，也不得靠重放 ingest 复活已移除条目。
- **② 上下文（实测 2026-12-01）**：改动前 `internal/rule/blacklist.go` 只有 `BlacklistEntry` 模型与 `ActiveAt`（`[effective_from, expires_at)` PIT 判定），**没有任何存储**——`ddl.go` 无名单表、`pgstore` 无名单实现；`httpapi` 路由 13 条且与 `policy.go` 双向对拍（少一条即红），无任何 blacklist 路由；`E-V31-4` 在验收矩阵第 1054 行登记为「门禁未建」，建成前不得声称通过。同批 `E-V31-2`（行 681，core `pkg/risk/checkorder.go`）、`E-V31-3`（行 682，core `pkg/backtest`）、`E-V32-3`（行 697，core `pkg/risk`）三条落 core，本仓不越界（见 §3.1）。
- **③ 要求**（逐条落地）：① 新增 `internal/rule/blacklist_review.go`：`BlacklistStore` 端口（带 `Tx` 事务语义）+ Memory 实现 + `BlacklistService{Entry,UpsertEntry,SubmitAppeal,ApproveAppeal,Remove,History}`；② `BlacklistEntry.Validate` 增「公告时间必填」（无公告时间无法做 PIT），`UpsertEntry` 另加两条需时钟/既有状态的判定：`announce_time` 不得为未来（公告未发生不得入名单）、不得把已 `removed` 条目写成 `active`（复活必须走申诉/审批）；③ `ddl.go` 增 `risk.blacklist_entries` + `risk.blacklist_reviews` + 索引（12 → 15 条幂等 DDL），库层用 `CHECK ((kind = 'removal') = (approval_seq IS NOT NULL))` 让「无审批移除」不可表达；④ 新增 `internal/pgstore/blacklist.go`：独立 `BlacklistStore` 类型（`Tx` 复用包级事务骨架 + 事务内 `FOR UPDATE` 行锁），抽出 `inTx(ctx, db, fn)` 避免第二份 BEGIN/ROLLBACK/COMMIT；⑤ `httpapi` 增 4 端点（申诉 / 审批 / 移除 / 历史）+ `policy.go` 4 条（trader / admin / admin / viewer+trader+admin，均不开 `service`）+ 3 个错误码；⑥ `cmd/riskservice` Memory / PG 双模式都装配，未装配则四条路由不注册（不留「端点开着但写不进库」的假面）；⑦ 证据 `reports/v2/E-V31-4/` + `COVERAGE.d/w2-blacklist-review.md` 登记。
- **④ 约束与非目标**：只改 `tellurion-risk`；**不碰** `internal/repoguard/**`；**不改** core（订单闸门 / PIT 回测 / 降仓三条腿挂起，见 §3.1）；`BlacklistEntry.ActiveAt` 语义不变（左闭右开）；不做盘前扫描作业（`I-V31.P3`）与漏扫告警；不给名单条目加 `list_id` / `list_version_hash`（内容寻址随 `I-V31.P3/P5` 立单，见重开条件）；复核端点不开 `service` 角色。
- **⑤ 验收（实测 2026-12-01）**：① 判据 `go test ./internal/httpapi -run TestBlacklistReview -v` → exit 0（缺理由申诉 400 且不落库 / 无审批移除 409 且条目仍 active、历史不多一条 / 自批 409 / 缺理由移除 400 / 移除成功置 `removed` 且申诉+移除去两条历史按 `seq` 升序 / 同一审批二次消费 409 / 未知标的 404 / 非法 `seq` 与未知字段 400 / 空历史编码 `[]`）；② `go test ./internal/rule -run 'TestBlacklistReviewDomain|TestMemoryBlacklistStoreDirect' -v` → exit 0（ingest 缺公告时间与未来公告拒收、重复待决申诉拒、申诉人不得自己移除、ingest 不得复活 removed、Memory Store 端口逐个方法契约）；③ `RISK_TEST_DSN=…tellurion_risk_test go test ./internal/pgstore -count=1 -v` → exit 0（`TestBlacklistReviewOnRealPG` 真库落痕 + `TestMigrationReplay_Integration` 新表可重放）；④ `go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿；⑤ 覆盖率 total 77.4%（改前 74.6%，门 69），`internal/rule` 88.5%、`internal/httpapi` 90.3%、新增文件 `blacklist_review.go` 语句覆盖 93%+；⑥ 破坏验证两轮（`reports/v2/E-V31-4/mutation.log`，独立临时副本、逐字节还原、三处 SHA256 实测）：摘掉「已批准申诉」闸门 ⇒ 判据红；摘掉「移除理由」校验 ⇒ 判据红；⑦ `go test ./internal/repoguard -run TestV2Evidence -count=1` → exit 0。
- **⑥ 边界**：`internal/rule/{blacklist.go,blacklist_review.go,ddl.go,errors.go}` 及测试、`internal/pgstore/{blacklist.go,blacklist_pg_test.go,pgstore.go,migrate_test.go}`、`internal/httpapi/{api.go,policy.go,blacklist.go,api_test.go,blacklist_review_test.go}`、`cmd/riskservice/main.go`、`reports/v2/**`、`docs/{db-schema,api-schema,ARCHITECTURE}.md`；core 订单闸门/PIT/降仓与 data 名单事件源**不在**本单。
- **重开条件（如实登记）**：
  1. ~~**名单版本内容寻址未落**~~ **已落（2026-12-01 实测）**：`risk.blacklist_entries` 已加 `list_id`（旧行归 `default`，`rule.DefaultBlacklistListID`；列 NOT NULL 且无默认值，漏写被库拒 23502），主键换成 `(list_id, symbol)`；`ListVersion` / `VerifyListVersion` 按 `list_id` 过滤后再派生内容 hash（`list_id` 不参与 hash，但决定哪些条目算这份名单）。判据：内存腿 `TestListVersion_TwoListsDiffer`（两份名单 hash 必须不同、同一 symbol 可同属多名单且互不污染、拿 A 的 hash 验 B 必拒）、`TestListVersion_EntryOrderDoesNotMatter`、`TestListVersion_RequiresListID`；真库腿 `TestBlacklistListIDUpgradeOnRealPG`（退旧形状 → 迁移两遍 → 旧行归 `default`、漏 `list_id` 得 23502、复合主键、三份名单三 hash）。破证：去掉 `list_id` 过滤 ⇒ 两腿同时红（跨名单条目塌成一份、派生时 duplicate symbol 拒）。**摘外键的配套（同日）**：`risk.blacklist_reviews` 自带 `list_id` / `symbol` / `entry_announce_time` 快照，读历史给出 `entry_state`（current/removed/rebuilt/absent/unknown），判据 `TestHistory_RemovedThenRebuiltEntryIsNotClaimed` + 真库腿 `TestBlacklistReviewSnapshotsOnRealPG`（申诉→移除→同 symbol 重建→历史仍指回原来那次；条目消失 → absent 不报错；无快照旧留痕 → unknown）。剩余归 `I-V31.P3/P5` 的是**盘前扫描作业本身**与多名单复核 URL（复核面今天钉在默认名单，见 `docs/db-schema.md` §7.5）。~~原挂起说明：未落 `list_id` / `list_version_hash` 列~~
  2. **订单闸门 / PIT / 缺数据降级三条腿**：归 core，本仓不改；重开条件见 §3.1。
  3. **第 3 态四眼取舍**：`AUTH_INSECURE_EXPOSURE=loopback-published` 下所有调用方 actor 恒为 `open-access`，四眼原则会让审批恒 409（复核不可用）。这是「显式开放鉴权」的已知代价，不是缺陷；要复核就必须配 `JWT_SECRET`。重开 = 若主任要求第 3 态也能复核，须先裁决四眼豁免的口径（本仓不自行放宽）。**真鉴权下的四眼行为未验证** —— 必测项已立为 §3.2（与 core「配 `JWT_SECRET` 后全闸复验」单联动），建成验过前复核面在第 1 态不得声称通过。

## 三、跨仓指针（不在本仓，勿双写）

| 事项 | 去哪 |
|---|---|
| core 侧风控快照消费、热更新与凭证路径 | `tellurion:docs/TASKS.md` → `CORE-RISK-SNAPSHOT-RELOAD` / `CORE-RISK-CREDENTIAL-PATH` |
| 快照形状与冻结词表 | `tellurion-contracts:docs/TASKS.md` |

### 3.1 挂起：core 侧黑名单 / 隔夜腿（本仓不越界，2026-12-01 登记）

> 依据：`tellurion-docs:docs/design/v2-0-implementation-design.md` §3 矩阵第 681 / 682 / 697 行。
> 三条的落点都是 core 订单路径与回测，属 `tellurion` 仓；risk 仓**只**提供名单真相、规则参数与复核留痕，
> 不替 core 建桩、不在 core 仓外改其代码（越界改会绕过真实门禁，等于假绿）。

| E-ID | 设计点 | 归属仓 / 落点 | 设计判据（建成后照此验） | 现状 | 重开条件 |
|---|---|---|---|---|---|
| `E-V31-2` | `I-V31.P4` 订单闸门 | `tellurion:pkg/risk/checkorder.go` | 命中黑名单的**买单被拒**；名单缺失或 `list_version_hash` 不符 → fail-closed | ⛔ 门禁未建（risk 侧只有名单录入用例） | core 立单实现 `I-V31.P4` 并加 `go test ./pkg/risk -run TestBlacklistGate -v`；本仓侧已就绪（快照名单按 `list_version_hash` 提供、`ActiveAt` PIT 判定） |
| `E-V31-3` | `I-V31.P5` 回测 PIT | `tellurion:pkg/backtest` | **按公告时间生效**：事后名单回灌历史 → 测试红 | ⛔ 门禁未建 | core 立单实现 `I-V31.P5` 并加 `go test ./pkg/backtest -run TestBlacklistPIT -v`；本仓 `BlacklistEntry.ActiveAt` 已按 `[effective_from, expires_at)` 判定，core 不得改用「抓取/入库时间」 |
| `E-V32-3` | `I-V32.P5` 缺数据降级 | `tellurion:pkg/risk` | 盘前作业缺数据 → 执行 `conservative_default` **降仓而非放行**，且降级原因可审计 | ⛔ 门禁未建（risk 侧只有阈值参数用例） | core 立单实现 `I-V32.P5` 并加 `go test ./pkg/risk -run TestOvernightDegrade -v`；本仓 `ConservativeCapMultiplier`（缺数据 → `halt` → 乘数 0）已提供降级参数，结构性不可表达「缺数据即放行」 |

> risk 侧已交付且**不重复施工**的相关内容：名单真相与审批面（`RISK-V2-W2-BLACKLIST-REVIEW`，`eee0e2f`）、
> 两族规则参数与「未校准拒绝启用」闸门（`RISK-V2-W1-RULE-CONTRACT-EXT`，`27fbc02`）。
> 三条 core 腿建成前，`E-V31-2` / `E-V31-3` / `E-V32-3` 在任何仓都**不得声称通过**。

### 3.2 JWT 复验必测项：黑名单复核面的四眼（与 core「配 `JWT_SECRET` 后全闸复验」联动）

> 背景：core 台账挂着「开放姿态（第 3 态）下验过无人干预、配 `JWT_SECRET` 后必须复验」那一条；
> 本条是它在 risk 仓的**具体实例**，不能让结论只停在 `docs/api-schema.md` 的注释与 §二重开条件 3 里。
> 建议挂到 core 复验单的「必测项」清单下（跨仓引用写 `tellurion-risk:path`，不双写正文）。

**现状（如实登记）**：risk 侧复核面只在两种环境下验过——
① 单测（`internal/httpapi/blacklist_review_test.go`，用 `X-Actor` 头注入身份，非真 JWT）；
② 第 3 态（`AUTH_INSECURE_EXPOSURE=loopback-published`）下**所有**调用方 actor 恒为 `open-access`，
四眼原则使审批/移除恒 `409 blacklist_review_conflict`。即：**「开放姿态下验过无人干预」不覆盖复核面，
真鉴权下的四眼行为未经验过**。

**必测项（第 1 态，`JWT_SECRET` 已配，真服务实跑）**：

1. `POST /api/risk/blacklist/{symbol}/appeals`（trader A 的 token）→ `201`，`status=pending`；
2. 同端点换 admin B → 新建一条被拒（同标的只许一条待决申诉）→ `409`；
3. `POST …/appeals/{seq}/approve` 用 **A 的 token** → `409`（自批，四眼）；
4. 同端点用 **B 的 token** → `200`，`status=approved`、`decided_by=B`、`decided_at` 非空；
5. `POST …/removals` 用 **A 的 token** → `409`（申诉人不得自己执行移除）；
6. 同端点用 **B 的 token** → `200`，`status=applied`；`GET …/reviews` 返回申诉 + 移除两条、`seq` 升序；
7. 无 token → `401`；`viewer` 的 token 调 1/3/5 → `403`；`GET …/reviews` 用 `viewer` → `200`。

**通过判据**：7 条全绿且库内 `risk.blacklist_entries.status='removed'`、`risk.blacklist_reviews` 两条留痕都在。
**重开条件**：core 起「`JWT_SECRET` 全闸复验」隔离栈时同批执行；本仓不单独起栈（避免写窗口）。
验收后把结果回填本节与 `reports/v2/E-V31-4/review.md`，并把 §二重开条件 3 从「未验证」改为实测结论。

## 维护本文件

- **新增单**：写全六字段；六字段里必须显式引用**冻结契约的路径与节号**（契约仓的包路径、设计文档的节号），不许写"参考相关实现"。
- **派工前先证伪前提**：读码核对工单写的前提；不符就停下回报 + 给拆法，不硬做、不扩范围。
- **跨仓引用写 `repo:path`**（如 `tellurion:docs/TASKS.md`），不做可点击相对链接。
- **顺序纪律**：同一波次内撞同一批文件的单按单号串行，一单一 commit。
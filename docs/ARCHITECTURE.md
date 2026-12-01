---
status: active
last-verified: 2026-11-30
verified-by: 2026-11-30 文档复核（新增 v2 目标指针 / 目标增量节与本次治理修复；仅文档复核，未重验代码现状）；此前：2026-11-11 文档对齐审计 —— `SVC-CORE-RISK-RETIRE`（2026-11-09）与 `SVC-RISK-G1/G3/G4`（2026-11-10）收口后校准：core 消费走 `contracts/risk` + `risk.PolicyFromSnapshot`（不经本仓 `ParseBundle`）、`risk_manager.*` 已删、`resolve_enabled` 出厂 `true`、探针改 HTTP、DDL 条数 12；此前 裁-15 鉴权接线（ADR-0005）+ QT-42 X3c core 腿
---

# 架构 — tellurion-risk

## 1. 定位

风控规则的**真相源** + 聚合监控与熔断。

关键判断：**同步裁决留在 core 进程内**。风控出仓的是"规则怎么定义、版本怎么管、跨策略敞口怎么看"，不是"每笔订单要不要放行"。

## 2. 分层

```
写侧（人 / 审批）                     读侧（内核 / 实盘）
  rule → revision → approve            resolve → bundle（run 前 1 次）
  → version_hash                       → RiskPolicy（进程内）
        │                                     │
        ↓                                     ↓
   risk.rule_defs / _revisions / _snapshots / limits / events / breakers / audit / blacklist_*

   监控层：exposure / alerts / evaluate（聚合，异步）
```

## 3. 组件职责

| 组件 | 职责 | 不做 |
|---|---|---|
| 规则管理 | 定义 / 版本 / 审批状态机 | 不执行裁决 |
| 快照 | 内容寻址、永不失效 | 不解析规则语义 |
| 事件收集 | 异步批量落库 | 不在热路径 |
| 监控 | 敞口 / 告警 / 报表评估（只读 `risk_events` 聚合） | 不运行检测器（检测器留 core）、不阻断下单（阻断靠熔断指令） |

## 3.1 包布局（现状，2026-11-11）

```
cmd/
  riskservice/       进程入口：PG（-dsn / RISK_DATABASE_URL，启动时 Migrate）或 Memory → rule.Service + httpapi
                     默认监听 127.0.0.1:8089（ADR-036 G0；从 8086 移开，避开 ai-service）
internal/
  rule/              领域核心：RuleType/Scope/Status 冻结枚举、Revision 校验与参数规范化、
                     参数字典（params.go：旧四类 14 个标量 + v2 可选族
                     `governance_blacklist` / `overnight_budget`，写侧严格 / 读侧只拒未知键，见 db-schema §7；
                     `parameter_bounds` 的键集与取值域不抄进本词典，委托 contracts 唯一裁定）、
                     VersionHash、快照内容寻址（Snapshot / SnapshotHash / ParseBundle）、
                     名单模型（blacklist.go：形状与内容 hash 委托 contracts/risk —— BlacklistEntry 别名 +
                     `BlacklistListHash`/`VerifyBlacklistListHash`；PIT 生效判定 + 条目入库校验留在本仓）与
                     V-31 复核面（blacklist_review.go：条目入库 / 申诉 / 审批 / 移除 / 历史 +
                     BlacklistStore 端口与 Memory 实现，含 `ListVersion` / `VerifyListVersion` 内容自校验）、
                     隔夜阈值族（overnight.go：校准白名单 + 「未校准拒绝启用」闸门）、
                     硬边界与熔断阈值族（bounds.go：委托 contracts `ParseParameterBounds`；三阈值缺键/null
                     = 未登记、显式 0 拒收，`CircuitThresholds` 让「没登记」可判定，不补默认值）、
                      Store 端口（含 Tx 事务语义）+ Memory 实现、Migrations()（**15 条**幂等 DDL：1 schema + 9 表 + 4 索引 + 1 ALTER，实测 `internal/rule/ddl.go`）、
                      Service（Create / Update / Approve / List / Audit / Resolve / GetSnapshot）
  pgstore/           PG 实现：rule.Store / event.Store / event.Reader / breaker.Store /
                     rule.BlacklistStore（BlacklistStore 类型；Tx = 数据库事务 + FOR UPDATE 行锁）+ Migrate
  event/             X3c 事件：wire Event / 逐条校验 / 去重键 + Memory 实现 / Service.Ingest；
                     监控聚合：Reader 端口 + Memory/PG 读取 + exposure / alerts / evaluate 投影（ADR-0004）
  breaker/           X3d 熔断：wire Command / 冻结动作枚举 / 幂等键 + Memory 实现 / Service.Apply
  httpapi/           传输层：标准库 http.ServeMux 的 4 个规则端点 + 3 个快照端点 + 1 个审计读端点 +
                     1 个事件端点 + 1 个熔断端点 + 3 个监控端点 + 4 个黑名单复核端点（**全部**过 Authorizer 闸）+
                     严格解码 + wire code 映射；auth.go 是 kit net/http 适配，policy.go 是路由 → 角色表
doc.go               仓级包文档（无代码）
```

**依赖方向单一**：`cmd/riskservice` → `internal/httpapi` / `internal/pgstore` → `internal/rule` / `internal/event` / `internal/breaker`；
`internal/rule` 不 import 传输层，也不 import `database/sql`（事务边界由 Store 端口表达，见 ADR-0003）。
`internal/httpapi/auth.go` → `tellurion-kit/auth/httpadapter`（机制），policy 表留在本包（策略，ADR-0005）。

**部署（G0，2026-10-26）**：仓内自带 `Dockerfile`（多阶段、非 root）+ `deploy/compose.yaml`；
端口 **8089** 是唯一对外端口（容器内 `-addr 0.0.0.0:8089`，宿主发布 `127.0.0.1:8089`）。
健康检查是 **HTTP 探针**：`GET /healthz`（进程存活）/ `GET /readyz`（PG 可连 + 迁移已执行；内存档标 `store:"memory"`），
两条**公开**、不鉴权、不限流（G1，2026-11-07；原 TCP 探针口径作废）。配置只经 env
（`RISK_DATABASE_URL` / `JWT_SECRET` / `AUTH_INSECURE_EXPOSURE` / `RISK_EVENTS_EXPECTED`），不入镜像、不落库。
**未落**（2026-11-11 订正）：外部推送通道；`POST /events` 的审计行（事件身份已落 `risk.risk_events.actor`，QT-80）；
熔断**执行方**与 ACK（X3d，须升格 ADR）。core 侧消费接线已于 **2026-11-09** 落地（`SVC-CORE-RISK-RETIRE`：
`resolve` 内联 `snapshot` → `risk.PolicyFromSnapshot`，**不走**本仓 `ParseBundle`）；`risk_rules_hash` 生产者见 QT-66。
清单见 `docs/TASKS.md` 剩余 3 项（均 ⏸）。

## 4. 三份契约（功能的边界就在这三份文件里）

| 维度 | 文件 | 回答什么问题 |
|---|---|---|
| 数据形状 | [`db-schema.md`](db-schema.md) | 本仓拥有哪些表？谁能写？ |
| 接口形状 | [`api-schema.md`](api-schema.md) | 对外暴露什么？错误码与幂等怎么做？ |
| 流向与顺序 | [`dataflow.md`](dataflow.md) | 数据怎么流？哪里 fail-closed？ |

## 5. 依赖方向

```
contracts（`risk` 快照 DTO 于 2026-11-11 落 v0.10.0）+ kit（鉴权，2026-11-12 升 v0.5.0 / Go 1.26.11）
        ↑
 tellurion-risk ──(HTTP 粗粒度)──► core 进程内 RiskPolicy
        └──(HTTP 异步)──► 事件回传
```

- 规则侧**唯一跨仓 import = `contracts/risk`**（2026-11-11 `RISK-CONTRACTS-SNAPSHOT-MIGRATION`，ADR-040）：
  `Snapshot` / `SnapshotRule` / `Scope` / `RuleType` / `DomainSnapshotHash` 与四个跨仓哨兵是契约侧的**类型 / 常量 / 错误别名**，
  `SnapshotHash` 退化为 `contractsrisk.Snapshot{Rules: rules}.Hash()` 的薄封装。版本 hash（`VersionHash`）与参数字典
  仍在本仓（服务策略，域标签风险见 `db-schema.md` §5）。
- 唯一第三方依赖是 PostgreSQL 驱动 `github.com/jackc/pgx/v5`（仅在进程入口注册驱动，见 ADR-0003）；
  领域包只依赖 `database/sql` 的抽象（`internal/pgstore`），不感知驱动实现。
- 契约迁移状态：`RuleSnapshot`（快照）形状与编码在 `contracts/risk`（第二个 Go 使用方 = core，2026-11-09；本仓 2026-11-11 改别名引用）；
  `RuleEvent` / `BreakerCommand` 仍只有本仓一个 Go 使用方，按 ADR-0001 ① 继续留本仓。

## 6. 关键决策

- [`adr/0001-两层结构-真相源出仓裁决留内核.md`](adr/0001-两层结构-真相源出仓裁决留内核.md)
- [`adr/0002-规则版本-hash-与审批状态机的裁决.md`](adr/0002-规则版本-hash-与审批状态机的裁决.md)
- [`adr/0003-pg-store-与事务边界.md`](adr/0003-pg-store-与事务边界.md)
- [`adr/0004-监控三端点是聚合与报送而非检测.md`](adr/0004-监控三端点是聚合与报送而非检测.md)
- [`adr/0005-鉴权接入-kit适配与本仓策略表.md`](adr/0005-鉴权接入-kit适配与本仓策略表.md)
- [`adr/0006-service角色只开两条服务间链路.md`](adr/0006-service角色只开两条服务间链路.md)

## 7. 非目标（明确不做）

- 不做同步裁决服务
- 不持有订单/持仓
- 不做券商对接
- 不做回测

## 8. 分期与状态

| 阶段 | 内容 | 状态 |
|---|---|---|
| X3a | 规则定义 + 版本 + 审批状态机 + 审计 | 🔶 已实装（`internal/rule` + `internal/httpapi` 4 端点；PG Store / 迁移执行 / 事务边界已落（2026-10-24，ADR-0003）；鉴权已落（2026-10-25 裁-15 + ADR-0005：全端点过闸，`actor` 从 claims） |
| X3b | 快照 + `resolve` / `bundle` | 🔶 已实装（`risk.rule_snapshots` DDL + 快照内容寻址 + `resolve`/`snapshots/{hash}`/`bundle` 三端点 + `rule.ParseBundle` 进程内边界，Memory/PG 双实现）；F3 订正（2026-11-11）：✅ `risk_rules_hash` 生产者已落（QT-66），✅ 消费侧已接（`SVC-CORE-RISK-RETIRE`，2026-11-09）——core 走 `resolve` 内联 `snapshot` → `risk.PolicyFromSnapshot`（`contracts/risk.Verify()`），**不经**本仓 `ParseBundle`；`bundle` 端点今天零消费方（保留为仓内边界 / 其他消费方备用） |
| X3c | 事件回传 + 监控聚合 | ✅ 已实装（2026-10-24：`internal/event` + `POST /events` 批量/去重键/207；监控 3 端点只读 `risk_events` 聚合/报表，ADR-0004；鉴权闸 fail-closed）。**生产侧已接（2026-10-25）**：core 的告警按 `verdict:"alert"` 回传 ⇒ `alerts` / `evaluate` 不再是结构性空集（开关 `risk_service.events_enabled` 默认关） |
| X3d | 熔断指令（幂等） | 🔶 已实装（`internal/breaker` + `POST /breakers` + `risk.circuit_orders`：`breaker_id` 幂等键、200 applied/already_applied、409 载荷冲突）；执行方与 ACK ⛔ 升格 ADR |

## 9. 接口对表（M8 前置 · ✅ 2026-10-22）

> **本节是什么**：`tellurion:docs/TASKS.md`「五、X 线」公共前置 ② 要求的**接口对表本体**（模板 = `tellurion:docs/design/qt-decoupling/data-service-contract-and-ownership.md` §4.1）。逐个 port / DTO / endpoint 列 **签名 + 错误语义 + 版本策略**；缺一列就是没对完表。
> **实测基线**：core `dbe4c68`（2026-10-22；QT-63 已落）。行号一律取 `git show HEAD:<path>`。复核方式：`git -C ../tellurion show HEAD:<path> | sed -n '<line>p'`。
> **⚠️ 本节是 2026-10-22 的历史快照**：F1–F5 描述的是 core 旧消费形态（bundle / `risk_manager.*` / 不升格容器）。**2026-10-26 本仓已升格容器**（G0），**2026-11-09 `SVC-CORE-RISK-RETIRE` **已把限额真相迁到快照（`risk_manager.*` 删除、`resolve_enabled` 出厂 `true`、消费走 `contracts/risk` + `risk.PolicyFromSnapshot`）。**行号与「今天」不再代表现状**——现状看 §3.1 / §8 与 `dataflow.md` §1。
> **列口径**：「今天」= 源码实测；「契约位」= S1（QT-05）后 contracts 的落点，写 `core-only` 表示今天**不满足** contracts ADR-0001 ① 的「≥2 个仓使用」判据（不是永久留 core）；「版本策略」按 QT-19 的 MAJOR / MINOR / PATCH 判定。
> **引用**：`tellurion:docs/design/qt-decoupling/kernel-interface-map.md` §5（风控注入点）与 §二（输出面）；`tellurion-contracts:docs/API.md:134`（`domain.RiskManager` 已登记）、`tellurion-contracts:docs/API.md:173`（`BacktestResult` 无 `status`）。

### 9.1 五条前置事实（每条都会改变施工判断）

| # | 事实 | 取证（core `dbe4c68`） | 对施工的后果 |
|---|---|---|---|
| F1 | **同步裁决 port 只有接口 + panic stub**：`*RiskManager` 实现的是 `domain.RiskManager` 三方法，**没有 `CheckOrder`**；注入面收的是**具体类型**。 | `pkg/risk/interfaces.go:65`（`RiskEngine` 四方法）、`:69`（`CheckOrder`）、`:93`（stub panic）、`:108`（`_ domain.RiskManager = (*RiskManager)(nil)`）；`pkg/domain/types.go:204`；`pkg/backtest/engine.go:1843`（`SetRiskManager(*risk.RiskManager)`）、`pkg/backtest/options.go:51`（`WithRiskManager(*risk.RiskManager)`）。`grep -rn 'CheckOrder(' --include='*.go' pkg cmd e2e \| grep -v _test` = 2 命中（声明 + stub），**零调用**。 | QT-42 ③-②「现状 `RiskManager` 已无状态，可直接适配」**只对三个冻结方法成立**；`CheckOrder` 是**净新增**（连同错误语义）。接口化必须改 core 的两个注入入口（内部 breaking，属实现单）。「无状态」的精确含义：字段全是构造期配置 + logger（`pkg/risk/manager.go:13/40`、`pkg/risk/stoploss.go:14-23`、`pkg/risk/regime.go:16-21`、`pkg/risk/volatility.go:16-23`），无请求级可变状态 ⇒ 并发只读安全；`TakeProfitChecker` 的 map 可变（`pkg/risk/take_profit.go:366`），**不在 `RiskManager` 里**。 |
| F2 | **`OrderIntent` / `Verdict` 只有一个 Go 使用方**；设计 §5 把它们画进 contracts，按 ADR-0001 今天不成立。 | `pkg/risk/interfaces.go:29/46`；`pkg/live/interfaces.go:34` 是 **core 内别名**；contracts 仓没有 risk 包（`tellurion-contracts:docs/API.md:134` 只登记 `domain.RiskManager`）。 | port 留 core；X3b 冻结的是 **wire JSON**（字段名 / 类型），不是 Go 类型。只有出现第二个 Go 使用方（本仓服务端也 import 同一 DTO）才按 ADR-0001 ① 迁 contracts。`TestOrderIntentFields`（`pkg/risk/interfaces_compliance_test.go:126`）用反射冻结字段集，加字段要同步它。 |
| F3 | **`risk_rules_hash` 的写入路径已就位（QT-63，2026-10-22），但今天恒为空。** | `pkg/backtest/provenance.go:194`（生产者显式填 `RiskRulesHash: ""`）、`:220`（映射进记录）；`pkg/storage/run_provenance.go:33`（`RunProvenanceRecord`）/`:56`（DDL）/`:86`（`SaveRunProvenance`）/`:126`（`GetRunProvenance`）；`pkg/storage/postgres.go:1189-1193`（Migration 056 收编）；`pkg/backtest/contracts/provenance.go:174`（字段）、`:216`（无条件 `c.Str` 进 canonical）。 | QT-42 ⑤「结果能记 `risk_rules_hash`」**不再依赖 QT-63**：表与写入路径都已落，只差 X3b 把空串换成真值。空串**也参与** canonical hash ⇒ 开启风控分量后，同参 run 的 `run_spec_hash` 会变——这是**语义变更**（hash 域不变），不是 bug；跨开启点的 hash 不可比，双跑对拍必须锁同一快照。 |
| F4 | **`/api/risk/*` 在 core :8085 已被四条进程内端点占用**。 | `cmd/analysis/handlers_risk.go:50-57`；`docs/openapi.yaml:1605/1629/1657/1696`；这些端点背后是 in-process `*risk.RiskManager`（`handlers_risk.go:24-32`），回测引擎从不 HTTP 调自己。 | 本仓 HTTP 面若也挂 `/api/risk/*`，升格时**必须**按最长前缀划所有权；本仓**永不接管**这四条（它们是进程内 RiskManager 的调试面）。命名待裁 **R1**。 |
| F5 | **M5：六仓 ≠ 六进程；U7（compliance / alert 归属）** 已裁（2026-10-24）。 | `tellurion:docs/design/qt-decoupling/repo-inventory.md` §1.2 与 §3.1 U7；本仓 `docs/TASKS.md` U7 裁决条。 | 本仓今天只到「仓内实现 + core 侧 port」，**不升格容器**。U7 定为「拆分」：6 个检测器 + 减持 + 大额报送留 core 进程内 `alertLoop`，告警的通道编排与报送归本仓；`monitor/*` 三端点按此冻结为**只读 `risk_events` 的聚合/报表**（ADR-0004）。熔断指令的**执行方**仍等升格 ADR。 |

### 9.2 A 组 · 进程内 port（同步，零网络）

| 成员 | 今天（签名 + 取证） | 契约位 | 错误语义 | 版本策略 |
|---|---|---|---|---|
| `domain.RiskManager` | 三方法（`pkg/domain/types.go:204`）：`CalculatePosition(ctx, Signal, *Portfolio, *MarketRegime, float64, []OHLCV) (PositionSize, error)` · `DetectRegime(ctx, []OHLCV) (*MarketRegime, error)` · `CheckStopLoss(ctx, []Position, map[string]float64) ([]StopLossEvent, error)` | `contracts/domain`（S1 随 QT-05 整包迁；`tellurion-contracts:docs/API.md:134` 登记为 stable） | 接口本身不带哨兵；实现见下三行 | **frozen**：签名逐字对齐；删 / 改方法 = breaking（所有实现红） |
| `RiskManager.CalculatePosition` | `pkg/risk/manager.go:86` | core（实现留 core） | 空 `symbol` / nil `portfolio` ⇒ `errors.InvalidInput`（`:95-99`）；**ATR 不足回落 2% 默认值**（`:133-165`）、**`currentPrice <= 0` 被改写成 `100.0`**（`:120-122`）——后者与「缺失不得变成合理值」冲突，X3 适配时**不得**照搬进快照路径；批量版对空 `symbol` **静默跳过**（`:209-211`），与单条版报错不一致 | 行为变更（含默认值）走 MINOR + CHANGELOG；`RiskManagerConfig` 默认值不变（QT-42 ④） |
| `RiskManager.DetectRegime` | `pkg/risk/manager.go:299` | core | 样本 < `SlowMAPeriod` ⇒ `errors.DataQuality`（`:306-311`） | 同上 |
| `RiskManager.CheckStopLoss` | `pkg/risk/manager.go:331` | core | 空持仓 ⇒ `(nil, nil)`；空 `prices` ⇒ `InvalidInput`（`:336-341`）；ATR 用现价 2% 近似（`:345-355`）——**已知口径限制**，不是精确 ATR | 同上 |
| `RiskEngine.CheckOrder` | `pkg/risk/interfaces.go:69`；**零实现**：`StandardRiskEngine` 是 panic stub（`:93`），`RiskManager` 未实现它；零调用（F1） | core（port 留 core；本仓服务**不实现**它） | **本表冻结**：`err != nil` ⇒ 调用方必须按**拒绝**处理；禁止 `(Verdict{Allowed:true}, err)`；`ctx` 取消 / 超时同样拒绝。实现单必须用测试钉住这三条，且输入校验（空 `OrderID` / `Symbol`、`Qty <= 0`）一律拒绝 | 新增方法 = breaking（所有 `RiskEngine` 实现红）；`CheckOrder` 签名在本表冻结后改 = breaking + ADR |
| `Engine.SetRiskManager` / `WithRiskManager` | `pkg/backtest/engine.go:1843` / `pkg/backtest/options.go:51`，参数是**具体类型** `*risk.RiskManager` | core 内部，不属跨仓契约 | — | 改成接口注入是 core 内部 breaking（QT-42 实现单内做），不影响 A 组方法签名 |
| `TakeProfitRule` / `RuleBinding` | `pkg/risk/take_profit.go:70` / `:459` | core（今天只有 core 用；规则**参数**由快照下发，Go 接口不下发） | `Evaluate(pos, price) (TakeProfitAction, bool)`；`bool=false` = 不触发；规则构造错在 `NewTieredTakeProfit` 返回 error（`:250`） | `Name()` 是规则类型标识，**改名 = breaking**（快照里存这个字符串）；新增类型 = MINOR，但旧读者必须 **fail-closed 拒收未知类型**，不许忽略 |

### 9.3 B 组 · 值对象与 wire DTO

| 符号 | 今天（字段 / 取证） | 契约位 | 错误语义 | 版本策略 |
|---|---|---|---|---|
| `OrderIntent` | `pkg/risk/interfaces.go:29`：`OrderID`（调用方生成的幂等键）、`RunID`、`Symbol`、`Side`、`OrderType`、`Qty`、`Price`、`Ts`（回测 = 数据时间，实盘 = 墙钟）；`pkg/live/interfaces.go:34` 是别名 | **core-only**（F2）；X3b 只冻结 **wire JSON**（snake_case，字段名如上） | 字段缺失由 `CheckOrder` 判：`OrderID` / `Symbol` 空、`Qty <= 0` ⇒ 拒绝；不允许「缺省放行」 | 加字段 = MINOR，但**位置化字面量会红**（QT-19 ③）；改名 / 删字段 = breaking；JSON tag 改名 = wire breaking |
| `Verdict` | `pkg/risk/interfaces.go:46`：`Allowed bool` / `Reason string`；零值必须拒绝（`pkg/risk/interfaces_compliance_test.go:115` `TestVerdictFailClosed`） | 同上 | 零值 = 拒绝（**冻结**）；`Allowed=true` 时 `Reason` 可空 | 结构 **frozen**；加字段 = MINOR，且不得把零值变成放行 |
| `RuleSnapshot` | **本仓已实装 wire 形状**（X3b，`internal/rule/snapshot.go`）：`Snapshot{risk_rules_hash, rules[], created_at}`；`risk.rule_snapshots` DDL 已落 | **已落 `tellurion-contracts/risk` v0.9.0**（CT-03，2026-11-09；core 用 `Verify()` 重新 derive hash；本仓仍用内部同形类型，改 import 须另立单） | 解析失败 / hash 不匹配 ⇒ 拒绝开跑（不回落 latest）；消费方 core 走 `PolicyFromSnapshot` 的严格校验；本仓 `rule.ParseBundle` 双头 derive 校验保留为仓内边界 | 内容寻址：任一规则内容变 ⇒ 新 hash；**hash 算法变更 = 域标签 v2（全历史 hash 作废）**。样板 = `FactorDefinition.VersionHash()`（`pkg/domain/factor_def.go:151`：canonical JSON 的 SHA-256，加载时重新 derive 校验，见 `pkg/storage/factor_definition.go:94-97`） |
| `RuleEvent`（目标） | **本仓已实装 wire 形状**（X3c，`internal/event`）：`{run_id, order_id, event_seq, symbol?, verdict?, reason?, payload?, ts}`；`risk.risk_events` DDL 已落；未知字段保留在落库原文 `raw` | 目标 `tellurion-contracts/risk`（同 `RuleSnapshot`） | 去重键 `run_id + order_id + event_seq`；批量部分失败必须**逐条**报（207 `failed[{index, code, message}]`），不许全量 500 / 全量重发 | 加字段 = MINOR；未知字段**不得丢弃**（原文进 `raw` JSONB） |
| `BreakerCommand`（目标） | **本仓已实装 wire 形状**（X3d，`internal/breaker`）：`{breaker_id, action, scope, reason?, ts}`；动作冻结枚举 `halt` / `cancel_all`；`risk.circuit_orders` DDL 已落 | 同上 | 幂等键 `breaker_id`；同键同载荷 ⇒ `already_applied`；同键不同载荷 ⇒ **409 `idempotency_conflict`**（不许静默成功）。载荷身份 = action + scope + reason，`ts` 不参与 | 幂等键语义 frozen；新增动作枚举 = MINOR（旧执行方 fail-closed 拒收未知动作） |
| `risk_rules_hash`（目标值） | 定义在 `pkg/backtest/contracts/provenance.go:174`，无条件进 canonical（`:216`）；QT-63 已落表与写入路径；~~生产者今天写空串（F3）~~ **已落真值**（2026-10-25，QT-66 的 core 腿：run 提交时向本仓 `POST /api/risk/resolve` 取一次） | 已属 contracts（QT-03 冻结域） | 空串 = 未登记；**不得用空串冒充「无风控」**（今天空串只对应 `not_configured` = 该部署未接入 risk 服务） | SHA-256 hex（64 字符）；域标签变更 = breaking |

### 9.4 C 组 · 服务对外 HTTP 面（升格后）

> **鉴权（2026-10-25 已落，ADR-0005）**：按 core `QT-50 ④` / 裁-15 统一，机制用 kit 的
> `auth/httpadapter`（`Parse` + `kind==access` + 角色 any-of + 启动闸），本仓只留 policy 表
> （`internal/httpapi/policy.go`）。**全部端点** fail-closed：闸未装配 → `503 auth_unavailable`，
> 无 token / 过期 / refresh 当 access → `401 unauthenticated`，角色不足 → `403 forbidden`。
> 读 viewer、写 trader、规则发布 / 审批 admin；无 secret + 回环 = 开放，无 secret + 非回环 = **拒绝启动**。
> **服务间档 `service`（裁-17 + ADR-0006）**：`POST /api/risk/resolve` 与 `POST /api/risk/events`
> 额外接受 `service` 角色（core 代机器发起）；`GET /api/risk/audit` 与规则管理面**不开**。
> 角色 any-of 且 kit 不排序 ⇒ `service` 与 `trader` / `admin` **并列**写在同一条 `Roles` 里。
> **wire 契约落点**：core `docs/openapi.yaml`（QT-50 ③-③）。今天它只有四条**进程内** risk 端点（F4），**没有**下表 13 条；下表在升格前是目标草案，**不复制进 openapi**（`repo-inventory.md` §3 与 `tellurion-ui:AGENTS.md` §3 同条禁令）。落 openapi 属 QT-50 / 升格单。
> **错误码**：与 `docs/api-schema.md` §2 双向一一对应，本表不新增第四套词表。

| 端点 | 目标签名（请求 → 响应） | 错误语义 | 幂等 / 版本策略 |
|---|---|---|---|
| `POST /api/risk/rules` | `{rule_id, scope, type, params, description?}` → `201 {rule_id, revision, status:"draft", version_hash}` | `400 invalid_rule_type` / `400 invalid_params`（含 `governance_blacklist.as_of` 为未来）；`409 idempotency_conflict`（同 `rule_id` 不同内容） | `rule_id` 由调用方给，是幂等键：同键同内容重放 → `200` + 现有 revision，不新建。加字段 = MINOR |
| `PUT /api/risk/rules/{id}` | `{base_revision, params, description?}` → `200 {rule_id, revision, status:"draft", version_hash}` | `404 rule_not_found`；`409 revision_conflict`（`base_revision` 不是当前 head）；`409 rule_deprecated`；`400 invalid_params`（写路径同样过时钟判定） | 非幂等（每次产生新 revision）；`base_revision` 防丢更新。改参数语义 = MAJOR / ADR |
| `POST /api/risk/rules/{id}/approve` | `{revision}` → `200 {rule_id, revision, status:"active", version_hash}` | `404 rule_not_found`；`409 revision_not_draft`；`400 invalid_params`（`overnight_budget` 阈值集未校准 ⇒ 拒绝启用，错误文本点名阈值集与补法） | 同 revision 重复批准 → `200` + 同一 `version_hash`（幂等；已 active 的重放不再过启用闸门）；状态机之外无第二条路 |
| `GET /api/risk/rules?scope=&active=true` | → `200 {rules:[{rule_id, revision, status, version_hash}], count}` | `400 invalid_params` | 只读可重试；路径只增不删 |
| `GET /api/risk/audit?rule_id=` | → `200 {audit:[{seq, rule_id, revision, action, actor, detail?, at}], count}` | `400 invalid_params`（缺 rule_id） | 只读可重试；`actor` 取自 claims，open-access 记 `open-access`，永不为空。✅ 2026-10-25 |
| `GET /api/risk/snapshots/{hash}` | → `200 {risk_rules_hash, rules, created_at}` | `404 snapshot_not_found` | 强幂等：同一 hash 两次拉取**字节一致**；缓存按 hash、永不失效。✅ 已实装（X3b） |
| `POST /api/risk/resolve` | `{hash}` **或** `{ruleset:"latest"}`（二选一）→ `200 {risk_rules_hash, snapshot}` | `400 invalid_params`（两者同时给 / 都不给）；`404 no_approved_rules`；`404 snapshot_not_found`（**不回退 latest**） | 只读可重试；`latest` 只解析到**当前 approved**，不越过审批。✅ 已实装（X3b）。角色档另含 `service`（服务间，ADR-0006） |
| `GET /api/risk/snapshots/{hash}/bundle` | → `200`（canonical snapshot JSON） | `404 snapshot_not_found`；内容重算 hash ≠ 路径 hash ⇒ `500` + 告警（缓存串号） | 强幂等；原地改内容是**绝对禁止项**（内容变 ⇒ 必然是新 hash）。✅ 已实装（X3b；`rule.ParseBundle` 双头 derive 校验） |
| `POST /api/risk/events` | `{events:[RuleEvent...]}` → `200 {accepted, duplicates}` 或 `207 {accepted, duplicates, failed:[{index, code, message}], code:"partial_failure"}` | `400 invalid_params`（整批不可解析 / 空数组）；`207 partial_failure`（逐条） | 去重键 `run_id + order_id + event_seq`；重试只重发 `failed`。加字段 = MINOR。✅ 已实装（X3c）。角色档另含 `service`（服务间，ADR-0006） |
| `POST /api/risk/breakers` | `{breaker_id, action, scope, reason, ts}` → `200 {breaker_id, status:"applied"\|"already_applied"}` | `400 invalid_params`（未知 action / scope）；`409 idempotency_conflict`（同键不同载荷） | 幂等键 `breaker_id`；载荷身份 = action + scope + reason（`ts` 不参与）；同键同载荷 → `already_applied`。✅ 已实装（X3d） |
| `GET /api/risk/monitor/exposure` | `?from=&to=&group_by=symbol\|account\|strategy&run_id=&symbol=&verdict=` → `200 {window, group_by, source, configured, events, unpriced_events, unsigned_events, totals, groups[]}` | `400 invalid_params`（窗口非法 / 超 7 天 / >5000 事件 / group_by 非法）；`401/403`（鉴权）；`503 auth_unavailable` | 只读；只读 `risk_events`；`verdict=alert` 不参与；缺字段计 `unpriced_events`，不补零。`configured`=部署声明（G4，false ⇒ 空集=未接入）。✅ 2026-10-24 / G4 2026-11-07（ADR-0004） |
| `GET /api/risk/monitor/alerts` | `?from=&to=&severity=&rule=&run_id=&symbol=&limit=` → `200 {window, source, configured, alerts[], count, truncated, invalid_events}` | `400 invalid_params`；`401/403`；`503` | 只读；`verdict=alert` 的 payload 投影；非法投影计 `invalid_events`；按 ts 倒序。`configured` 语义同 exposure（G4）。✅ 2026-10-24 |
| `POST /api/risk/monitor/evaluate` | `{from?,to?,run_id?,rule?,symbol?,min_severity?,limit?}` → `200 {evaluated_at, window, source, detection:"outside_process", configured, criteria, alerts[], summary, invalid_events}` | `400 invalid_params`（严格解码 / 严重度非法 / 截断）；`401/403`；`503` | 只读、不运行检测器、不写库；`min_severity` 缺省 `info`；汇总截断即 400。`configured` 语义同 exposure（G4）。✅ 2026-10-24 |

### 9.5 D 组 · 写入口径（事件 / 熔断 / 审计 / 留痕）

| 写入点 | 今天 | 目标口径 | 幂等 / 失败语义 |
|---|---|---|---|
| `risk.rule_snapshots` | 🔶 已实装（X3b）：Memory / PG Store 读写 + DDL 已落（启动时执行）；写入 / 读取 / ParseBundle 三处重新 derive hash 校验 | 内容寻址、不可变；写入时以重新 derive 的 hash 为准（样板 `pkg/storage/factor_definition.go:94-97`：库里存的 hash 与 derive 值不符即拒） | 同 hash 重复写入 = no-op；同 hash 不同内容 = **fail-loud**（不许 `ON CONFLICT DO NOTHING` 吞掉） |
| `risk.risk_events` | 🔶 已实装（X3c）：`internal/event` + Memory/PG 写入 + DDL 已落（启动时执行）；读侧已实装（2026-10-24）：`event.Reader` 供 monitor/* 聚合 | 唯一 owner = 本仓；去重键 `(run_id, order_id, event_seq)`；`raw` 保留事件原文；监控按 `event_ts` 窗口只读 | 事件回传允许延迟、**不允许丢**；整批原子写入；部分失败 → `207` + 逐条明细 |
| `risk.circuit_orders` | 🔶 已实装（X3d）：`internal/breaker` + Memory/PG 写入 + DDL 已落 | `breaker_id` UNIQUE；记录下发与执行状态（今天只写 `applied`） | 同键同载荷 → `already_applied`；同键不同载荷 → `409` |
| `risk.blacklist_entries` | ✅ 已实装（2026-12-01，V-31.P2/P6）：`internal/rule/blacklist_review.go` + Memory/PG 写入 + DDL 已落 | 名单真相：`symbol` 主键、公告时间与 `[effective_from, expires_at)` 生效窗口；`removed` 只能由复核产生 | ingest 不得复活已移除条目（`409 blacklist_review_conflict`）；入库 ≠ 生效 |
| `risk.blacklist_reviews` | ✅ 已实装（2026-12-01，V-31.P6）：同上 | 复核留痕 append-only；`removal` 必须带 `approval_seq` 指向已批准申诉 | 无审批移除 / 自批 / 重复消费审批 → `409 blacklist_review_conflict` |
| `risk.audit_logs` | 待建（**新表**） | 规则 / 审批 / 熔断的人操作留痕 | **不迁、不复用** core 的 `audit_logs`：后者是 ADR-017 鉴权访问审计（`pkg/storage/postgres.go:335` DDL、`pkg/auth/auth.go:492` `RecordAudit` 写入），语义不同（`docs/db-schema.md` §1 注） |
| `quant.run_provenance.risk_rules_hash` | 表与写入路径已落（QT-63）；~~生产者写空串（F3）~~ 已由 QT-66 换成真值（2026-10-25，core 腿） | X3b 把空串换成真值 ✅；只存「输入身份」，不存 status | 同一 `run_id` 写不同 hash ⇒ fail-loud（QT-63 ④-⑦） |

### 9.6 E 组 · 版本策略汇总（QT-19 口径）

- **frozen（改 = breaking + ADR）**：`RiskEngine` 四方法签名；`OrderIntent` / `Verdict` 的 wire 字段名与类型；`Verdict` 零值 = 拒绝；`risk_rules_hash` 的算法与域标签。
- **stable（改 = MINOR + CHANGELOG；语义变更 = MAJOR / ADR）**：既有端点路径与错误码；`RuleSnapshot` / `RuleEvent` / `BreakerCommand` 的字段集（加字段 MINOR，改名 / 删字段 breaking）；监控三端点的响应字段与 `payload` 投影字段（加字段 MINOR）。
- **evolving（⛔ 冻结前不实现）**：熔断指令的**执行方**与 ACK（升格 ADR）；监控的外部推送通道（webhook / 消息平台）与按节流策略的报送。
- **规则类型枚举**：新增类型 = MINOR，但**旧读者必须 fail-closed 拒收未知类型**；改既有类型的语义 = breaking（历史 `risk_rules_hash` 的可比性失效）。v2 两族 `governance_blacklist` / `overnight_budget` 自 contracts `v0.11.0` 起可选（ADR-046 D1），解析与校验在 `internal/rule/{blacklist,overnight}.go`，判据见 `TestBlacklistEntry` / `TestOvernightBudgetParams`。
- **快照格式**：新格式必须保留旧格式读取器（否则历史回测不可复现，`docs/api-schema.md` §4）。
- **路径**：只增不删；废弃走 `Deprecated` 头 + 一个 MINOR 周期。

### 9.7 待裁（R 组）与移交

| # | 事项 | 当前状态 | 建议 / 影响 |
|---|---|---|---|
| R1 | `/api/risk/*` 前缀所有权（F4） | core 已有四条进程内端点；本仓目标面同前缀 | 建议：本仓只拥有 `rules` / `snapshots` / `resolve` / `events` / `breakers` / `audit` / `monitor` / `blacklist`；core 四条**永不迁入**；网关按最长前缀转发。拍板时机 = 升格 ADR |
| R2 | 事件写入路径：服务侧异步收集 vs 内核回调 | `docs/db-schema.md` §5 未定稿 | 影响 C 组 `POST /events` 的重试与 `207` 语义；X3c 开工前拍 |
| R3 | compliance / alert 归属（U7） | **已裁（2026-10-24）**：检测器留 core，通道编排与报送归本仓 | 形状已冻结为只读 `risk_events` 聚合/报表（ADR-0004）；生产侧接线（core `alertLoop` → `POST /events`）**已落（2026-10-25）**，外部推送通道、生产侧重发 / outbox（现在满则丢弃、5xx 不重发）仍待 |
| R4 | 鉴权角色矩阵 | **已裁（2026-10-25）**：读 viewer / 写 trader / 规则发布与审批 admin；机制在 kit `auth/httpadapter`，策略表在本仓 `internal/httpapi/policy.go`（ADR-0005）。**补裁（裁-17）**：服务间角色 `service` 只开 `resolve` / `events` 两条，`audit` 与管理面不开（ADR-0006） | 全端点 fail-closed；无 secret + 非回环拒绝启动；`service` 与真人角色并列写在同一条 `Roles`（any-of 且 kit 不排序） |
| R5 | `CheckOrder` 的输入校验细表 | 零实现（F1） | 本表冻结错误语义与总判据；逐字段校验清单在实现单里用测试钉住，不在此处预写 |

## 10. v2.0 目标增量（目标，非现状）

> 本节只记**本仓在 v2.0 中会多做什么**，是目标而非现状；现行行为以上文与三份契约为准。v2.0 的唯一目标真相在 `tellurion-docs:docs/design/v2-0-target-architecture.md`，本仓不复制其正文；施工只认 `tellurion:docs/TASKS.md` 的工单，所需 ADR 未 `Accepted` 前不得当成已批准，未触发不建设。（2026-11-30 首增；2026-12-01 下推补齐「位置 / 契约边界 / 依赖方向 / 验收指向」四要素）

- **位置（v2 目标）**：风控规则的**真相源**（规则怎么定义、版本怎么管、跨策略敞口怎么看），不是「每笔订单放不放行」——逐笔同步裁决仍在 core 进程内。v2.0 里本仓承担 6 组 `V-`（V-31 / V-32 / V-33 / V-34 / V-35 / V-38）的 11 个 `I-` 点，全部是规则侧：黑名单复核、隔夜预算、换手预算、冷静期参数、失败 regime 的阈值登记与审计。
- **本仓增量**：仅当 V2 触发时扩展选包保持 / 防抖、切换预算与防守回退的规则真相。
- **对外契约边界**：唯一跨仓 import 是 `contracts/risk`（快照 DTO 与四个哨兵）；`RuleEvent` / `BreakerCommand` 仍只有本仓一个 Go 使用方，按 ADR-0001 ① 留本仓。v2 目标**不新增**第四类规则、不改快照形状（新增字段走 contracts 版本化，本仓只升 pin 消费），也不把裁决入口搬进本仓。
- **依赖方向**：上游 `contracts/risk` + `kit` + `pgx`（仅进程入口注册驱动）；被 core 经 HTTP 粗粒度拉策略、异步回事件。v2 不改变——「规则在本仓、裁决在 core」这条边界正是 `E-V36-4` 守卫要钉的东西。
- **验收判据指向**：6 组 `V-` / 11 个 `I-` 点 / 11 条 `E-`，逐条见 §10.1。核心判据大多落在 core（黑名单闸门、冷静期对拍、隔夜降级都在 `pkg/risk`），本仓只登记规则参数与审计面。
- **门禁关联**：P2b（challenger 旁路与回退）。
- **不变边界**：逐笔同步裁决仍留 core 进程内 `risk.RiskEngine.CheckOrder`；本仓不做裁决 / 下单 / 资金。（2026-11-30 订正类型名；接线**已裁定**（ODR-075 D1），core 侧尚未实现，施工见 `tellurion:docs/TASKS.md` → `CORE-V2-P1A-CHECKORDER-ZERO-BROKER`。）

### 10.1 本仓承担的 `V-` 与验收判据指向（指针，2026-12-01 下推）

> 只列 **ID 与落点**，不复述判据正文：判据原文 / 失败条件 / 命令以 `tellurion-docs:docs/design/v2-0-implementation-design.md` §3 为准，落地状态以 `tellurion-docs:docs/design/v2-0-landing-rate.md` 为准。`E-` 取自该点 `验收` 列与 §3 矩阵 `绑定 I-` 列的并集。

| V | 本仓 `I-` 点 | 验收 `E-` |
|---|---|---|
| V-31 | I-V31.P2、P3、P6 | E-V31-1、E-V31-4 |
| V-32 | I-V32.P2、P6 | E-V32-1、E-V32-4 |
| V-33 | I-V33.P2、P6 | E-V33-4、E-V33-5 |
| V-34 | I-V34.P6 | E-V34-3 |
| V-35 | I-V35.P6 | E-V35-3 |
| V-38 | I-V38.P2、P6 | E-V38-1、E-V38-2、E-V38-3 |

---
status: active
last-verified: 2026-12-01
verified-by: 2026-12-01 `contracts v0.13.0` 对齐（§1.1 增 `parameter_bounds` 第三族：三阈值缺键/null = 未登记、显式 0 拒收，键集与域委托 contracts 唯一裁定；名单内容 hash 改委托 contracts `BlacklistList.Hash()`）；此前 2026-12-01 V-31 复核面落地（`RISK-V2-W2-BLACKLIST-REVIEW`）：新增 4 条黑名单复核端点 + 3 个错误码（`blacklist_entry_not_found` / `blacklist_review_not_found` / `blacklist_review_conflict`）；此前 2026-11-11 文档对齐审计 —— `SVC-CORE-RISK-RETIRE`（2026-11-09）与 `SVC-RISK-G2/G3/G4`（2026-11-10）收口后校准：探针腿已真跑、core 消费走 `contracts/risk` + `risk.PolicyFromSnapshot`（不经 `ParseBundle`）、`risk_manager.*` 已删；此前 G1 施工（`/healthz` `/readyz`、限流、错误码闭合表）+ G4 施工（`configured` 判别位、失败语义五类）
---

# API Schema — tellurion-risk

> **实现状态（2026-10-25，2026-11-07 补 G1，2026-11-10 收口 G2/G3/G4，2026-12-01 增 V-31 复核面）**：**规则管理 4 端点 + 快照 3 端点 + 审计读 1 端点 + 事件回传 1 端点 +
> 熔断 1 端点 + 监控 3 端点 + 黑名单复核 4 端点已落地，且全部过鉴权闸**；**公开探针 `/healthz` / `/readyz` 与按身份限流已落（G1，2026-11-07）**
> （`POST /rules`、`PUT /rules/{id}`、`POST /rules/{id}/approve`、`GET /rules`、`POST /resolve`、
> `GET /snapshots/{hash}`、`GET /snapshots/{hash}/bundle`、`GET /audit`、`POST /events`、`POST /breakers`、
> `GET /monitor/exposure`、`GET /monitor/alerts`、`POST /monitor/evaluate`、
> `POST /blacklist/{symbol}/appeals`、`POST /blacklist/{symbol}/appeals/{seq}/approve`、
> `POST /blacklist/{symbol}/removals`、`GET /blacklist/{symbol}/reviews`）。
> 实现在 `internal/rule`（快照内容寻址 + `ParseBundle` 进程内边界）、`internal/event`（事件校验 + 去重键 +
> **监控聚合读**）、`internal/breaker`（熔断指令 + 幂等键），传输在 `internal/httpapi`
> （标准库 `net/http`，不是 gin），持久化有 Memory 与 PG（`internal/pgstore`，启动时执行幂等 DDL；
> 事务边界见 ADR-0003）。
> **G4（2026-11-07）**：监控三端点的响应**新增 `configured` 判别位**（MINOR，加可选字段），
> 用来区分「空集 = 未接入」与「空集 = 没触发」（§1「监控三端点」末）；失败语义五类与
> core→risk 超时/重试口径见 §2/§3；运维步骤见 [`runbook.md`](runbook.md)。
> **鉴权（2026-10-25，裁-15 + ADR-0005）**：机制在 kit `auth/httpadapter`（Bearer → `Parse` →
> `kind=access` → 角色 any-of），策略表在本仓 `internal/httpapi/policy.go`；**所有端点**都过闸，
> 未装配 `Authorizer` → **503 `auth_unavailable`**（拒绝而非放行）。读端点 viewer、写端点 trader、
> 规则发布 / 审批 admin。**鉴权三态（2026-11-12，六仓统一口径）**：有 `JWT_SECRET` = 第 1 态（全闸）；
> 无 secret + 回环 + 无显式声明 = 第 2 态（进程能起，**写端点一律 503 `auth_unavailable`**，读端点公开）；
> 无 secret + 显式 `AUTH_INSECURE_EXPOSURE=loopback-published` = 第 3 态（写面开放 + 启动 WARN 点名）；
> 无 secret + 非回环 + 无声明 = **拒绝启动**。「没配 secret」不等于「已通过」。
> 审计 `actor` 从 claims 填（open-access 记 `open-access`），不再有空串。
> **服务间档 `service`（2026-10-25，裁-17 + ADR-0006）**：`service` 是**服务间**角色（core 代机器调用），
> 与人角色正交、不是「比 admin 低一档」；只开 `POST /api/risk/resolve` 与 `POST /api/risk/events`
> 两条端点，`GET /api/risk/audit` 与规则管理面**不开**。角色 any-of 且 kit 不做排序 ⇒ `service`
> 与 `trader` / `admin` **并列**写在同一条 `Roles` 里。
> **监控三端点的检测器不搬出 core**：它们只读 `risk.risk_events` 做聚合与报表，`evaluate` **不运行检测器**
> （ADR-0004）。
> **未落地**：外部推送通道；`POST /events` **不写审计行**（`risk.audit_logs` 的 `action` 枚举只允许规则动作），但事件自身的调用方身份已落 `risk.risk_events.actor`（QT-80，2026-11-07）。
> **已落（2026-10-25 订正，原先这两条记在「未落地」里）**：
> ① **告警生产侧接线**：core 的 `core:pkg/alert`（6 个检测器 + 经 `AlertManager.Fire` 进来的对账 / 双跑差异）
> 已按 `POST /api/risk/events` 回传 `verdict:"alert"` 的事件，落点在 `core:cmd/analysis/wiring/risk_events.go`
> （装配开关 `risk_service.events_enabled`，**默认关**）。`monitor/alerts` / `evaluate` 因此不再是结构性空集：
> 开关打开的部署里有数据，关着的部署里空集是**设定**而非缺陷。
> ② **core 侧消费接线（F3）**：QT-66 已落 —— core 每次 run 提交时调 `POST /api/risk/resolve`，把
> `risk_rules_hash` 写进 `quant.run_provenance`；该列不再恒空串（空串只剩「本部署未接入」一种合法含义，
> 记 `not_configured`）。**限额装配侧也已接（2026-11-09，`SVC-CORE-RISK-RETIRE`）**：core 走 `resolve` 内联
> `snapshot` → `contracts/risk.Verify()` + `risk.PolicyFromSnapshot`（**不经**本仓 `ParseBundle`；`risk_manager.*` 已删）。
> QT-42 施工记录已归档（`docs/archive/tasks-archive-2026-11.md`），剩余 3 项见 `docs/TASKS.md`。
>
> 本文件是**目标契约 + 现状**：已实现的行以代码为准，未实现的行是欠账，不允许把欠账当现状描述。

> **契约地位**：HTTP，但**只有粗粒度操作走 HTTP**（run 前解析、事件回传、熔断、监控）。热路径的 `CheckOrder` 是进程内 port。
> 本文件是**本仓对外接口的唯一真相源**。代码与它不一致时，先判断谁错：契约错 → 改本文 + 立 ADR；实现错 → 改代码。
> 跨仓消费方（core / agent / ui / 其他服务）按本文件编码，**不读本仓实现**。
> **请求 / 响应形状**：本文只冻结**路径、错误码、幂等与兼容**；逐端点的目标签名、DTO 字段与版本策略见 `ARCHITECTURE.md` §9（M8 接口对表），两处必须同步改，不复制形状。

## 1. 接口面

### 服务探针与请求治理（G1）—— ✅ 已实现（2026-11-07；真实 PG / compose 腿 2026-11-10 真跑）

| 方法 | 路径 | 用途 | 鉴权 |
|---|---|---|---|
| GET | `/healthz` | 进程存活（不读库、不看鉴权配置） | 无（公开） |
| GET | `/readyz` | 就绪：PG 可连 + `rule.Migrations()` 已执行（不注入检查 = 内存档，标注 `store:"memory"`） | 无（公开） |

> **探针不鉴权、不限流**：否则「鉴权配置坏了」会被读成「进程死了」，或反向把探针限流读成未登录
> （core 侧 AUD-57 的同型坑）。

**限流**：按调用方身份（`username` → `subject` → `open-access` 共用一桶）令牌桶，默认 **50 rps / 突发 200**，
不引新依赖。超限 = `429` + `code:"rate_limited"` + `Retry-After`；**鉴权失败先于限流**，因此 `401` / `403`
永远不会被 429 顶替。

**错误码闭合表**（`internal/httpapi/api.go` 的 `classify` 是唯一实现，`TestClassifyMatchesDocumentedTable` 抽 3 条对拍）：

| code | HTTP | 领域哨兵 |
|---|---|---|
| `rule_not_found` | 404 | `rule.ErrRuleNotFound` |
| `revision_not_found` | 404 | `rule.ErrRevisionNotFound` |
| `revision_conflict` | 409 | `rule.ErrRevisionConflict` |
| `revision_not_draft` | 409 | `rule.ErrRevisionNotDraft` |
| `idempotency_conflict` | 409 | `rule.ErrIdempotencyConflict` / `breaker.ErrIdempotencyConflict` |
| `invalid_rule_type` | 400 | `rule.ErrInvalidRuleType` |
| `invalid_params` | 400 | `rule.ErrInvalidScope` / `rule.ErrInvalidParams` / breaker 三个入参哨兵 |
| `snapshot_not_found` | 404 | `rule.ErrSnapshotNotFound` |
| `no_approved_rules` | 404 | `rule.ErrNoApprovedRules` |
| `internal` | 500 | `rule.ErrSnapshotMismatch` 及其余未识别错误（内容寻址被破坏是服务端事故，细节不外吐） |
| `unauthenticated` / `forbidden` | 401 / 403 | 鉴权闸（非领域错误） |
| `auth_unavailable` | 503 | 未装配 `Authorizer`；或无 secret 且未显式声明开放（第 2 态）——**写端点**一律此码，读端点不受影响（fail-closed） |
| `rate_limited` | 429 | 限流（非领域错误） |
| `blacklist_entry_not_found` | 404 | `rule.ErrBlacklistEntryNotFound` |
| `blacklist_review_not_found` | 404 | `rule.ErrBlacklistReviewNotFound` |
| `blacklist_review_conflict` | 409 | `rule.ErrBlacklistReviewConflict` |

**幂等语义（写死，各有用例）**：
- `POST /rules`：同 `rule_id` + 同内容 ⇒ **200** 返回既有 head（`created=false`）；同 `rule_id` 不同内容 ⇒ **409 `idempotency_conflict`**。
- `POST /breakers`：同 `breaker_id` + 同载荷（action + scope + reason）⇒ **200** `applied:false`；同键不同载荷 ⇒ **409 `idempotency_conflict`**。
- `POST /events`：按 `(run_id, order_id, event_seq)` 去重，重复行计入响应的 `duplicates`，整批仍 **200**（部分成功语义）——**不**用 409，因为重放整批是正常重试路径。

**分页（统一策略：整段返回 + 声明上界，本轮不引 cursor）**：四条读面 —— `GET /rules`、`GET /audit`、
`GET /monitor/exposure`、`GET /monitor/alerts` —— **都整段返回**并在响应里带 `count`（monitor 另有窗口参数）。
上界声明：`rules` 为自托管量级全量（>1000 条请用 `scope` / `active` 收窄）；`audit` 必须按 `rule_id` 定向；
`monitor/*` 必须给时间窗。将来引入 cursor 必须四端点**同批**改并升 MINOR。

**版本策略**：`/api/risk` 即 v1（路径不写 `/v1`）。**MINOR**（加可选字段 / 加端点）= 不改路径、旧客户端不感知；
**MAJOR**（删字段、改语义、改错误码含义）= 新路径段 `/api/risk/v2` + 双写窗口，**禁止同路径改语义**。

### 规则管理（写侧，人 / 审批）—— ✅ 已实现（2026-10-23）

| 方法 | 路径 | 用途 | 现状 |
|---|---|---|---|
| POST | `/api/risk/rules` | 建规则（draft）→ 201；同内容重放 → 200 | ✅ |
| PUT | `/api/risk/rules/{id}` | 改规则 → 生成新 revision（draft） | ✅ |
| POST | `/api/risk/rules/{id}/approve` | 审批激活（draft → approved → active） | ✅ |
| GET | `/api/risk/rules?scope=&active=true` | 查询（列表项 = head revision 摘要） | ✅ |

#### 1.1 `params` 输入口径（规则参数字典，2026-10-26 QT-74）

> 与 [`db-schema.md`](db-schema.md) §7 **同一张表、同名同序**：那边是数据形状，这边是对外输入口径。
> 代码唯一实现是 `internal/rule/params.go` 的 `paramsByType`，`TestParamsDictionary_IsPinned` 逐项钉住。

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

- **写侧严格**：`POST /rules` / `PUT /rules/{id}` 的 `params` 按 `type` 校验——未知键、缺必填、
  类型不符（int 给小数）、`NaN` / `Inf`、越出取值域、`fast_ma_period >= slow_ma_period`、
  `min_position_weight > max_position_weight` 一律 `400 invalid_params`，**不落库、不推进 head**。
- **读侧只拒未知键**：`rule.ParseBundle` 拒绝词典外的键名（fail-closed），但**不**重校必填与取值域
  ——历史快照按当年词典写入，重校会让钉住的历史 `risk_rules_hash` 不可读（`db-schema.md` §7.2）。
- **单位**：权重一律**小数**（`0.10` = 10%）；`pct` / 百分数形态被拒。这是本项目算错过钱的那一列。

**v2 可选规则族（`governance_blacklist` / `overnight_budget`）**（ADR-046 D1/D2/D4；与 `db-schema.md` §7.5 同名同序，除 `conservative_default` 外全部必填）：

| `type` | 字段 | 类型 | 单位 / 口径 | 取值域 | 必填 |
|---|---|---|---|---|---|
| `governance_blacklist` | `list_id` | string | 名单标识（人工可读，不是 hash） | 非空白 | ✅ |
| | `list_version_hash` | string | 名单内容 sha256（hex，64 位小写） | `^[0-9a-f]{64}$` | ✅ |
| | `as_of` | string | 名单快照时点（RFC3339） | RFC3339，且**不得为未来** | ✅ |
| | `source_policy` | string | 源失败策略（ADR-046 D4：仅 fail_closed） | 枚举 `{fail_closed}` | ✅ |
| `overnight_budget` | `threshold_set_version` | string | 阈值集版本（校准登记键） | 非空白 | ✅ |
| | `exposure_cap_multiplier` | float | 触发后仓位上限乘数（0.5 = 腰斩） | `(0, 1]` | ✅ |
| | `leverage_cap` | float | 触发后总杠杆上限（倍数；上界归 `parameter_bounds`） | `> 0` | ✅ |
| | `conservative_default` | string | 缺数据降级姿态（缺省 `halt`） | 枚举 `{degrade, halt}` | ❌ |

- 两族是**可选**规则：至多一条/类/scope；旧四类的「各恰好一条」不受影响（`ValidateScope` 语义不变）。
- 未知键 / 缺内容寻址字段 / 格式不符 → `400 invalid_params`（`params.go` 词典，写入路径已生效）。
- `as_of` 为未来的判定在 `ParseGovernanceListParams(raw, now)`（时钟显式传入，词典保持纯判定）：
  **写路径已接线**（`create` / `update` 都过 `Service` 的时钟判定，`now` 取 `Service.Now`，与审计时间同源）——
  未来 `as_of` → `400 invalid_params`，0 行落库、既有行之 `head_revision` / 审计不动。
  反证见 `TestCreate_RejectsFutureAsOfOnWritePath`（摘掉接线必红）。
- `overnight_budget` 的阈值集未校准时**拒绝启用**：`approve` 路径已接 `ValidateForActivation`
  （只拦「即将激活」的 draft/approved 两态；已 active 的重放保持幂等）→ `400 invalid_params`，
  错误文本点名 `threshold_set_version`、当前校准白名单（今天为**空集**）、该版本负责的三个阈值与补法，
  被拒时定义 / revision / 审计均不变。校准证据见 `reports/v2/E-V32-1/thresholds.md`。
- `list_version_hash` 的**内容编码只有一份**（`contracts v0.13.0` 的 `risk.BlacklistList.Hash()`）：
  本仓写入/校验走 `BlacklistService.ListVersion` / `VerifyListVersion`，不再只做 64 位小写格式检查 —
  格式对、内容对不上（`ErrBlacklistHashMismatch`）同样是坏数据。
  取数口径（2026-12-01，`I-V31.P3`）：两方法按 `list_id` 取**该名单**条目再派生 hash（`list_id` 不参与 hash，
  但决定哪些条目算这份名单）；`list_id` 缺失/全空白 → `400 invalid_params`（不设「空串 → default」的隐式兜底）。
  名单条目表主键为 `(list_id, symbol)`：同一 symbol 可以同时属于多份名单，互不覆盖。
- **落库（2026-12-01）**：本节两族**已可落** `risk.rule_*` 表（`type CHECK` 已纳入这两个取值；
  库侧不缺列，params 全在 JSONB）；判据与「能存 ≠ 能启用」的证据见 `db-schema.md` §7.5 与
  `internal/pgstore/families_pg_test.go`。

**v2 第三族 `parameter_bounds`（硬边界 + 熔断阈值，`contracts v0.13.0` 起可解析）**：

| `type` | 字段 | 类型 | 单位 / 口径 | 取值域 | 必填 |
|---|---|---|---|---|---|
| `parameter_bounds` | `max_position_weight` | float | 单票权重上限（组合净值小数占比） | `(0, 1]` | ✅ |
| | `max_leverage` | float | 组合杠杆上限（1 = 不允许杠杆） | `>= 1` | ✅ |
| | `stop_loss_min` / `stop_loss_max` | float | 止损比例允许区间 | `[0, 1)`，且 `min <= max` | ✅ |
| | `industry_exposure_cap` | float | 单行业暴露上限 | `(0, 1]` | ✅ |
| | `style_exposure_cap` | float | 单风格暴露上限 | `(0, 1]` | ✅ |
| | `daily_turnover_cap` | float | 日换手上限（相对组合净值） | `> 0` | ✅ |
| | `bounds_version` | string | 边界版本号（改边界必须换版本，不得原地改） | 非空白 | ✅ |
| | `max_drawdown_limit` | float | 最大回撤熔断阈值 | `(0, 1]` | ❌ |
| | `daily_loss_limit` | float | 单日亏损熔断阈值 | `(0, 1]` | ❌ |
| | `consecutive_loss_limit` | int | 连续亏损笔数阈值 | `>= 1` | ❌ |
| | `participation_cap` | float | 单笔参与率上限（占**当日成交量**的比例，流动性门 I-V34 的上限来源） | `(0, 1]` | ❌ |

- 本族**不进** `paramsByType`：键集 / 必填 / 取值域由 `contracts/risk.ParseParameterBounds`
  唯一裁定（strict 解码，未知键 fail-closed），本仓不抄第二份——两份域差一点就会变成
  「risk 认为合法、core 认为越界」。
- 三个熔断阈值是**可选**字段（I-V36.P2 / ADR-046 D5）：缺键 / `null` ⇒ **未登记**
  （nil，`MissingCircuitThresholds()` 可判定）；契约与消费路径都**不补默认值**，
  显式 `0` 一律拒收（比例阈值写 0 = 一有亏损就熔断，与「停用」语义相反）。
- `participation_cap` 是流动性门的上限登记（I-V34.P6，2026-12-01）：缺键 / `null` ⇒
  **未登记**（`LiquidityParamsOf` 的 `ParticipationCap` 为 nil、`Missing` 点名），门**不在
  适用集**、不 503，也**不许**读成 0 或「参与率无限」；显式 `0` / 负 / NaN / Inf / `>1`
  在写侧（装配期）一律 `400 invalid_params`。治理面的机器可读登记表是
  `rule.LiquidityParamSpecs()`，与契约的域由 `TestLiquidityParams` 逐边界对拍。
- **落库（2026-12-01）**：本族已可落 `risk.rule_defs` / `risk.rule_revisions`（`type CHECK` 已纳入该取值，
  迁移可重放、旧四类行不受影响）；`POST /rules` 写入后读回的 params 里显式 `null` 仍在，四态判定在真库上验过，
  判据见 `db-schema.md` §7.5。

### 审计读（viewer）—— ✅ 已实现（2026-10-25）

| 方法 | 路径 | 用途 | 现状 |
|---|---|---|---|
| GET | `/api/risk/audit?rule_id={id}` | 查某条规则的写操作审计（create / update / approve / deprecate） | ✅ |

> 响应 `{"audit":[{"seq","rule_id","revision","action","actor","detail?","at"}],"count":N}`；
> `rule_id` 必填（缺失 → `400 invalid_params`），空结果编码为 `[]`。
> `actor` 来自鉴权 claims（`username`，缺失退 `subject`）；显式 open-access 记 `open-access`，**永不空串**。
> 审计是**人操作留痕**，与 core 的鉴权访问审计（ADR-017）不是同一张表。

### 运行接入（读侧，内核 / 实盘）—— 快照三端点 ✅ 已实现（2026-10-23，X3b）

| 方法 | 路径 | 用途 | 现状 |
|---|---|---|---|
| POST | `/api/risk/resolve` | 规则集引用（锁定 hash 或 latest，二选一）→ 快照元数据 `{risk_rules_hash, snapshot}` | ✅ |
| GET | `/api/risk/snapshots/{hash}` | 取规则快照（同一 hash 两次拉取**字节一致**；按 hash 缓存永不失效） | ✅ |
| GET | `/api/risk/snapshots/{hash}/bundle` | 拉规则包（run 前 1 次；body = canonical snapshot JSON；消费方自行 derive 校验。今天 core 用 `resolve` 内联 `snapshot`，**本端点零消费方**） | ✅ |
| POST | `/api/risk/events` | 回传裁决事件（异步批量，**非热路径**） | ✅ X3c（2026-10-24） |
| POST | `/api/risk/breakers` | 下发熔断指令（幂等键） | ✅ X3d（2026-10-24） |

> **服务间调用（2026-10-25，裁-17 + ADR-0006）**：`POST /api/risk/resolve` 与 `POST /api/risk/events`
> 这两条是 **core 代机器发起**的链路，策略表对它们额外开 `service` 角色（与 `trader` / `admin` 并列）。
> 其余端点（含 `GET /api/risk/audit`、`POST /api/risk/breakers`、`monitor/*`、`blacklist/*`、规则管理面）**不开** `service`：
> 审计、审批与黑名单复核是人负责的动作，机器凭证不代劳。新增档位**不放松**既有语义——`viewer` 调 `resolve` 仍 403。
> 守卫：`TestPolicy_ServiceRoleScope` / `TestPolicy_ServiceRoleDeclaredExactlyTwice` /
> `TestPolicy_ServiceRoleCoexistsWithHumanRoles`（`internal/httpapi/policy_test.go`）。

### 监控（聚合层）—— ✅ 已实现（2026-10-24，只读 `risk.risk_events`）

| 方法 | 路径 | 用途 | 现状 |
|---|---|---|---|
| GET | `/api/risk/monitor/exposure` | 跨策略 / 账户 / 标的敞口（按事件 payload 聚合） | ✅，需鉴权闸 |
| GET | `/api/risk/monitor/alerts` | 告警列表（`verdict=alert` 的事件投影） | ✅，需鉴权闸 |
| POST | `/api/risk/monitor/evaluate` | 按口径对已回传告警做一次报表评估（**不运行检测器**） | ✅，需鉴权闸 |

### 治理黑名单复核（V-31.P6）—— ✅ 已实现（2026-12-01）

| 方法 | 路径 | 用途 | 角色 |
|---|---|---|---|
| POST | `/api/risk/blacklist/{symbol}/appeals` | 提交申诉（**理由必填**；同一标的只允许一条待决申诉） | trader / admin |
| POST | `/api/risk/blacklist/{symbol}/appeals/{seq}/approve` | 审批申诉（**四眼**：审批人不得是申诉人） | admin |
| POST | `/api/risk/blacklist/{symbol}/removals` | 移除名单条目（**理由必填 + `approval_seq` 指向已批准申诉**） | admin |
| GET | `/api/risk/blacklist/{symbol}/reviews` | 复核历史（append-only，按 `seq` 升序；空集编码 `[]`） | viewer / trader / admin |

> 请求 / 响应形状（严格 JSON，未知字段拒收）：
> - 申诉 `{"reason"}` → `201 {seq, symbol, kind:"appeal", status:"pending", reason, actor, at}`；
> - 审批 `{}` → `200 {…, status:"approved", decided_by, decided_at}`；
> - 移除 `{"reason","approval_seq"}` → `200 {seq, symbol, kind:"removal", status:"applied", approval_seq, actor, decided_by, at, decided_at}`；
> - 历史 → `{symbol, reviews:[{seq, list_id, symbol, kind, status, reason, entry_announce_time?, actor, decided_by, at, decided_at?, entry_state}], count}`。
>   `entry_state` 回答「这条留痕对应的条目今天是什么状况」（`I-V31.P3` 摘外键后的配套，留痕自带
>   `list_id` / `symbol` / `entry_announce_time` 快照，不靠读的人猜）：
>   `current`（条目仍是那一次且 active）/ `removed`（条目已被移除）/ `rebuilt`（同名单同 symbol 又有条目
>   但公告时刻不同 ⇒ 旧申诉不被新条目认领）/ `absent`（条目已不在，历史照读、**不报错**）/
>   `unknown`（迁移前留痕无公告时刻快照，不臆测）。
>
> 失败语义（**拒收即不落库**，事务回滚、条目状态与历史都不变）：
> - 缺理由 / 缺 `approval_seq` / 非法 `seq` / 未知字段 → `400 invalid_params`；
> - 标的没有名单条目 → `404 blacklist_entry_not_found`；申诉 `seq` 不存在 → `404 blacklist_review_not_found`；
> - 无审批移除、自批、申诉人自己执行移除、同一审批二次消费、重复待决申诉 → `409 blacklist_review_conflict`。
>
> 三条口径：① **审批是移除的唯一依据**——`blacklist_reviews` 的 DDL 让「无审批移除」不可表达；
> ② **历史 append-only**——审批只回填 `decided_by` / `decided_at`，不删行、不改申诉正文；
> ③ **actor 不由请求体自报**——一律取鉴权 claims。由此在 `AUTH_INSECURE_EXPOSURE=loopback-published`
> 的第 3 态（所有调用方 actor 恒为 `open-access`）下，四眼原则会让审批恒 409：那是**显式开放鉴权**的
> 已知代价，不是缺陷；要复核就必须配 `JWT_SECRET`。
> ④ **留痕自带归属快照**——`blacklist_reviews` 不再外键引用条目表（复合主键后 symbol 单独不唯一，
> 且审计留痕不该被条目生命周期约束），`list_id` / `symbol` / `entry_announce_time` 由留痕自己记；
> 条目被移除或重建后，历史仍指回原来那次，状态读成 `removed` / `rebuilt` / `absent` / `unknown`，不报错。
>
> 不在本组端点里的事：名单条目的产生（盘前扫描 / 事件源 → `BlacklistService.UpsertEntry`，`I-V31.P3`；
> 入库时**公告时间必填且不得为未来**）、命中拦截（core `pkg/risk`，`I-V31.P4`）、
> 回测 PIT（core `pkg/backtest`，`I-V31.P5`）。

> `GET /api/risk/rules` 的列表项：`{rule_id, revision, status, version_hash, scope, type, description?, active_revision?}`；
> `status` 是 **head revision** 的状态（新建 draft 修订后 head 是 `draft`，即使上一条仍 `active`）；
> `active_revision` = 当前生效的 revision（缺省 = 从未激活）。空列表编码为 `{"rules":[],"count":0}`，**不是 `null`**。
>
> `POST /api/risk/events`（X3c）：
> 请求 `{"events":[{run_id, order_id, event_seq, symbol?, verdict?, reason?, payload?, ts}]}`；
> 全部成功 → `200 {accepted, duplicates}`；部分条目失败 → `207 {accepted, duplicates, failed:[{index, code, message}], code:"partial_failure"}`。
> 去重键 `run_id + order_id + event_seq`；未知字段不丢（落库原文进 `raw` JSONB）。
> **`actor` 留痕（QT-80，2026-11-07）**：每行落调用方身份，取自鉴权 claims（`username` 优先、缺失退 `subject`；open-access 记 `open-access`），**不由请求体自报**（body 里带 `actor` 按未知字段忽略/严格解码拒收同一口径，不参与落库）。服务 token 无 `username` ⇒ 落 `sub`（如 `service:core`）。`actor` 不进去重键、不做鉴权、不写 `risk.audit_logs`。
> 整批不可解析（含空数组）→ `400 invalid_params`；落库失败 → `500 internal`，调用方重试整批（去重键保证幂等）。
>
> `POST /api/risk/breakers`（X3d）：
> 请求 `{breaker_id, action, scope, reason?, ts}` → `200 {breaker_id, status:"applied"|"already_applied"}`。
> 冻结动作枚举 `halt`（停机）/ `cancel_all`（撤单）；`scope` 复用规则的冻结枚举。
> 幂等键 `breaker_id`；**载荷身份 = action + scope + reason**（`ts` 不参与：重试可重新生成时间）；
> 同键不同载荷 → `409 idempotency_conflict`；未知 action / scope / 缺字段 → `400 invalid_params`。

### 监控三端点（2026-10-24）

> **数据源只有 `risk.risk_events`**（`source` 字段固定回显 `risk.risk_events`）。本仓不读订单 / 持仓，
> 也不运行检测器；告警由 core 的 detector 产出后按 `POST /events` 回传（`verdict:"alert"`）。
> **时间窗**：`from` / `to` 为 RFC3339，按事件的 `ts` 闭区间过滤；`to` 缺省 = 当前时间，
> `from` 缺省 = `to - 24h`；`from >= to` 或跨度 > 7 天 → `400 invalid_params`。
> **鉴权**：三端点都必须过鉴权闸；闸未装配 → `503 auth_unavailable`，无凭证 → `401 unauthenticated`，
> 角色不足 → `403 forbidden`。**拒绝，不是放行**。第 2 态（无 secret 且未显式声明）读写口径不同：
> `exposure` / `alerts` 是 GET，保持公开；`evaluate` 是唯一只读 POST，也按读口径公开；其余写端点 503。

**`GET /api/risk/monitor/exposure`**

查询参数：`from` / `to`、`group_by=symbol|account|strategy`（缺省 `symbol`）、`run_id`、`symbol`、`verdict`。

```json
{
  "window": {"from": "2026-10-23T12:00:00Z", "to": "2026-10-24T12:00:00Z"},
  "group_by": "symbol",
  "source": "risk.risk_events",
  "configured": true,
  "events": 3,
  "unpriced_events": 1,
  "unsigned_events": 1,
  "totals": {"gross_notional": 1900, "net_notional": 600, "long_notional": 1000, "short_notional": 400},
  "groups": [
    {"key": "600000.SH", "events": 2, "unpriced_events": 0, "unsigned_events": 0,
     "gross_notional": 1400, "net_notional": 600, "long_notional": 1000, "short_notional": 400}
  ]
}
```

- 名义金额：`|payload.notional|`，否则 `|payload.qty| × |payload.price|`；两者都没有 → 计入 `unpriced_events`，
  **不补零**（缺数据必须显性）。
- 方向：`payload.side` 为 `buy` / `sell`；缺失时用 `qty` 的符号推断；仍推不出 → 计入 `unsigned_events`
  （只进 `gross_notional`，不进 `net_notional`）。
- `verdict=alert` 的事件**不参与**敞口（发现不是成交，避免与裁决事件重复计数）。
- 分组键缺失 → `unattributed` 桶（不静默丢弃）；`groups` 按 key 升序，空结果编码为 `[]`。
- 窗口内事件数 > 5000 → `400 invalid_params`（**拒绝而不是截断**：截断的敞口会低报风险）。

**`GET /api/risk/monitor/alerts`**

查询参数：`from` / `to`、`severity=info|warning|critical`、`rule`、`run_id`、`symbol`、
`limit`（缺省 100，上限 1000）。

```json
{
  "window": {"from": "2026-10-23T12:00:00Z", "to": "2026-10-24T12:00:00Z"},
  "source": "risk.risk_events",
  "configured": true,
  "alerts": [
    {"id": "run-1:o-b:1", "rule": "position_concentration", "severity": "critical",
     "message": "position 40%", "symbol": "000001.SZ", "run_id": "run-1",
     "order_id": "o-b", "event_seq": 1, "ts": "2026-10-24T11:05:00Z"}
  ],
  "count": 1,
  "truncated": false,
  "invalid_events": 1
}
```

- 只读 `verdict="alert"` 的事件；`payload` 投影：`id?` / `rule` / `severity` / `message` 必填，
  `value?` / `threshold?` / `attributes?` 可选；`id` 缺省 = `run_id:order_id:event_seq`。
- `rule` / `severity` / `message` 缺失或 `severity` 不在冻结词表 → 计入 `invalid_events`，**不静默丢弃**。
- 按事件时间倒序；`limit` 作用在**合法告警**上，原始告警行扫描上限 1000（触顶 → `truncated:true`）。
- 空结果编码为 `[]`。

**`POST /api/risk/monitor/evaluate`**

请求（严格 JSON，未知字段拒收；`{}` 合法）：

```json
{"from": "2026-10-23T12:00:00Z", "to": "2026-10-24T12:00:00Z",
 "run_id": "run-1", "rule": "drawdown", "symbol": "600000.SH",
 "min_severity": "warning", "limit": 1000}
```

响应：

```json
{
  "evaluated_at": "2026-10-24T12:00:00Z",
  "window": {"from": "2026-10-23T12:00:00Z", "to": "2026-10-24T12:00:00Z"},
  "source": "risk.risk_events",
  "detection": "outside_process",
  "configured": true,
  "criteria": {"min_severity": "warning"},
  "alerts": [
    {"id": "run-1:o-a:1", "rule": "drawdown", "severity": "warning",
     "message": "drawdown 12%", "symbol": "600000.SH", "run_id": "run-1",
     "order_id": "o-a", "event_seq": 1, "ts": "2026-10-24T11:00:00Z",
     "value": 0.12, "threshold": 0.1}
  ],
  "summary": {"total": 1, "by_severity": {"warning": 1}, "by_rule": {"drawdown": 1}},
  "invalid_events": 1
}
```

- **不运行任何检测器**（`detection:"outside_process"`），**不写库**，可安全重试。
- `min_severity` 缺省 `info`；非法值 → `400 invalid_params`。
- `limit` 缺省 / 上限 1000；结果被截断（合法告警数超过 `limit`）→ `400 invalid_params`，
  **不允许汇总建立在截断数据上**。

**空集的两种含义（G4，2026-11-07）—— 必须可判别**

监控三端点的响应都带 `configured`（JSON bool，**必有键**，MINOR 新增）：

| `configured` | 窗口内列表 | 含义（唯一口径） | 调用方动作 |
|---|---|---|---|
| `false` | 空 | **未接入**：本部署未声明 core 的 `risk_service.events_enabled=true`，或回传链路从未接通 | 先核对开关（`runbook.md` §5）；此时空集**不能**读成「没触发」 |
| `true` | 空 | **已接入但没触发**：窗口内确实没有事件 / 告警 | 查 core 生产侧（检测器是否触发、outbox 是否积压 / 投递失败） |
| `true` | 非空 | 正常 | — |

> **为什么是「声明」而不是「探测」**：core 的开关在本仓进程外，本仓没有跨进程读心术。
> 该值来自部署声明 `RISK_EVENTS_EXPECTED`（缺省 `false`，与 core 出厂 `events_enabled=false` 对齐）；
> 声明与实际开关不一致属于**部署错误**，不是协议错误——因此不猜、不推断、不回填。
> 读失败（PG 不可达）**不**降级成 `configured:false` + 空集，而是非 2xx（见 §2），否则又把
> 「读不到」混进「空集」。
> 用例：`TestMonitor_EmptySetIsDiscriminable`（两情形同窗口零记录，断言 `configured` 键存在且取值不同）、
> `TestMonitor_PGUnreachableIsNotEmptySet`（读端口故障 ⇒ 503 `dependency_unavailable`，不是空集、不是 500）。

**事件 `payload` 的监控投影（生产侧约定）**

| 字段 | 被谁用 | 含义 |
|---|---|---|
| `account` / `strategy` | exposure | 分组键（`group_by=account` 或 `strategy`） |
| `side` | exposure | `buy` / `sell`；缺省时由 `qty` 符号推断 |
| `qty` / `price` / `notional` | exposure | 名义金额；`notional` 优先，`qty×price` 次之 |
| `id` / `rule` / `severity` / `message` | alerts / evaluate | 告警身份与展示（`severity` 冻结 `info` / `warning` / `critical`） |
| `value` / `threshold` / `attributes` | alerts / evaluate | 可选证据（attributes 原样透传） |

> 冻结口径：这些字段是**新增**（MINOR）；改名 / 改语义 = breaking。未知字段不影响解析（payload 仍是自由审计载荷）。
> **生产侧已接线（2026-10-25，QT-42 X3c 的 core 腿）**：core 的告警按上表投 `POST /events`，去重键的映射是
> `run_id = "core:alert-loop"`（生产者作用域，**不是**一次真实 run）、`order_id = Alert.ID`、`event_seq = 0`。
> 三条后果如实登记：`?run_id=` 过滤对告警只有生产者含义；告警不带 `notional` / `qty`，在 `exposure` 里一律计入
> `unpriced_events`（**不改变敞口口径**）；`payload.attributes` 里若有不可编码值（NaN / Inf）core 侧当场报错并
> **不发该条**，所以缺告警可能是生产侧投递失败，不一定是「没触发」。

## 2. 错误码与 fail-closed 语义

> 错误码与 `ARCHITECTURE.md` §9.4 **双向一一对应**；本节是 code 的**唯一词表**，新增 code 必须先改这里。

| 情况 | 返回 | 调用方行为 |
|---|---|---|
| 无凭证 / token 过期 | 401 `unauthenticated` — **✅ 全部端点**（2026-10-25） | 不重试，补齐凭证 |
| 角色不足（读需 viewer / 写需 trader / 审批需 admin；`resolve` / `events` 另开 service） | 403 `forbidden` — **✅ 全部端点**（2026-10-25） | 不重试 |
| 鉴权闸未装配 | 503 `auth_unavailable` — ✅ 全部端点（**拒绝而非放行**） | 不重试；等待运维装配 Authorizer |
| 未配置鉴权（第 2 态：无 secret 且未声明 `loopback-published`） | **写端点** 503 `auth_unavailable` — ✅ 全部写口径；读端点保持 2xx | 配 `JWT_SECRET`，或让 risk 显式声明 `AUTH_INSECURE_EXPOSURE=loopback-published` |
| 监控读取端口未装配 | 503 `dependency_unavailable` — ✅ | 不重试；服务端装配问题 |
| 运行期 PostgreSQL 不可达（读 / 写 / 聚合） | 503 `dependency_unavailable`（不吐原文）；启动期则进程不监听、`/readyz` 503 | 按**服务不可用**处理：查 `/readyz`；只对幂等请求重试；PG 恢复后同进程自愈（连接池换连）；`resolve` 腿失败 ⇒ run 拒绝启动 |
| 规则库为空（`GET /rules`） | 200 `{"rules":[],"count":0}`（**不是错误**，也**不是** `null`） | 先建规则并审批；空库**不许**用默认限额开跑 |
| 规则库有规则但无生效（approved/active）版本（`resolve latest`） | 404 `no_approved_rules` — ✅ `TestAPI_ResolveWithoutApprovedRules` | 审批激活后**重新发起一次**（人工动作，不是传输层自动重试） |
| bundle 内参数出现词典外未知键 | **本仓不产生**（`GET .../bundle` 只回 canonical 快照原文，写侧已严格拒未知键）；若发生，消费方 core 的 `risk.PolicyFromSnapshot` 严格解码返回 error（无 HTTP 码；本仓 `rule.ParseBundle` 同样 fail-closed） | **拒绝开跑、不重试**；回查历史快照来源 / 是否手工改库 |
| 监控时间窗非法（`from >= to` / 超 7 天）、事件数或告警数超上限 | 400 `invalid_params` — ✅ | 缩小窗口 / 降低 limit 后重试 |
| 规则类型不在冻结枚举 | 400 `invalid_rule_type` | 修正请求，不重试 |
| 参数非法（非 JSON 对象 / 空 / 超 64 KiB）、scope 非法、请求体非法 | 400 `invalid_params` | 修正请求，不重试 |
| 同一幂等键（`rule_id` / `breaker_id`）不同内容 | 409 `idempotency_conflict` | **当冲突处理**，不许当成功 |
| 规则不存在 | 404 `rule_not_found` | 不重试 |
| 编辑基准 `base_revision` 过期 | 409 `revision_conflict` | 重读 head 后再改 |
| 编辑已废弃规则 | 409 `rule_deprecated` | ⛔ **本切片不产生**（见下注） |
| 审批的 revision 不是 draft | 409 `revision_not_draft` | 不重试 |
| revision 不存在 | 404 `revision_not_found` | 不重试 |
| 无 approved 版本 | 404 `no_approved_rules` — ✅ | run 前拒绝启动 |
| 规则 hash 不存在 | 404 `snapshot_not_found` — ✅ | 拒绝（不回退 latest） |
| 熔断指令重复（同键同载荷） | 200 + `already_applied` — ✅ X3d | 视为成功（幂等） |
| 事件批量部分失败 | 207 + `partial_failure` + 失败明细 — ✅ X3c | 重试失败项，不重发全量 |
| 其它 | 500 `internal`（**不吐内部原文**） | 服务端问题 |

> **`rule_deprecated` 为什么本切片不产生**：冻结的接口面里没有 deprecate 端点，「已废弃」只在 revision 级出现——
> 同规则新 revision 激活时旧 active 自动变 `deprecated`（撤回不是删除，历史快照仍可按 hash 复现）。
> 定义级从未进入 `deprecated`，所以 PUT 的这条 409 没有可达触发点；实现里**没有**写这条不可达分支。
> 若将来新增 deprecate 端点，必须先改本节再实现。
>
> **`scope` 非法用 `invalid_params` 而不是新造 `invalid_scope`**：§9.4 的错误码表只冻结了 `invalid_rule_type` 与
> `invalid_params` 两条输入错误；新造第四个码等于把词表劈成两份。
>
> **鉴权与 actor（2026-10-25）**：全部端点先过 kit `auth/httpadapter` 适配的鉴权闸；`actor` **不从请求体读取**
> （body 里带 `actor` 会被严格解码拒收），由鉴权上下文填 `username`（缺失退 `subject`）。
> 显式关闭鉴权（无 secret + 回环）时记常量 `open-access`；审计 actor **永不为空串**。
> 角色矩阵：读 viewer、写 trader、规则发布 / 审批 admin（`internal/httpapi/policy.go`）；
> `POST /api/risk/resolve` 与 `POST /api/risk/events` 另开 `service`（服务间角色，ADR-0006）。
> 策略表与路由表由 `TestRouteTableEqualsPolicyTable` 双向对拍；`service` 的作用域由
> `TestPolicy_ServiceRoleScope` / `TestPolicy_ServiceRoleDeclaredExactlyTwice` 双向对拍。

**fail-closed**：拿不到规则快照 = 不许开跑，不允许"先用默认限额"；没有凭证 / 角色不足 = 不服务，**不静默降级到匿名或 loopback 放行**（loopback-only insecure 仅限显式本地开发配置）。
监控三端点在本切片就把这条钉死：`Authorizer` 未装配时返回 `503 auth_unavailable`，**不注册任何"匿名可读"后门**；
`alerts` / `evaluate` 也不会把"读不到事件"或"解析失败的事件"当成"没有告警"——前者 503 `dependency_unavailable`，后者计入 `invalid_events`。

## 3. 幂等性与重试

- `POST /rules` 的幂等键是 `rule_id`（调用方给）：同键同内容 → 200 + 现有 revision；同键不同内容 → 409 `idempotency_conflict`。
- `PUT /rules/{id}` 必须带 `base_revision`：不匹配当前 head → 409 `revision_conflict`（防丢更新）。
- `POST /rules/{id}/approve` 对**同一 revision** 重放幂等（同 `version_hash`）；状态机之外没有第二条路。
- `POST /breakers` 必须带幂等键（`breaker_id`），同键同载荷重复调用不重复执行（200 `already_applied`）；
  同键不同载荷 → 409 `idempotency_conflict`。载荷身份 = `action + scope + reason`，`ts` 不参与。✅
- `POST /events` 支持批量 + 去重键（`run_id + order_id + event_seq`）；部分失败返回 207，只重发失败项；整批落库失败返回 503 `dependency_unavailable`（PG 不可达，可整批重试，去重幂等）或 500 `internal`（其它）。✅
- `resolve` / `snapshots` / `rules`（GET）只读，可任意重试。
- `monitor/exposure` / `monitor/alerts`（GET）只读，可任意重试；同一窗口两次查询顺序与数值一致（排序固定）。
- `monitor/evaluate`（POST）**只读**：不写 `risk_events`、不写任何表、不推送外部通道；同一输入可安全重放。
  它不运行检测器，因此重放不会产生新的告警。

### 3.1 core → risk 与 risk → 出站：超时与重试口径（G4，2026-11-07）

> **一句话**：`resolve` 一次、不重试；`events` 可重试但靠去重键幂等；**本仓零出站**。
> 裁决权在 core 的这次 run 里，**重试不得把「这次用哪套规则」放大成「再抽一次签」**。

**core → risk（两条腿）**

| 腿 | 调用时机 | 超时 | 重试 | 失败语义 |
|---|---|---|---|---|
| `POST /api/risk/resolve`（`risk_rules_hash` 腿） | 每次 run 提交前 **1 次** | core 侧 `risk_service.resolve_timeout`（core 缺省 10s，归 `tellurion:QT-77` / `SVC-CORE-RISK-RETIRE` ④；本仓不双写该值，也不设客户端超时） | **禁止自动重试**（含超时、5xx、连接错误） | run **fail loudly**（如 `risk_rules_unavailable`），**禁止**回落 `risk.BuiltinPolicy()` 或默认限额（`risk_manager.*` 已删；`resolve_enabled=false` 的部署是显式声明未接入，启动日志会 Warn） |
| `POST /api/risk/events`（告警 relay 腿） | run 后异步批量（非热路径） | core 侧 `events_timeout`（缺省 10s）+ outbox relay 周期（15s） | **允许**：整批 5xx / 连接错误可整批重发（去重键幂等）；207 只重发 `failed` 项；4xx **不重试**（修数据后人工重发） | 不阻塞 run（异步），但不许静默丢：outbox 有最大尝试次数，耗尽必须可见（core 侧计数/告警） |

- 服务端只有 `ReadHeaderTimeout: 5s`（进程入口），**没有**按调用方配置的 deadline；慢查询靠窗口上限（7 天 / 5000 事件）兜住。
- `resolve` 的幂等只到「同 hash 同字节」；`latest` 在两次调用之间可能漂移——这正是**不能自动重试**的原因：
  重试会掩盖第一次已经拿到的快照，把可复现的 run 变成不可解释的 run。

**risk → 出站：零**

- 本仓**不发起任何出站 HTTP / 推送 / webhook / APM 上报**；非测试代码里没有 `http.Client`、`http.Get/Post`、`net.Dial`。
- 因此 **没有出站超时与重试**；`monitor/*` 是纯读聚合，`POST /events` 只落库，不存在「本仓去重试别人」的放大路径。
- `configured:false` 的空集**不是**重试信号（重试不会让未接入变成已接入）；它只指向开关核对。
- 将来若加外部通道（如告警推送），必须**另立单 + ADR + 改本节**；在契约未改前，任何出站调用都算越界。

## 4. 版本与兼容

> 逐端点 / 逐符号的版本策略见 `ARCHITECTURE.md` §9.6；本节只留三条总则。

- 规则**类型**（枚举）：新增类型 = MINOR（旧读者必须 fail-closed 拒收未知类型）；改既有类型的语义 = breaking（老 run 的 `risk_rules_hash` 可比性失效）。
- 熔断**动作**（枚举）：新增动作 = MINOR（旧执行方必须 fail-closed 拒收未知动作）；幂等键语义 frozen。
- 端点只增不删；废弃走 `deprecated` 头 + 一个 MINOR 周期。
- 监控事件的 `payload` 投影字段（`account` / `strategy` / `side` / `qty` / `price` / `notional` /
  `id` / `rule` / `severity` / `message` / `value` / `threshold` / `attributes`）**加字段 = MINOR**；
  改名或改语义 = breaking。`severity` 词表与 core `pkg/alert.Severity` 同源（`info|warning|critical`）。
- 监控查询参数只增不删；`evaluate` 的 `detection:"outside_process"` 是**边界声明**，删掉它等于让调用方
  误以为检测发生在本仓，属 breaking。
- 监控响应加 `configured`（G4）属 MINOR（加字段、旧读者不感知）；**删掉它或把 `false` 重定义为「没触发」** = breaking
  （等于退回不可判别的空集）。
- 快照格式变更必须保留旧格式读取器（否则历史回测不可复现）；hash 算法变更 = 域标签 v2，全历史 hash 作废。

## 5. 不提供什么（边界）

- 不做逐笔 / 逐 bar 的同步裁决（进程内 port）
- 不持有订单 / 持仓真相
- 不做券商通道对接（那是 broker）
- 不做回测（只提供"这次 run 该用哪套规则"）
- **不运行检测器**：compliance 六检测器 / 减持 / 大额报送、告警 6 条检测规则全部留在 core 进程内
  （U7 拆分，ADR-0004）；本仓的 `monitor/*` 只做聚合、报表与通道编排
- **不持有敞口真相**：敞口由 `risk_events.payload` 聚合而来，本仓不读订单 / 持仓；缺字段显性计为
  `unpriced_events`，不补零
- **不接管** core :8085 的四条进程内 risk 端点（`/api/risk/calculate_position`、`detect_regime`、`check_stoploss`、`metrics`）——它们是 in-process `RiskManager` 的调试面，热路径不经过 HTTP；本仓只拥有 `rules` / `snapshots` / `resolve` / `events` / `breakers` / `monitor` / `blacklist`（§9.1 F4 / R1）。

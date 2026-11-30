# E-V31-1 · 治理黑名单名单模型（risk 侧）

- 任务：R-01 `RISK-V2-W1-RULE-CONTRACT-EXT`（`I-V31.P2` + `I-V32.P2`）的 risk 侧
- 验收口径：设计 §3 → `E-V31-1`（`T`）；`go test ./internal/rule -run TestBlacklistEntry -v`
- 实现落点：`tellurion-risk:internal/rule/blacklist.go`（`BlacklistEntry` + `governance_blacklist` 解析）、
  `internal/rule/params.go`（词典词条）、`internal/rule/model.go`（类型词表）
- 契约来源：`contracts v0.11.0` `risk/snapshot.go`（`RuleTypeGovernanceBlacklist = "governance_blacklist"`）

## 1. 名单模型（`BlacklistEntry`）

形状按 v2 设计 §V-31.P2：`{symbol, reason, source, announce_time, effective_from, expires_at, severity, reviewer, status}`。

| 字段 | 必填 | 校验口径 |
|---|---|---|
| `symbol` | ✅ | 非空白；命中即移出可交易池（一票否决，执行在 core `I-V31.P4`） |
| `reason` | ✅ | 非空白 —— **缺原因拒绝入库**（无原因的否决不可审计、不可申诉） |
| `source` | ✅ | 非空白（公告 / 交易所披露 / 监管处罚等来源标识） |
| `announce_time` | — | 公告时点；PIT 回测按它判可见性（`I-V31.P5`，core 侧） |
| `effective_from` | ✅ | 非零 —— **缺有效期拒绝入库**；生效区间左闭 |
| `expires_at` | ✅ | 非零，且必须晚于 `effective_from`；区间右开 |
| `severity` / `reviewer` | — | 严重度与复核人；复核/移除流程属 `I-V31.P6`（W2） |
| `status` | ✅ | 枚举 `{active, removed}`；未知状态拒绝入库 |

**两条 PIT 不变量**（`ActiveAt(t)`，设计 §V-31「不变量与失败模式」）：

1. 名单**未生效不得提前使用**：`t < effective_from` ⇒ 不拦截；
2. **过期条目不得继续拦截**：`t >= expires_at` ⇒ 不拦截；`removed` 条目同样不拦截。

## 2. `governance_blacklist` 的 params 契约

名单内容按 `list_version_hash` **内容寻址**，快照里不内联全量标的（ADR-046 D1、§5.1）——
否则快照体积随标的数膨胀，而 `risk_rules_hash` 只需要钉住「当时的名单是哪一版」。

| 字段 | 必填 | 口径 |
|---|---|---|
| `list_id` | ✅ | 名单标识（人工可读，不是 hash） |
| `list_version_hash` | ✅ | 名单内容 sha256：`^[0-9a-f]{64}$`（大小写敏感，小写） |
| `as_of` | ✅ | 名单快照时点（RFC3339）；**不得为未来** —— 名单未生效不得提前使用 |
| `source_policy` | ✅ | 源失败策略，枚举**仅** `fail_closed`（ADR-046 D4：缺失/哈希不符/解析失败一律拒绝，不得静默当作「无名单」） |

判定实现：`ParseGovernanceListParams(raw, now)` —— 键集合 / 必填 / 格式 / 枚举由 `params.go` 词典裁定；
`as_of` 的未来判定需时钟，故由本函数**显式传入** `now`（词典保持纯判定，同一 params 的合法性不随调用时刻漂移）。

**决策记录（`source_policy` 只留一个值）**：ADR-046 D4 已把「源失败」定死为 fail-closed，
再放一个「告警后放行」的取值等于允许出事后不拦——那是破 ADR，不是配置项。
字段保留的意义是让该策略**进入快照 hash、可审计**；扩值须 ADR。

## 3. 验证（实测）

```
go test ./internal/rule -run TestBlacklistEntry -v                        →  exit code: 0
go test ./internal/rule -run TestParamsDictionary_OptionalFamiliesPinned -v →  exit code: 0
go test ./internal/repoguard -run TestV2Evidence -v                       →  exit code: 0（本目录已登记）
```

用例断言（`TestBlacklistEntry`）：

- 合法条目入库通过，且落在 `[effective_from, expires_at)` 内生效；
- 缺 `reason` / 缺 `effective_from` / 缺 `expires_at` / `expires_at <= effective_from` ⇒ 拒绝入库；
- 缺 `symbol` / `source` / `status` 或未知 `status` ⇒ 拒绝；
- 未生效 / 已过期 / 已移除 / 无有效期窗口 ⇒ `ActiveAt` 恒 false；
- params：缺 `list_id` / `list_version_hash` / `as_of` / `source_policy` 任一 ⇒ 拒绝；
- params：未知键 ⇒ `rejectUnknownParamKeys`（读侧）与写侧词典同拒；
- params：hash 非 64 位小写 hex、`as_of` 非 RFC3339 或为未来、`source_policy` 非 `fail_closed` ⇒ 拒绝；
- 两族同存时 `VersionHash` / `SnapshotHash` 稳定（同输入反复 derive 同值）。

破坏验证（四要素见 `mutation.log`）：摘掉「缺原因拒绝入库」分支 ⇒ `TestBlacklistEntry` 必须红；
逐字节还原后复绿。

## 4. 未覆盖（如实登记）

| 缺口 | 原因 | 重开条件 |
|---|---|---|
| 事件源结构化（公告 → 名单） | `I-V31.P1` 在 data 仓（`declarations_governance.go`），不在本仓 | data 侧任务单承接；本仓只收名单模型与规则参数 |
| 盘前扫描 / 订单闸门 / PIT 回测 / 复核流程 | `I-V31.P3`（本仓 `service.go`）、`I-V31.P4/P5`（core）、`I-V31.P6`（本仓 `httpapi`）均属 W2 | 各自任务单承接；本任务边界明列 `ddl.go/store.go/service.go/snapshot.go` 禁改 |
| 名单条目**落库** | 无 `risk.blacklist_entries` 表；两族 `RuleType` 也尚未进 `risk.rule_*` 的 DDL `CHECK` | W2 立单：新增表 + 扩 `CHECK` + 迁移三件套，同步 `docs/db-schema.md` |
| 名单内容存储与按 hash 寻址读取 | 内容寻址的「内容」本身需对象存储/表，`list_version_hash` 今天只有形状 | 与上一条同单（数据面），core 侧按 hash 解析见 `I-V31.P4` |

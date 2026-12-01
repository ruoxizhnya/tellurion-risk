# 请求单：core `internal/repoguard` 新增 `TestSingleEquitySource`

- **来源**：v2.0 设计 §3 `E-V36-4`（`I-V36.P1`，ADR-048 D1/D2）；判据原文 `go test ./internal/repoguard -run TestSingleEquitySource -v`
- **提出**：2026-12-01，由 tellurion-risk 会话整理（本仓无门禁族，不越界改）
- **收件**：core `internal/repoguard/**` 门禁维护者
- **状态**：待接收（本仓 `docs/TASKS.md` 同步登记为跨仓依赖，状态 ⛔）

## 为什么是守卫而不是普通用例

「净值/回撤单源」是**结构约束**：一旦某处重新从行情/成交序列派生权益，普通用例未必覆盖到那条路径，而守卫扫的是代码形状，任何新增重算点都会当场红。ADR-048 D1/D2 的落点本来就是 core `internal/repoguard`（与 `canonical_layer_test.go`、`no_normalization_in_engine_test.go` 同族）。

## 判什么（守卫要拦的形状）

扫描 `pkg/risk/**` 的**非测试** Go 文件，以下任一出现即红：

1. 对 `Equity` / `Drawdown` **赋值**（`x.Equity = …`、结构体字面量里 `Equity:` 后接非入参表达式），而不是读取、比较、透传；
2. `pkg/risk/**` 反向 import `pkg/backtest/tracker`、`pkg/backtest/metrics`（权益/回撤的产出方）——消费方依赖产出方即形成第二份真相的入口；
3. 出现以行情序列为输入的权益派生（如 `for … bars { … equity += … }`、`cumsum`/`peak`/`drawdown` 之类的本地累计变量）。

拦不到的边界（写明，避免守卫被当成万能）：通过接口把计算藏在**注入实现**里的重算扫不到——那部分由行为侧用例兜（见下）。

## 白名单与理由（为什么这些不该算「重算」）

| 位置 | 形态 | 为什么是消费不是产出 |
|---|---|---|
| `pkg/risk/checkorder.go`（`view.Equity`） | 只读，作单票权重分母 | 权益由 `Portfolio` 快照传入；`view.Equity <= 0` 时**拒绝**评估（`checkorder.go:226`），正是「算不出来就拒」 |
| `pkg/risk/turnover_budget.go:127`（`req.Equity`） | 只读，名义额↔权重换算 | 同上，入参 |
| `pkg/risk/policy*.go`（`ParameterBounds.MaxDrawdownLimit`） | 配置阈值 | 是**上限**不是实测回撤；把它当"回撤"拦会误报 |
| `pkg/risk/breaker*.go`（`BreakerInput.Drawdown` / `.Equity`） | 入参字段 | 由上游 tracker 观测后推入；risk 只判阈值与接管 |
| `pkg/risk/cooldown.go` / `firewall.go` | 无权益概念 | 与本约束无关，无需列白名单（若守卫按其文件名白名单，请显式注明理由） |

白名单必须是**文件 + 行内形态**双限定，不能整文件豁免：`checkorder.go` 里若新增一处自算权益，仍须红。

## 行为侧用例（与守卫同批落 core `pkg/risk`）

1. 注入 `Portfolio` 假实现返回 `Equity = 0`（或缺失）⇒ `CheckOrder` / `NewStandardRiskEngine` 路径**拒绝**并点名「无法评估权重上限」，证明 risk 不会自行补算净值；
2. `NewStandardRiskEngine` 的签名不接收任何行情/成交源（只收策略 + `Portfolio` 快照），断言其参数里不出现 bar/price/trade 类型；
3. 反证：把 `checkorder.go` 的 `view.Equity` 改成本地累加（模拟重算）⇒ 守卫必须红，用以证明守卫落在路径上而非旁边。

## 判据

```
$ go test ./internal/repoguard -run TestSingleEquitySource -v     # 守卫
$ go test ./pkg/risk -run 'TestSingleEquitySourceBehavior' -v     # 行为侧
```

反证（守卫自身）：在 worktree 副本里把 `pkg/risk/checkorder.go` 的 `view.Equity` 换成累计变量 ⇒ 守卫红；逐字节还原后绿。

## 边界

- 不改 `internal/repoguard/**` 的既有规则语义；本单只新增一条；
- 不新增 contracts 规则族（`I-V36.P2` 的阈值字段在 `parameter_bounds` 内，不属本条）；
- 本仓（tellurion-risk）只提供消费侧事实：本仓代码不持有权益/回撤数据源，故守卫范围不含本仓。

---

# 第二条：`v2ParseCoverage` 把正文里的 E-ID 目录名当登记（R-F 误报）

> 与上一条同批提出，但它**不是 E-V36-4 的一部分**，而是 `TestV2Evidence` 自身的缺陷。发现于 2026-12-01，由 `f8fb696` 触发门禁红时定位。

## 现象

`TestV2Evidence` 报：

```
v2_evidence_test.go:131: R-F 失败：E-V36-1 在同一个文件 w2-event-kernel-parity.md 里登记了两次 —— 一条 E-ID 只允许一条登记
```

但该文件里**只有一条** `E-V36-1` 登记条目。第二次计数来自条目正文里的一句引用：

```
……复开实测详见 `reports/v2/E-V36-1/mutation.log` 的「复开实测」节
```

## 根因

`core:internal/repoguard/v2_evidence_test.go:279`（`v2ParseCoverage` 的 `[R]/[Q]` 段，非 `none` 分支）：

```go
if id := v2EIDPattern.FindString(line); id != "" {
    products = append(products, id)
}
```

**整行任意位置**命中 E-ID 就算一次登记，不要求行首是条目、也不区分「指向证据的路径」与「登记条目」。后果：门禁在惩罚正确的写法——写证据路径反而是唯一会被抓的写法，而把它删掉（像我这次临时改成「本条对应证据目录的 `mutation.log`」）只是为了消红，不是更好的文档。

同类风险：`[T]` 段（`:283`）同样按整行匹配；正文、注释、续行、代码块内提到任何 E-ID 都会被计数。

## 应改成什么

只认**行首的登记条目**，或显式的登记块：

- `[R]/[Q]` 段：行首匹配 `-` / `*`（可选 `[R]`/`[Q]` 前缀）**且**截至第一个 `：` 或 `—` 之前含 E-ID ⇒ 计一条；续行、正文、注释、代码块、路径一律不计；
- `[T]` 段：同上口径（条目以 `-`/`*` 开头，或该文件约定的表格行首列）；
- 「路径里带 E-ID」（`reports/v2/E-V36-1/…`、`docs/…/E-V33-3.md`）在任何段落都**不算登记**。

## 反判据（正负都要）

负例（必须**绿**，否则说明仍在惩罚正确写法）：

1. 同一登记文件的正文/续行/注释/代码块里出现 `reports/v2/E-V36-1/mutation.log`、`` `E-V33-3` `` 等路径或行内引用 ⇒ 登记计数不变；
2. `none` 声明的理由段落里点名 E-ID ⇒ 仍算理由，不算条目（现有 `:271-278` 的分支要保持）；
3. 单条登记条目跨多行（续行写证据）⇒ 只计一条。

正例（必须**红**，证明门禁仍有分辨力）：

1. 同一文件出现两条 `- E-V36-1 …` 条目 ⇒ 红（R-F 同文件重复）；
2. 两个登记文件各写一条同一 E-ID ⇒ 红（R-F 跨文件重复，行为不得回退）；
3. 把条目行改成不带 `-`/`*` 的纯文本（模拟"漏登记"）⇒ 该 E-ID 变为未登记，由 R-D/R-B 报缺，而不是被静默算作已登记。

## 判据

```
$ go test ./internal/repoguard -run TestV2Evidence -count=1                    # 现状（含本仓文档）应绿
$ go test ./internal/repoguard -run TestV2EvidenceParserCounting -count=1     # 新增：直接喂构造文本给 v2ParseCoverage
```

`TestV2EvidenceParserCounting` 用**纯字符串夹具**（不落盘）覆盖上面 3+3 条，避免用真实文档当唯一证据。

## 边界

- 只改解析/计数口径，不改 E-ID 词表、不改 R-B/R-C/R-D 语义；
- 改完后本仓可以**把证据路径写回正文**（我这次为消红做的改写应可回退，回退时同步把 `w2-event-kernel-parity.md` 的那句恢复成完整路径）。


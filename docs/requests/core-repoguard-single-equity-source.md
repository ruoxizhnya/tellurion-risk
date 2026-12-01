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

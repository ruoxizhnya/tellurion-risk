# E-V32-1 · 隔夜预算阈值族与「未校准拒绝启用」判定

- 任务：R-01 `RISK-V2-W1-RULE-CONTRACT-EXT`（`I-V31.P2` + `I-V32.P2`）的 risk 侧
- 验收口径：设计 §3 → `E-V32-1`（`R`）；`go test ./internal/rule -run TestOvernightBudgetParams -v`
- 实现落点：`tellurion-risk:internal/rule/overnight.go`（阈值族与启用闸门）、
  `internal/rule/params.go`（词典词条）、`internal/rule/model.go`（类型词表）
- 契约来源：`contracts v0.11.0` `risk/snapshot.go`（`RuleTypeOvernightBudget = "overnight_budget"`）

## 1. 阈值表（现状 = 全部未校准）

| 字段 | 类型 / 取值域 | 单位口径 | 校准状态 | 说明 |
|---|---|---|---|---|
| `threshold_set_version` | string，非空白 | 校准登记键 | — | 指向一版阈值集；启用时按它查校准白名单 |
| `exposure_cap_multiplier` | float，`(0, 1]` | 触发后仓位上限乘数（0.5 = 腰斩） | **未校准** | 域上界为 1：触发后只许降仓，「>1 = 加仓」在语义上就是错的 |
| `leverage_cap` | float，`> 0` | 触发后总杠杆上限（倍数） | **未校准** | 上界不在此处拍常数：硬杠杆边界归 `parameter_bounds`（V-33） |
| `conservative_default` | string，枚举 `{degrade, halt}`，非必填 | 缺数据降级姿态 | **未校准** | 缺省解析为 `halt`（最保守），见 §3 |

**为什么是「未校准」而不是某个数字**：v2 设计 §V-32 判据 1 要求阈值由**历史分位 + 样本外校准**
得出，不用拍脑袋常数；校准证据属 `I-V32.P6`（事件研究，W2）。
今天仓内不存在任何已校准阈值集，写进本报告的只能是抄设计稿的假数据 —— 因此如实标注未校准。

## 2. 「未校准拒绝启用」判定

判据在 risk 侧唯一实现：`overnight.go` 的 `ValidateForActivation`。

- 校准状态**由白名单派生**，不是快照可自报的字段：
  `calibratedOvernightThresholdSets`（当前为空）命中的 `threshold_set_version` 才算已校准。
  写入方在 params 里声称「已校准」不构成证据，否则未校准也能被启用。
- 未命中 ⇒ `ValidateForActivation` 返回 `ErrInvalidParams`（→ `400 invalid_params`），
  错误文本点名阈值集版本与校准证据的落点（`reports/v2/E-V32-4/event-study.md`）。
- 闸门是「查白名单」而非「恒拒」：`TestOvernightBudgetParams/calibrated_threshold_set_passes_the_activation_gate`
  临时登记一个版本后必须放行（用例结束即清理），避免把「未校准拒绝」写成无条件失败。

**现状**：白名单为空 ⇒ 任何 `overnight_budget` 规则今天都无法启用。这是**预期行为**，不是缺陷。
（2026-12-01：闸门已接进 `approve` 路径，`docs/api-schema.md` 里「未校准拒绝启用」不再是纸面承诺。）

## 3. 缺数据不变量（不是放行）

- `conservative_default` 缺省 = `halt`：少写一个字段不会少降一档险。
- `ConservativeCapMultiplier()` 只返回两种值：`halt → 0`（不给新增隔夜敞口）、
  `degrade → 配置乘数（≤1）`。**永不返回 1**，「缺数据即放行」在结构上不可表达。
- `DegradeReason()` 供审计/告警复用同一句中文原因，避免作业侧各写一套。

## 4. 验证（实测）

```
go test ./internal/rule -run TestOvernightBudgetParams -v   →  exit code: 0（全部 subtest 全绿）
go test ./internal/rule -run TestParamsDictionary_OptionalFamiliesPinned -v  →  exit code: 0
go test ./internal/repoguard -run TestV2Evidence -v         →  exit code: 0（本目录已登记）
```

覆盖断言（本任务新增用例钉住）：

- 缺 `threshold_set_version` / 未知键 / `exposure_cap_multiplier` 越出 `(0,1]` / `leverage_cap ≤ 0` /
  `conservative_default` 越出枚举 / 版本串为空 ⇒ 全部 `ErrInvalidParams`（写侧 `Revision.Validate` 同口径）。
- `conservative_default` 缺省 ⇒ `halt`，且 `Calibrated=false`、`ValidateForActivation` 拒绝。
- 显式 `degrade` 同样未校准 ⇒ 仍拒绝启用。
- 两族同存时 `VersionHash` / `SnapshotHash` 稳定（同输入反复 derive 同值，见 `TestBlacklistEntry`）。

破坏验证（四要素见 `mutation.log`）：把启用闸门改成放行 ⇒ `TestOvernightBudgetParams` 必须红；
逐字节还原后复绿。

## 5. 未覆盖（如实登记）

| 缺口 | 原因 | 重开条件 |
|---|---|---|
| 阈值集**校准**本身 | `I-V32.P6` 事件研究属 W2；无样本外证据不得登记白名单 | W2 产出 `reports/v2/E-V32-4/event-study.md` 后，把版本登记进白名单并在此表更新状态 |
| 阈值**落库**（`risk.rule_*` 表） | ~~`overnight_budget` 不在 `type CHECK` 词表内~~ **已解除（2026-12-01）**：两族已纳入词表，规则能落库；**启用闸门也已接线**（`approve` 调 `ValidateForActivation`，摘掉接线单测/真库腿必红） | 无需再动；本族真正剩余的只有校准证据本身（见 §2 现状） |
| 盘前作业 / 动作 / 缺数据降级执行 | `I-V32.P3`（orch）与 `I-V32.P4/P5`（core）不在本仓、不在 W1 | 由各自仓的任务单承接；本仓只提供阈值真相与启用闸门 |
| 海外盘前可见性 | ADR-049 D5 已裁「未覆盖」（`ingest_time` 不冒充盘前可见） | 不重开，按 ADR 记录接受边界 |

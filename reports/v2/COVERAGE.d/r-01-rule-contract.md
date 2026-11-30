# R-01 规则契约扩展 · risk 仓登记

- 会话/任务：`RISK-V2-W1-RULE-CONTRACT-EXT`（W1 B6 / R-01 step2；代码 `27fbc02`，台账 `7fb5a0c`）
- 登记日：2026-12-01。本文件自 `w1-00-evidence-gate.md` 接手这两条的登记（一个 E-ID 只许在一个文件里，R-F）。
- 类别依据：设计 §3 验收矩阵（`tellurion-docs:docs/design/v2-0-implementation-design.md` 第 1043 行与第 1047 行）。

## [R]/[Q] 登记项

- `E-V32-1` 阈值校准（`I-V32.P2`；设计 §3 类别 **R**，判据「未校准启用」）：产物已交付 —— `thresholds.md`
  （阈值表 + 校准状态 + 启用闸门判定）与非空 `mutation.log`（四要素齐备，含改坏即红/逐字节还原）。
  准确口径是**产物已覆盖、校准状态为「未校准」**：`calibratedOvernightThresholdSets` 今天为空，
  任何阈值集启用都会被 `ValidateForActivation` 拒绝，这是设计要求的预期行为（校准证据属 `I-V32.P6`，W2），
  不是交付缺口。未覆盖腿与重开条件写在 `thresholds.md` §5（校准本身 / 阈值落库待 W2 改 DDL）。

## [T] 存量证据目录

- `E-V31-1` 盘前扫描（设计 §3 类别 **T**，矩阵命令 `go test ./internal/ingest -run TestGovernanceSource -v`）：
  定为 `[T]` 而不是 `[R]/[Q]` 的理由是设计 §3 的「类型」列写 `T` —— 它的产物是**用例本身**（判据是行为：
  漏扫/失败未告警），`list-model.md` 只是把人读的口径写下来，不是门禁认的产物。
  本仓这一腿只覆盖 `I-V31.P2` 名单模型（`go test ./internal/rule -run TestBlacklistEntry -v`，exit 0）；
  `I-V31.P1`（data `TestGovernanceSource`）与 `I-V31.P3`（盘前扫描 `TestPreMarketScan`，归 W2 本仓任务）仍未覆盖，
  缺口与重开条件写在 `list-model.md` §4。

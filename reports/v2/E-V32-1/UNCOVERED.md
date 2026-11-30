# E-V32-1 · 未覆盖声明

- 任务：R-01 `RISK-V2-W1-RULE-CONTRACT-EXT`（`I-V31.P2` + `I-V32.P2`，跨 contracts + risk）
- 应产出的证据：`reports/v2/E-V32-1/thresholds.md`（含「阈值未校准拒绝启用」的判定与现状标注）

## 原因

W1 尚未施工 R-01：两族可选规则（`governance_blacklist` / `overnight_budget`）的契约半边
还没随 contracts `v0.11.0` 发版（W1-01 未完成），risk 侧按任务单要求「在 tag 之前只能用本地
replace 调试、禁止把 replace 提交」。阈值与校准状态此刻无从产生，写出来的 `thresholds.md`
只能是抄设计稿的假数据。本条声明未覆盖。

## 重开条件

1. W1-01 `CONTRACTS-V2-W1-01-CONTRACT-RELEASE` 发出 `v0.11.0` 且 7 个 pin 仓升版；
2. R-01 按六字段任务单分两步落地（先契约半边，后 risk 侧解析与校验）；
3. `TestBlacklistEntry` / `TestOvernightBudgetParams` 转绿，`thresholds.md` 写明每族阈值的
   校准状态，并把破坏验证（把 fail-closed 改成放行必须红）记录进 `mutation.log`，随后删除本文件。

> 提醒：R-01 的完成项里还有 `reports/v2/E-V31-1/list-model.md`。该目录一旦创建，必须在
> 本文件「`[R]/[Q]` 登记项」里同步登记，否则门禁 R-D 会判「有目录没登记」。

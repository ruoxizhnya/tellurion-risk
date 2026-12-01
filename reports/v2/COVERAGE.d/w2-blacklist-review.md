# W2 黑名单复核面 · risk 仓登记

- 会话/任务：`RISK-V2-W2-BLACKLIST-REVIEW`（V-31.P6 / `I-V31.P6` / `E-V31-4`）
- 登记日：2026-12-01。新增登记只写本文件（一个 E-ID 只许在一个文件里，R-F）。
- 类别依据：设计 §3 验收矩阵第 1052 行（`E-V31-4` 类别 **T**，判据「申诉/移除须理由+审批+历史」）。

## [R]/[Q] 登记项

[R] none —— 本文件无产物类验收，原因：本批只有一条 `E-V31-4`，设计矩阵把它定为 `T`（判据是用例本身
`go test ./internal/httpapi -run TestBlacklistReview -v`）；`review.md` 是人读口径，不是门禁认的产物。

## [T] 存量证据目录

- `E-V31-4` 复核流程（`I-V31.P6`）：`reports/v2/E-V31-4/mutation.log` 非空且四要素齐备
  （两轮改坏即红：去掉「已批准申诉」闸门 / 去掉「移除理由」校验；逐字节还原后复绿）。
  判据命令 `go test ./internal/httpapi -run TestBlacklistReview -v` → exit 0。

> 同批的订单闸门 / 回测 PIT / 缺数据降级三条落 core（订单路径与回测），不在本仓登记，
> 归属与重开条件见 `docs/TASKS.md` §三。

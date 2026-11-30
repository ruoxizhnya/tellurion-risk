# reports/v2 · 证据登记（COVERAGE）

> 本文件由门禁 `go test ./internal/repoguard -run TestV2Evidence -v` 读取，不是给人看的说明文。
> 规则（R-A..R-E）实现在 `internal/repoguard/evidence_test.go`，格式约定如下：
>
> - `## [R]/[Q] 登记项`：W1 期只登记**报告/查询类**。每个 E-ID 必须有 `reports/v2/<E-ID>/`，
>   目录内至少一个 `*.md` / `*.csv` / `metrics.json`（文件内出现该 E-ID 字样）与非空 `mutation.log`；
>   尚未产出时用 `UNCOVERED.md` 替代产物，该文件必须含「原因」与「重开条件」两段。
> - `## [T] 存量证据目录`：纯单测类，产物由 `go test -run` 自身守护，同样要求 `mutation.log` 含 R-E 四要素。
> - `mutation.log` 必须同时含 R-E 四要素：改坏后的失败证据（非零 exit + FAIL）、还原前后的两处 SHA256、
>   逐字节一致的声明、复绿的退出码。缺任一即红 —— 只写一句「声称通过」等于没有验证。
>   确实未开工的条目另走一条出口：log 写「未执行」且同目录 `UNCOVERED.md` 含「原因」与「重开条件」。
> - 声明 `none` 时必须在同一小节紧跟一行 `理由：…`（`none` 只约束 `[R]/[Q]` 登记项）。
> - 「存在」以 git 索引为准（`git ls-files`），工作区未入库草稿不计入，避免凭别人在途草稿真假绿。

## [R]/[Q] 登记项

- `E-V32-1` — R-01 隔夜预算阈值族与「未校准拒绝启用」判定（产物 `thresholds.md`）；
  已产出，破坏验证见同目录 `mutation.log`

## [T] 存量证据目录

- `E-V31-1` — R-01 治理黑名单名单模型（risk 腿，产物 `list-model.md`）。设计 §3 把 `E-V31-1`
  定为 `T`（事件源/名单模型的单测证据，data 侧另有 `TestGovernanceSource`）；本仓只覆盖名单模型
  与 `governance_blacklist` 参数解析这一腿，破坏验证见同目录 `mutation.log`。

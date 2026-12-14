# 实施任务清单（对应 spec.md v1.0）

> 执行顺序固定：快照 → 数据/蓝图 → 脚本 → 重建 → 全量回归 → 校验报告。
> 每步完成后执行改后自查 7 项，未通过即返工。

## T1 改前快照

- [x] 对以下文件生成 `原名_YYYYMMDDHHmmss.扩展名` 快照，并向用户报告文件名：
  - `template/tables.json`
  - `template/extract-schema.json`
  - `template/tokens.json`
  - `template/template.docx`
  - `template/verification-report.md`
  - `scripts/build-template.mjs`
  - `scripts/fill-tables.mjs`
  - `scripts/check-extract.mjs`
  - `scripts/check-fill.mjs`
  - `scripts/fixtures/mock-extract.json`
  - `scripts/fixtures/mock-provenance.json`
  - `scripts/fixtures/mock-extract-variant.json`

## T2 蓝图修复（tables.json）

- [x] `table.cover` R6C2 改为 `{meta.doc.identifier}` 单 token。
- [x] `table.dev_process` 第 3 列 `bind` 改为 `phase.tasks_text`。
- [x] `table.review_requirement` / `review_design` / `review_release` 的 `merges[0].columns` 改为 `[1,3]`。
- 验收：`node scripts/check-tables.mjs template/tables.json` 通过。

## T3 数据契约修复（extract-schema.json）

- [x] 新增 `org.code_prefix`（fixed `NW`）、`doc.type_code`（fixed `SDSR`）、`meta.doc.identifier`（derived）。
- [x] `meta.project.code` 加 pattern `^\d{2}[A-Z]{2}\d{3}$`；`meta.system.short` 加 pattern `^[A-Z]{4}$`。
- [x] `phases[].fields` 新增 `tasks_text`（derived）。
- 验收：JSON 合法；`check-extract` D1 无「未声明多余字段」。

## T4 样例数据修复

- [x] `mock-extract.json`：`project.code=25HT022`；新增 `org.code_prefix`、`doc.type_code`、`meta.doc.identifier`；每个 phase 增 `tasks_text`。
- [x] `mock-extract-variant.json`：同步 `project.code`、三个新标量、每 phase 的 `tasks_text`。
- [x] `mock-provenance.json`：补三条标量与 `phases[].tasks_text` 的 `filled` 记录。
- 验收：`node scripts/check-extract.mjs --data=... --provenance=...` 两套数据全绿。

## T5 模板构建脚本修复（build-template.mjs）

- [x] 新增 `ensureCellBorders`，封面表第 13–16 行单元格补 single/sz6 框线。
- [x] 写出前把 `NW-{{meta.project.code}}-{{meta.system.short}}-SDSR` 收敛为 `{{meta.doc.identifier}}`。
- [x] 按 `newXml` 实际占位符重算 `tokens.json` 的 `occurrences`，剔除 0 次条目。
- [x] 向 `word/settings.xml` 注入 `<w:updateFields w:val="true"/>`。
- 验收：`node scripts/build-template.mjs` 成功；`check-template` V1–V4 通过。

## T6 表格填充脚本修复（fill-tables.mjs）

- [x] `cellValue()` 对 `Array`/对象抛错，不再 JSON 化。
- 验收：主数据填充无对象绑定；人为把 `bind` 改回 `phase.tasks` 时报错并终止。

## T7 校验脚本增强

- [x] `check-extract.mjs`：支持 `pattern`（D3）；新增 G3 四段拼接与分段唯一性校验。
- [x] `check-fill.mjs`：新增 `F9 关键标识回读`。
- 验收：两套数据 `check-extract`、`check-fill` 全绿；编号退化时 F9 能拦截。

## T8 重建与全量回归

- [x] `node scripts/build-template.mjs`
- [x] `node scripts/check-template.mjs 软件研制总结报告_fixed.docx template/template.docx template`
- [x] `node scripts/check-closure.mjs template/template.docx template`
- [x] `node scripts/check-tables.mjs template/tables.json`
- [x] `node scripts/check-extract.mjs --data=scripts/fixtures/mock-extract.json --provenance=scripts/fixtures/mock-provenance.json`
- [x] `node scripts/fill-all.mjs template/template.docx scripts/fixtures/mock-extract.json scripts/fixtures/mock-provenance.json verify/软件研制总结报告_filled.docx`
- [x] `node scripts/check-fill.mjs verify/软件研制总结报告_filled.docx scripts/fixtures/mock-extract.json scripts/fixtures/mock-provenance.json`
- [x] 用 `mock-extract-variant.json` 重复填充与校验，确认 3 模块 / 3 阶段回归通过。
- 验收：全部命令退出码 0；产物回读值符合 spec 第 5 节。

## T9 校验报告与交付

- [x] 先快照 `template/verification-report.md`，再追加「本次缺陷修复」段。
- [x] 记录每项证据：框线单元格数、tasks_text 回读文本、两处编号回读值、意见/结果条数、updateFields 标记。
- [x] 向用户汇报备份文件名与回读证据。

## 风险与约束

- 重跑 `check-template.mjs` 会重写 `template/verification-report.md`，重跑前必须先快照。
- `build-template.mjs` 会用自身逻辑覆盖 `tokens.json`，禁止手工维护该文件。
- 编号替换若遗漏 `@cell` 变体会导致 V4 双向闭合失败，替换正则须同时覆盖 `{{...}}` 与 `{{@cell ...}}`。
- 不得为编号增加 override 旁路；不得改动样例源 docx。


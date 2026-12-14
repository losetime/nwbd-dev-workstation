# 软件研制总结报告模板与填充链路修复规格

- 版本：v1.0
- 日期：2026-11-06
- 工作目录：`.trae/skills/software-development-summary/design`
- 状态：待评审

## 1. 背景

用户对当前产物 `verify/软件研制总结报告_filled.docx` 提出 5 个缺陷，并要求同步重构文档编号：

1. 文件修改记录表没有内部框线。
2. 软件研发过程表「主要任务」列出现 JSON 串。
3. 封面「编 号」与「文档标识号」输出 `NW-25HT022ZBBZ-ZBBZ-SDSR`，多了一个 `ZBBZ`；正确值 `NW-25HT022-ZBBZ-SDSR`。
4. 评审意见闭环表一条意见对应两条处理结果（行错位）。
5. 目录未更新。
6. 编号方案从根本上解决：每份文档的 `doc.type_code` 固定写死，不提供「不按四段拼」的旁路。

用户已拍板：采用「数据分段、输出单 token」方案；`doc.type_code` 每份文档固定写死；不存在不按四段拼接的编号；上述 5 个问题一并修复。

## 2. 根因（已实证）

### 2.1 文件修改记录无内框线
封面大表 `table.cover`（LAYOUT，16 行）的表级 `tblBorders` 为 `top/left/bottom/right=double`、`insideH/insideV=none`。第 13–16 行（标题「文件修改记录」、表头、数据行）的单元格没有 `tcBorders`，完全继承 `inside=none`，因此无内部框线。

### 2.2 软件研发过程表出现 JSON 串
`template/tables.json` 的 `table.dev_process` 第 3 列绑定 `phase.tasks`，而 `phases[].tasks` 是对象数组；`scripts/fill-tables.mjs` 的 `cellValue()` 对数组/对象执行 `JSON.stringify` 后用「；」拼接，直接写入单元格。

### 2.3 编号多一个 ZBBZ
模板封面「编  号」单元格由多段 run 拼成：静态 `NW-` + `{{meta.project.code}}` + `-` + `{{meta.system.short}}` + `-SDSR`；1.1 节「文档标识号」同构。数据 `meta.project.code="25HT022ZBBZ"`（项目代号与系统简称粘连）、`meta.system.short="ZBBZ"`，拼接得 `NW-25HT022ZBBZ-ZBBZ-SDSR`。根因是编号被拆成多 token，且项目代号数据含系统简称。

### 2.4 评审闭环表行错位
`table.review_requirement / review_design / review_release` 的 `merges` 为 `[{columns:[1,2,3], key:"review.id"}]`：把行粒度的「专家意见」列（第 2 列）也纳入纵向合并。合并续行的单元格被清空，处理结果列逐行保留，形成「1 条意见 + N 条结果」的错位。

### 2.5 目录未更新
`document.xml` 存在 TOC 域（`TOC \o "1-4" \h \z \u`），但 `word/settings.xml` 缺少 `<w:updateFields w:val="true"/>`，域结果缓存不重算。

## 3. 编号方案（已批准）

### 3.1 数据分段
| 路径 | 值 | 说明 |
|---|---|---|
| `org.code_prefix` | `NW` | 组织/单位代码前缀，模板固定值 |
| `meta.project.code` | `25HT022` | 项目代号 |
| `meta.system.short` | `ZBBZ` | 系统简称 |
| `doc.type_code` | `SDSR` | 文档类型代码，每份文档固定写死 |
| `meta.doc.identifier` | `NW-25HT022-ZBBZ-SDSR` | 派生：四段以 `-` 连接 |

### 3.2 输出单 token
模板中「编  号」与「文档标识号」两处只保留 `{{meta.doc.identifier}}`，删除静态 `NW-`、`-`、`{{meta.project.code}}`、`{{meta.system.short}}`、`-SDSR` 片段。`软件简称` 仍使用 `{{meta.system.short}}`。

### 3.3 校验约束
- `meta.project.code` 必须匹配 `^\d{2}[A-Z]{2}\d{3}$`（`25HT022`）。
- `meta.system.short`、`doc.type_code` 必须匹配 `^[A-Z]{4}$`。
- `meta.doc.identifier` 必须等于 `[org.code_prefix, meta.project.code, meta.system.short, doc.type_code].join('-')`。
- 拼装结果按 `-` 切分后，任一段重复出现 ≥2 次即判失败（防再次粘连）。
- 产物中「编 号」与「文档标识号」回读值必须严格等于 `meta.doc.identifier`（F9）。

## 4. 变更清单

### 4.1 `template/tables.json`
1. `table.cover.bindings` 中 `R6C2`：
   - 删除 `tokens: ["meta.project.code","meta.system.short"]` 与 `text: "NW-{meta.project.code}-{meta.system.short}-SDSR"`。
   - 改为 `tokens: ["meta.doc.identifier"]`、`text: "{meta.doc.identifier}"`。
2. `table.dev_process.columns[2]`：`bind` 由 `phase.tasks` 改为 `phase.tasks_text`。
3. `table.review_requirement`、`table.review_design`、`table.review_release` 的 `merges[0].columns` 由 `[1,2,3]` 改为 `[1,3]`。
4. `table.review_records`、`table.tech_issues`、`table.model_deliverables` 的合并保持不动（语义不同，非本次缺陷）。

### 4.2 `template/extract-schema.json`
1. `scalars` 新增：
   - `org.code_prefix`：string，required，fixed `NW`，tokens `[]`，sources `["模板固定"]`，pattern `^[A-Z]{2,4}$`。
   - `doc.type_code`：string，required，fixed `SDSR`，tokens `[]`，sources `["模板固定"]`，pattern `^[A-Z]{4}$`。
   - `meta.doc.identifier`：string，required，derived，deriveFrom 四段，tokens `["meta.doc.identifier"]`。
2. `meta.project.code` 增加 `pattern: "^\\d{2}[A-Z]{2}\\d{3}$"`。
3. `meta.system.short` 增加 `pattern: "^[A-Z]{4}$"`。
4. `phases[].fields` 增加 `tasks_text`：string，required，`derived: true`，说明为 `tasks[].content` 以「；」连接。
5. `description` 的「194 token」更新为实际值（重建后以 `tokens.json` 条目数为准，预计 192）。

### 4.3 `scripts/fixtures/mock-extract.json`
1. `meta.project.code`：`25HT022ZBBZ` → `25HT022`。
2. 新增 `org.code_prefix: "NW"`。
3. 新增 `doc.type_code: "SDSR"`（与 `meta` 同级，顶层）。
4. 新增 `meta.doc.identifier: "NW-25HT022-ZBBZ-SDSR"`。
5. 每个 `phases[]` 行新增 `tasks_text`，取 `tasks[].content` 用「；」连接（如 `完成需求调研；完成需求评审`）。

### 4.4 `scripts/fixtures/mock-provenance.json`
1. 新增 `org.code_prefix`、`doc.type_code`、`meta.doc.identifier` 三条 `filled` 记录（`source_doc: 模板固定` / `派生`，`method: script`）。
2. 新增 `phases[0..n].tasks_text` 的 `filled` 记录。
3. `meta.project.code` 记录保留，值随数据变为 `25HT022`。

### 4.5 `scripts/build-template.mjs`
1. **封面框线**：`normalizeTable` 的 LAYOUT 分支在 `bp.id === 'table.cover'` 时，对第 13–16 行每个 `w:tc` 补 `tcBorders`（top/left/bottom/right = single，`w:sz="6"`，`w:color="auto"`）；已有 `tcBorders` 则替换。新增函数 `ensureCellBorders(cellRaw, sz)`。
2. **编号单 token 收敛**：在写出 `document.xml` 前，对 `newXml` 执行全局替换 `NW-{{meta.project.code}}-{{meta.system.short}}-SDSR` → `{{meta.doc.identifier}}`（同时处理 `@cell` 变体）。
3. **token 台账重算**：替换后按 `newXml` 实际占位符重新统计 `occurrences`，剔除 0 次条目，按首次出现顺序写回 `tokens.json`；确保 `meta.doc.identifier` 条目存在。
4. **目录更新**：向 `word/settings.xml` 注入 `<w:updateFields w:val="true"/>`（已存在则不重复），再打包。

### 4.6 `scripts/fill-tables.mjs`
`cellValue()` 遇 `Array` 或纯对象不再 `JSON.stringify`，改为抛出明确错误：`列「X」绑定到对象/数组（path），须在抽取阶段派生文本字段`，由 `fill-all` 终止并报步骤号。

### 4.7 `scripts/check-extract.mjs`
1. `checkField` 支持 `field.pattern`：string 值不匹配则记 `D3`。
2. 启用 G3：
   - `meta.doc.identifier === [org.code_prefix, meta.project.code, meta.system.short, doc.type_code].join('-')`，否则 `D4`。
   - 按 `-` 切分后任一段重复 ≥2 次，或段数 ≠4，记 `D4`。
   - 删除「G3 跳过」提示。

### 4.8 `scripts/check-fill.mjs`
新增 `F9 关键标识回读`：
- 从产物中取出封面「编  号」单元格值与 1.1 节「文档标识号：」后的值。
- 两者都必须严格等于 `[org.code_prefix, meta.project.code, meta.system.short, doc.type_code].join('-')`。
- 任一处不等、缺失或含多余段，判不通过。

## 5. 验收标准

1. 重新执行 `node scripts/build-template.mjs` 后：
   - `template.docx` 中 `meta.project.code`、`meta.system.short` 的占位符仅出现在「软件简称」1 处（system.short）与 0 处（project.code）。
   - 封面第 13–16 行每个单元格均有 `tcBorders`。
   - `word/settings.xml` 含 `<w:updateFields w:val="true"/>`。
   - `tokens.json` 中 `meta.doc.identifier.occurrences === 2`。
2. 全链路填充后，产物满足：
   - 文件修改记录表内部框线可见（`tcBorders` 回读 16 处，13–16 行 × 4 行）。
   - 软件研发过程表「主要任务」为中文顿号/分号文本，无 `{`、`"`、`[` 等 JSON 字符。
   - 封面编号与文档标识号均为 `NW-25HT022-ZBBZ-SDSR`。
   - 评审闭环表每条意见对应且仅对应一条处理结果（意见数 = 结果数）。
   - Word 打开时目录域自动更新；`settings.xml` 返回 updateFields 标记。
3. 校验脚本全部通过：
   - `check-template.mjs`、`check-closure.mjs`、`check-tables.mjs`、`check-extract.mjs`、`check-fill.mjs`。
   - 主数据与 `mock-extract-variant.json`（3 模块 / 3 阶段）两套数据均回归通过。
4. `template/verification-report.md` 追加本次修复段（先快照），逐项记录证据与回读值。

## 6. 回滚

- 所有被改文件改前均生成 `原名_YYYYMMDDHHmmss.扩展名` 时间戳快照，保留最近 3–5 份。
- 回滚顺序：恢复数据/蓝图 → 恢复脚本 → 重新执行 `build-template.mjs` 重建模板 → 回归。
- 恢复前先对当前文件再做一次 `_回滚前` 快照。

## 7. 明确不做

- 不新增编号 override 旁路。
- 不重构 `review_records` 等其他合并语义。
- 不引入新的依赖或构建脚本。
- 不修改样例 docx 源文件。

# 空壳模板构建校验报告

- 样例：软件研制总结报告_fixed.docx
- 模板：template.docx
- 时间：2026/11/7 16:00:09
- 结论：通过

| 编号 | 校验项 | 实测 | 结论 |
|---|---|---|---|
| V1 | 表格与分节结构符合蓝图 | 表 29→29（预期 29），表行 220→93（蓝图预期 93），单元格 960→376，分节符 4→4 | 通过 |
| V2 | 蓝/白/暗红零残留 | 蓝=0，白=0，暗红=0 | 通过 |
| V3 | 红色仅用于 token | 红色 run=90，非 token=0 | 通过 |
| V4 | token 双向闭合 | 模板使用=194，定义=194，未定义=0，未使用=0 | 通过 |
| V5 | 标题样式统一 | H1=14，H2=32，H3=24，H4=5，旧样式残留=0 | 通过 |
| V6 | 表题图题不含字面编号 | 未发现字面编号 | 通过 |
| V7 | 章节契约完整 | 条数=75，重复=0，非法类别=0 | 通过 |
| V8 | 指引与示例已剥离 | 指引=9，示例=1 | 通过 |
| V9 | 标题大纲级别完备性 | Heading 段落 75 个，outlineLvl 全部显式且正确 | 通过 |

## S8 表格蓝图校验

- 文件：`tables.json`
- 脚本：`scripts/build-tables.mjs`、`scripts/check-tables.mjs`
- 时间：2026-11-06
- 条目 25，覆盖物理表 29
- 类型：LAYOUT 1，FIXED 6，DYNAMIC 16，INSTANCE 2
- 语义单元格 token 78 条

| 编号 | 校验项 | 实测 | 结论 |
|---|---|---|---|
| S8-1 | 条目数与物理表数 | 25 条，物理表 29 | 通过 |
| S8-2 | 表 ID 唯一与映射完整 | 25 个 ID，缺失 0，多余 0，重复 0 | 通过 |
| S8-3 | 网格与列宽 | 25 张表列数等于列宽数量，宽度合计在 5000–12000 | 通过 |
| S8-4 | 表头结构 | 单行表头列数一致，两行表头仅 T25，无表头表 2 张 | 通过 |
| S8-5 | 行段结构 | 每条蓝图有 segments，repeat 段含 source/min/max，T3 为 fixed+repeat | 通过 |
| S8-6 | 列定义 | 18 张规则表列序连续、列键唯一、seq 与表头一致 | 通过 |
| S8-7 | 按格绑定 | 7 张布局/固定表 bindings 非空，位置合法且不重复 | 通过 |
| S8-8 | 合并定义 | 合并列均在网格范围内，分组键齐全 | 通过 |
| S8-9 | 实例定义 | 2 条 INSTANCE 含 source、sectionPattern、count | 通过 |
| S8-10 | 位置式 token 残留 | 0 | 通过 |
| S8-11 | 单元格 token 唯一 | 78 条，跨表重复 0 | 通过 |

结论：通过。

## S9 模板表格规范化校验

- 产物：`template.docx`、`tokens.json`
- 脚本：`scripts/build-template.mjs`、`scripts/check-template.mjs`
- 时间：2026-11-06
- 改前快照：`build-template_20261106114536.mjs`、`check-template_20261106114536.mjs`、`tables_20261106114536.json`、`template_20261106114536.docx`、`tokens_20261106114536.json`
- 构建输出：标题 75，段落 263，表 29，token 登记 198（去重后 194），指引 9，示例 1，契约 75，框架项 258

| 编号 | 校验项 | 实测 | 结论 |
|---|---|---|---|
| V1 | 表格与分节结构符合蓝图 | 表 29→29（预期 29），表行 220→93（蓝图预期 93），单元格 960→376，分节符 4→4 | 通过 |
| V2 | 蓝/白/暗红零残留 | 蓝=0，白=0，暗红=0 | 通过 |
| V3 | 红色仅用于 token | 红色 run=92，非 token=0 | 通过 |
| V4 | token 双向闭合 | 模板使用=194，定义=194，未定义=0，未使用=0 | 通过 |
| V5 | 标题样式统一 | H1=14，H2=32，H3=24，H4=5，旧样式残留=0 | 通过 |
| V6 | 表题图题不含字面编号 | 未发现字面编号 | 通过 |
| V7 | 章节契约完整 | 条数=75，重复=0，非法类别=0 | 通过 |
| V8 | 指引与示例已剥离 | 指引=9，示例=1 | 通过 |

### token 构成核对

- `tokens.json` 共 194 条，其中 `table-cell` 107 条，位置式 token（`table.tN.rR.cC`）0 条。
- 107 条由列式语义 token、封面修订行 token 与 bindings 语义 token 组成；其中 `meta.project.code`、`meta.system.short` 两个 bindings 引用正文已定义的 run 域 token，按跨作用域复用处理，不重复登记。

### 缺陷修复记录

- 现象：T25「合同指标满足情况说明表」题注段落样式为空，题注识别仅按 `af2` 样式判定，导致该表未匹配蓝图、保留 4 行原始数据，表行总数 94 与蓝图预期 93 相差 1；题注同时残留字面编号「表 23」。
- 修复：题注识别改为「`af2` 样式或文本匹配 `^表\s*\d+\s*\S`」；题注段落统一补 `af2` 样式并去编号；表前题注提取同步放宽判定。
- 复检：该表收敛为 2 行表头 + 1 行模型行，题注为 `af2` 样式且文本为「合同指标满足情况说明表」；V1 恢复通过。

结论：S9 通过。

## S10 蓝图与模板闭合校验

- 产物：`template.docx`、`tables.json`、`chapter-contract.json`
- 脚本：`scripts/check-closure.mjs`
- 时间：2026/11/7 15:59:37
- 结论：通过

| 编号 | 校验项 | 实测 | 结论 |
|---|---|---|---|
| V11 | 表清单闭合 | 模板表数=29，蓝图展开=29，ID 唯一=25，重复=0，契约表引用=29，未命中=0 | 通过 |
| V12 | 表头一致 | 表头文字与列数全部匹配 | 通过 |
| V13 | 模型行唯一且一格一 token | 每个 repeat 段 1 行，绑定格 1 个 token | 通过 |
| V16 | 题注唯一且无字面编号 | 有题注表全部匹配（28 张） | 通过 |
| V18 | 样式与列宽一致 | 29 张表样式 affff3，列宽差均 ≤60 | 通过 |

## 2026-11-06 缺陷修复复检（5 项 + 编号重构）

- 规格：[spec.md](../spec.md)、[tasks.md](../tasks.md)
- 改前快照：`tables_20261106172730.json`、`extract-schema_20261106172730.json`、`tokens_20261106172730.json`、`template_20261106172730.docx`、`verification-report_20261106172730.md`、`build-template_20261106172730.mjs`、`fill-tables_20261106172730.mjs`、`check-extract_20261106172730.mjs`、`check-fill_20261106172730.mjs`、`mock-extract_20261106172730.json`、`mock-provenance_20261106172730.json`、`mock-extract-variant_20261106172730.json`；另 `fill-text_20261106173508.mjs`（内容为改动前版本）
- 终态产物：`verify/软件研制总结报告_filled.docx`

| 编号 | 缺陷 | 修复点 | 回读证据 | 结论 |
|---|---|---|---|---|
| 1 | 文件修改记录无内框线 | `build-template.mjs` 对封面表第 13–16 行逐格补 `tcBorders`（single/sz6） | 产物封面第 13 行 1/1 格、14–16 行各 5/5 格均含 `w:tcBorders`；表行 13–16 文本为「文件修改记录 / 版本…修改依据及内容 / V1.0…初稿 / V1.1…评审修改」 | 通过 |
| 2 | 研发过程表出现 JSON 串 | 蓝图改绑 `phase.tasks_text`；`fill-tables.mjs` 对对象/数组改为抛错 | 表 #4 行 2「完成需求调研；完成需求评审」、行 3「完成概要设计；完成编码实现」，无 `{`、`"`、`[`；负向测试改回 `phase.tasks` 时脚本退出码 1 并报「列「tasks」绑定到对象/数组」 | 通过 |
| 3 | 编号多一个 ZBBZ | 数据拆为 `org.code_prefix` + `meta.project.code` + `meta.system.short` + `doc.type_code`，派生 `meta.doc.identifier`；模板两处收敛为单 token | 模板中 `{{meta.doc.identifier}}` 2 处、`meta.project.code` 0 处、`meta.system.short` 1 处（软件简称）；`tokens.json` 194 条、identifier 出现 2 次；产物 F9 回读两处均为 `NW-25HT022-ZBBZ-SDSR` | 通过 |
| 4 | 一条意见对应两条处理结果 | 三张评审表 `merges` 由 `[1,2,3]` 改为 `[1,3]`，意见列与结果列逐行 | 表 #5/#6/#9 各 5 行：序号与姓名按评审合并，4 条意见分别对应「接口描述需细化→已修改」「性能指标需量化→已修改」「模块划分需调整→已修改」「异常处理需补充→已修改」 | 通过 |
| 5 | 目录未更新 | `build-template.mjs` 向 `word/settings.xml` 注入 `<w:updateFields w:val="true"/>` | 产物 `settings.xml` 命中 `w:updateFields` 为 true，Word 打开时自动更新目录域 | 通过 |
| 附 | 正文 5.1 残留 `{{meta.project.name}}` | `fill-text.mjs` 将 `table-cell` 作用域纳入正文替换，已由表格落值的占位符静默跳过 | S4 填充 77、错误 0；F1「document.xml 零残留」 | 通过 |

### 回归结果

- `check-template.mjs`：V1–V8 通过；V1 表 29→29、表行 220→93；V4 使用 194/定义 194。
- `check-closure.mjs`：V11/V12/V13/V16/V18 通过。
- `check-tables.mjs`：S8-1～S8-11 通过。
- `check-extract.mjs`（主数据）：D1/D2/D3/D4/D5/D6/D7/D8/D10 通过；G3 四段拼接与分段唯一性生效。
- `check-fill.mjs`（主数据）：F1–F9 通过，F7 模块 4/阶段 2，F9 标识 `NW-25HT022-ZBBZ-SDSR`。
- 变体回归（3 模块 / 3 阶段，`mock-extract-variant.json` + `mock-provenance-variant.json`）：`check-extract` 全通过；`fill-all` 与 `check-fill` F1–F9 通过，F7 模块 3/阶段 3。
- 变体数据同步修正：第三阶段命名改为「集成联试」、检查日期改中文格式、5.1/5.2/5.5/13.2 文案模块清单由 4 个收敛为 3 个，消除 D3/D4/G6 与 `phases[2]` 溯源缺口。

结论：本次 5 项缺陷与编号重构全部通过，主数据与变体数据均无阻断项。

## 2026-11-07 复查修复（D5 勾稽缺口 + 变体数据对齐）

- 改前快照：`check-extract_20261107083339.mjs`、`mock-extract-variant_20261107083339.json`、`mock-provenance-variant_20261107083339.json`、`verification-report_20261107083339.md`

| 编号 | 问题 | 修复点 | 验证证据 | 结论 |
|---|---|---|---|---|
| R1 | D5 勾稽不覆盖 `tasks_text ↔ tasks[].content`，派生文本可漂移 | `check-extract.mjs` 新增 fail 级校验：`phases[i].tasks_text` 必须等于 `tasks[].content` 按「；」连接 | 负向测试把变体 `phases[2].tasks_text` 改坏后退出码 1，报「任务文本与 tasks[].content 不符」；主数据与变体正常数据均通过 | 通过 |
| R2 | 变体 `phases[2]` 日期自洽性差：plan/actual 与第二阶段重复且与 date_range 矛盾 | `plan_date=2026-04-01`、`actual_date=2026-05-31`，与 `date_range` 一致；`tasks[]` 内容同步为「完成集成联试/完成系统测试」 | 变体 `check-extract` 全通过；`fill-all` + `check-fill` F1–F9 通过 | 通过 |
| R3 | 变体溯源含 5 条 `modules[3].*` 孤立记录 | `mock-provenance-variant.json` 删除 5 条孤立记录 | 复检输出无「孤立溯源条目」提示，D7 通过 | 通过 |

结论：三项复查修复全部通过。

## 2026-11-07 标题与图片根治（大纲级别显式化 + SRS 提图）

- 背景：产物复检发现 5.3～5.6 节导航栏缺失（标题 outlineLvl 丢失或标题漏识别）、系统组成图与总体架构图未取到（摘取阶段误判「仅 drawio 源」，实际 SRS docx 内嵌 32 张渲染 PNG）、目录域缓存未刷新。
- 改前快照：`build-template_20261107155454.mjs`、`check-template_20261107155454.mjs`、`check-fill_20261107155454.mjs`、`check-extract_20261107155454.mjs`、`project-extract-dzbq_20261107155454.json`（校验报告本次漏快照，历史段由 0833 快照恢复）
- 机制级修复（对新项目永久生效）：

| 编号 | 问题 | 修复点 | 验证证据 | 结论 |
|---|---|---|---|---|
| G1 | 标题大纲级别依赖样例习惯，重建 pPr 时显式 outlineLvl 保留不一致 | `build-template.mjs` 标题规范化改为确定性规则：识别的编号标题一律显式写入 `pStyle=HeadingN` + `outlineLvl=N-1`（置于段落 rPr 之前） | 重建后 V9 断言：75 个 Heading 段落 outlineLvl 全部显式且正确；产物回读 5.2/5.3/5.4/5.6 标题 outlineLvl=1/1/2/1 | 通过 |
| G2 | 编号模式但未挂编号列表的段落静默降级为正文（如样例「软件测试」标题） | `build-template.mjs` 漏网登记：构建输出 `unmappedHeadings` 清单并告警，排除目录域缓存条目（TOC 样式/页码结尾） | 本次重建 unmappedHeadings=0；样例标题均在 75 个 Heading 中 | 通过 |
| G3 | 校验盲区：F8 只查 V 类标题 | `check-template.mjs` 新增 **V9 标题大纲级别完备性**；`check-fill.mjs` 新增 **F10 同断言**（产物级） | V9/F10 全绿（模板 75 个、产物 67 个标题）；mock 与变体回归通过 | 通过 |
| G4 | 图片槽摘取缺规程，误判「仅 drawio 源」 | 解析 SRS document.xml 建立「图题↔imageN.png」映射（32 张全登记）；提取图 1-1 → system_composition.png、图 3-9 逻辑关系图 → system_architecture.png，落 `fixtures/images/`（相对数据目录，F5/fill-images 可解析）；图片源优先级规程写入流程 | S5 嵌入 2 图、占位 0；F5「嵌入 2，占位 0」通过 | 通过 |
| G5 | F5 槽 key 与数据结构不一致（`image.system_composition` 少 images. 前缀），pending 状态下恰好掩盖 | `check-fill.mjs` F5 SLOTS key 修正为 `images.image_system_composition / images.image_system_architecture`（与契约一致） | F5 在嵌入态与占位态两种数据下均判定正确 | 通过 |
| G6 | 目录域缓存未刷新 | TOC 域指令与 fldChar 配对完整、updateFields=true 在位（Word 端行为）；G1 修复后刷新目录即可完整收录 5.3～5.6 | 产物 TOC 域 77 组配对完整；交付检查单补「打开后 F9 刷新域」步骤 | 通过 |

### 全量回归

- `check-template` V1–V9 通过（V4 使用 194/定义 194；V9 标题 75 个全显式）。
- `check-closure`、`check-tables` 通过。
- mock 主数据：`check-extract` D1–D10、`fill-all`、`check-fill` F1–F10 全绿（F10 74 个标题）。
- 变体数据（3 模块/3 阶段）：`fill-all` + `check-fill` F1–F10 全绿（嵌入 2 图、F10 74 个标题）。
- 终态产物：`verify/软件研制总结报告_电子对弈.docx`——嵌入 2 图、编号 `NW-26HT067-DZDY-SDSR` 2 处、F1–F10 全绿。

结论：三项缺陷按机制级方案根治并回归通过；后续项目由显式 outlineLvl 规则、V9/F10 断言、图片提取规程与源优先级共同保障。

## 2026-11-07 研制依据文档表语义根治（表2）

- 背景：产物复检发现表 2 动态区误填项目自身文档（需求分析报告/SRS/SDD/测试四件套/评审汇编/台账共 11 条），且与固定区（招标/技术响应）重复。根因：references[] 语义（仅外部研制依据）未显式约束，摘取时按「参考文献」口径误填。
- 改前快照：`extract-schema_20261107162737.json`、`check-extract_20261107162737.mjs`、`project-extract-dzbq_20261107162737.json`、`verification-report_20261107162737.md`

| 编号 | 修复点 | 验证证据 | 结论 |
|---|---|---|---|
| S1 | `extract-schema.json` references[] 增加 semantic 语义说明（仅外部标准/合同附件类，项目产出文档与固定区重复文件不得入表）；date 放宽为 `date_or_year`（支持标准类仅年份「2025」） | 三套数据（mock/变体/dzbq）D1–D10 全绿 | 通过 |
| S2 | `check-extract.mjs` 新增 G7 双护栏：references[].name 命中项目自身文档特征词判 D4；references[].code 与 fixed_docs 三行重复判 D4 | 负向测试：塞入「软件需求规格说明书」与重复「2026-JWXJDS-W3001」分别被两条 D4 精确拦截（退出码 1） | 通过 |
| S3 | dzbq 数据 references[] 由 11 条项目文档改为 9 条 T/CICC 31001～31009-2025 标准（清单 L8 适用标准，全名取自需求分析报告「八、遵循标准」） | 产物表 2 回读：固有区 9 行（GJB×6+招标+待补合同+技术响应）+ 动态区 9 行 T/CICC 标准，项目文档零出现、零重复；F1–F10 全绿 | 通过 |

- 过程缺陷记录：终态 docx 被 Word 进程锁定时 fill-images 的 rmSync 报 EPERM 导致产物未更新，F2/F10 对旧产物误报——重跑（关闭 Word 后）即恢复。已确认为文件占用场景，链路逻辑无缺陷。

结论：表 2 语义根治完成，护栏对新项目永久生效。

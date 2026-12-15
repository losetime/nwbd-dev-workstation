---
name: s-development-summary
description: TT31 研制总结报告生成技能（GJB 438B 回顾型）。从已完成项目前序文档（合同、需求、设计、测试、评审、配置管理等）中摘取数据，生成可溯源的软件研制总结报告；不推导、不编造。
outputs: multiple
inputs:
  - key: contract
    title: 研制任务书/合同/技术协议
    required: true
    accept: [docx, pdf, md, txt]
    source: platform
    kind: contract
    description: 项目名称、编号、研制目标、功能性能指标、交付物、验收标准。
  - key: project_plan
    title: 项目策划/开发计划
    required: true
    accept: [docx, xlsx, pdf, md, txt]
    source: platform
    kind: plan
    description: 进度基线、里程碑、人员安排；平台已归档的项目策划。
  - key: requirements
    title: 需求规格说明书
    required: true
    accept: [docx]
    source: upstream
    from: [TT08]
    skip_sections: ["5.2"]
    description: 需求条目编号体系、功能性能指标与总条数。
  - key: requirements_review
    title: 需求评审意见归零
    required: false
    accept: [docx]
    source: upstream
    from: [TT10]
    skip_sections: ["5.1.1"]
    description: 需求评审意见、关闭情况。
  - key: architecture
    title: 总体技术方案
    required: false
    accept: [docx]
    source: upstream
    from: [TT11]
    skip_sections: ["5.1.2"]
    description: 系统组成、技术路线、接口与部署边界。
  - key: concept_design
    title: 软件设计（含数据库设计）
    required: false
    accept: [docx]
    source: upstream
    from: [TT14]
    description: 概要设计、数据库设计。
  - key: design
    title: 软件设计说明
    required: true
    accept: [docx]
    source: upstream
    from: [TT15]
    skip_sections: ["5.3"]
    description: 模块、接口、数据设计、过程设计与权限表。
  - key: design_review
    title: 软件设计说明评审意见归零
    required: false
    accept: [docx]
    source: upstream
    from: [TT17]
    skip_sections: ["5.1.2"]
    description: 设计评审意见、关闭情况。
  - key: test_cases
    title: 软件测试用例文档
    required: true
    accept: [docx]
    source: upstream
    from: [TT20]
    skip_sections: ["5.1.4", "5.6"]
    description: 测试用例、执行记录、缺陷统计。
  - key: factory_test
    title: 出厂测试记录/报告
    required: true
    accept: [docx, pdf]
    source: upstream
    from: [TT23]
    skip_sections: ["5.1.5"]
    description: 出厂测试结论、测试记录。
  - key: self_test
    title: 自测试记录/报告
    required: false
    accept: [docx, pdf]
    source: upstream
    from: [TT19]
    skip_sections: ["5.4.2", "5.5"]
    description: 单元/集成自测记录。
  - key: test_review
    title: 测试大纲评审意见归零
    required: false
    accept: [docx]
    source: upstream
    from: [TT22]
    skip_sections: ["5.1.4"]
    description: 测试大纲评审意见、关闭情况。
  - key: review_records
    title: 其他阶段评审记录
    required: false
    accept: [docx, pdf, md, txt]
    source: upload
    description: 各阶段评审记录、会议纪要；已有上游归零文档时可只传补充材料。
  - key: config_records
    title: 配置管理记录
    required: true
    accept: [docx, xlsx, pdf, md, txt]
    source: upload
    description: 基线、入库、变更、版本轨迹。
  - key: defect_list
    title: 缺陷/问题清单
    required: true
    accept: [docx, xlsx, pdf, md, txt]
    source: upload
    description: 编号、级别、发现阶段、关闭时间、遗留项。
  - key: schedule_records
    title: 进度记录
    required: true
    accept: [docx, xlsx, pdf, md, txt]
    source: upload
    description: 实际里程碑完成日期、进度偏差依据。
  - key: acceptance_records
    title: 验收/交付/试运行记录
    required: true
    accept: [docx, pdf, md, txt]
    source: upload
    description: 验收结论、交付版本、遗留事项。
  - key: product_docs
    title: 版本说明/产品清单/文档清单
    required: true
    accept: [docx, xlsx, pdf, md, txt]
    source: upload
    description: 软件版本号、交付产品构成、文档编号清单。
  - key: statistics_definitions
    title: 统计口径定义
    required: true
    accept: [docx, pdf, md, txt]
    source: upload
    description: 代码行、缺陷分级、进度偏差、工作量单位、研制终点五项口径。
  - key: security_test
    title: 安全测试报告
    required: false
    accept: [docx, pdf]
    source: optional
    description: 仅合同有安全保密要求时提供。
---
# 软件研制总结报告生成技能

## 平台模式约定（TT31）

- 本技能固定用于 TT31 研制总结报告文档，标准为 GJB 438B。
- 平台输入已声明在 frontmatter：`contract`、`project_plan`、`requirements`、`design`、`test_cases`、`factory_test` 等；Agent 先检查 `/workspace/inputs/`，按输入项标题和文件名对应读取。
- 平台自动输入：合同、项目策划；上游输入在 frontmatter 中按 `from` 声明；其余为上传或可选。
- **动态读取平台输入状态**：平台会把输入状态写到 `/workspace/INPUT_PLAN.json`（同时摘要出现在 `PROMPT.md`）。Agent 必须读取它，不能假定哪些任务会被跳过，也不得在技能里写死跳过任务编号。
- 平台判定某个上游输入 `status=skipped` 时：
  1. 把该项登记进 `project-extract.json` 的 `skipped_inputs[]`：`key`、`title`、`from_task_type`、`note`，并从 frontmatter 对应输入的 `skip_sections` 取章节号写入 `sections`（逗号分隔）。只有当同一章节没有其他 `status=provided` 的输入命中时，才把该章节写入 `sections`；否则对应来源仍按正常数据处理。没有 `skip_sections` 的输入只登记到附录。
  2. 对 `skipped_inputs[].sections` 列出的章节，保留章节结构，不关闭 `switches`、不删除章节；被跳过章节的文字由 `fill-text.mjs` 统一写入 `本阶段任务已跳过，未开展，无相关记录。`，表格由 `fill-tables.mjs` 写入 `阶段跳过`。不要为这些章节编造日期、数量、测试结论或签字；`project-extract.json` 中可以给这些章节留空或省略字段。
  3. 本技能没有写死 TT 编号与跳过逻辑；平台跳过哪个输入，就按输入状态和 `skip_sections` 动态处理。
  4. `fill-all.mjs` 的 S6 `fill-appendix.mjs` 会根据 `skipped_inputs[]` 自动追加“附录A 阶段执行情况”，无需手工另写附录。
- 平台模式下不因缺资料停止：核心数据缺失时写 `【待填】` 并登记《待补数据清单》，不得编造；`skipped` 输入按上述“阶段跳过”处理，不视为缺资料。平台若已请求补充输入，则按平台提示上传后再执行。
- 不反问、不等待人工确认；不编造人员、日期、验证结论和签字。
- 产出只写 `/workspace/output/`：
  - `01-<项目>-软件研制总结报告-Vx.y.docx`
  - `project-extract.json`
  - `provenance.json`
  - `verify/` 下的校验报告
- 生成前按 `extract-schema.json` 校验抽取数据；生成后必须运行 `run-all-checks.mjs`，不通过不得交付。
## 定位

按 GJB 438B 通用结构，为已收尾的软件项目生成回顾型研制总结报告。**AI 只摘取前序文档中的既有数据，不推导、不编造、不重绘**。内容的唯一来源是前序文档原文——总结报告只做格式转换和数据聚合。

模板骨架（14 章 75 节点）来自已完成样例 `samples/raw/软件研制总结报告.docx` 的结构提取，骨架异常已在 `samples/extracted/skeleton-audit.md` 裁决。

## 目录结构

```
s-development-summary/
├── SKILL.md                        ← 本入口
├── scripts/                         ← 新链路脚本
│   ├── fill-all.mjs                 ← 一键填充（S1→S5）
│   ├── run-all-checks.mjs           ← 一键校验（模板级 V + 数据契约级 D + 产物级 F）
│   ├── fill-instances.mjs           ← S1：实例节扩缩
│   ├── apply-switches.mjs           ← S2：条件节删留
│   ├── fill-tables.mjs              ← S3：表格蓝图填充
│   ├── fill-text.mjs                ← S4：正文 token 填充
│   ├── fill-images.mjs              ← S5：图片嵌入
│   ├── build-template.mjs           ← 模板重建（从样例 docx 提取骨架）
│   ├── build-tables.mjs             ← 表格蓝图生成
│   ├── extract-report.mjs           ← 抽取报告生成
│   ├── check-template.mjs           ← V 模板级校验（V1–V9）
│   ├── check-tables.mjs             ← 表格蓝图校验
│   ├── check-closure.mjs            ← Token 双向闭合校验
│   ├── check-extract.mjs            ← D 数据契约级校验（D1–D10）
│   ├── check-expand.mjs             ← 扩缩结果校验
│   ├── check-instances.mjs          ← 实例扩缩校验
│   └── check-fill.mjs               ← F 产物级校验（F1–F10）
├── template/                        ← 模板资源
│   ├── template.docx                ← 正式模板（Word 自动编号 + outlineLvl）
│   ├── tables.json                  ← 28 张表的行蓝图（定位/列映射/条件删节）
│   ├── tokens.json                  ← 194 条 token（双向闭合）
│   ├── extract-schema.json          ← 项目数据抽取契约（类型约束 + 必填项）
│   ├── chapter-contract.json        ← 章节号→标题→层级映射（apply-switches 用）
│   └── verification-report.md       ← 模板级校验历史
├── fixtures/                        ← 回归测试数据（项目专属数据挪 generated-projects/）
│   ├── mock-extract.json            ← mock 抽取数据
│   ├── mock-provenance.json         ← mock 溯源
│   ├── mock-extract-variant.json    ← mock 变体（不同 switches 配置）
│   ├── mock-provenance-variant.json
│   ├── mock-instances-variant.json
│   ├── mock-tables.json
│   └── images/                      ← 回归用示例图
└── docs/                            ← 新链路设计文档
    ├── spec.md
    ├── tasks.md
    ├── 产物填充详细设计.md
    ├── 空壳模板与章节契约详细设计.md
    ├── 表格行蓝图详细设计.md
    └── 项目数据抽取详细设计.md
```

## 前置条件（启动前必须确认）

- [ ] 用户已提供必备资料（见下方 A 级 13 项）
- [ ] 版本已选定（默认按模板结构 GJB 438B，当前版本 v1）
- [ ] 五项统计口径已确认（代码行口径、缺陷分级、进度偏差算法、工作量单位、研制终点）

## A 级必备资料清单（缺一项即暂停）

| # | 资料 | 关键取用内容 |
|---|---|---|
| 1 | 研制任务书 / 合同 / 技术协议 | 项目名称、编号、研制目标、功能性能指标、交付物、验收标准 |
| 2 | 需求规格说明 + 需求评审结论 | 需求条目编号体系与总条数 |
| 3 | 开发计划（进度基线 + 里程碑 + 人员安排） | "计划"侧全部数据 |
| 4 | 概要设计说明 + 详细设计说明 | 模块数、接口数、代码规模 |
| 5 | 测试计划 + 测试说明 + 测试报告 | 用例数、执行数、通过率、缺陷统计 |
| 6 | 各阶段评审记录 | 评审次数、发现问题数、关闭率 |
| 7 | 配置管理记录（基线 + 入库 + 变更） | 基线数、变更次数、版本轨迹 |
| 8 | 缺陷 / 问题清单（编号/级别/发现阶段/关闭时间） | 分级统计、关闭率、遗留项 |
| 9 | 进度记录（实际里程碑完成日期） | "实际"侧日期 |
| 10 | 验收 / 交付 / 试运行记录 | 验收结论、交付版本、遗留事项 |
| 11 | 软件版本说明 + 交付产品清单 + 文档清单 | 版本号、构成项、文档编号 |
| 12 | 五项统计口径定义 | 代码行口径、缺陷分级、进度偏差算法、工作量单位、研制终点 |
| 13 | 条件性 A 级：安全测试报告 | 仅当合同有安全保密要求时必需 |

缺失处理：AI 不编造数据。数字栏标 `【待填】` 并登记到《待补数据清单》。平台模式下按 frontmatter 的 required/optional 判定：required 输入由平台在启动前请求补充，其余缺失不阻断生成，按待填处理。

## 执行流程

### 第一步：资料摘取 → 项目数据 JSON

按 `extract-schema.json` 契约，将 A 级资料摘取为 `project-extract.json`：

```bash
node scripts/extract-report.mjs --data=path/to/project-extract.json --provenance=path/to/provenance.json
```

抽取规则：
- 所有数值/日期必须有来源文档（provenance）
- 无来源字段写空串 + pending=true
- 图片：前序有原图 → 直接引用；有文字描述 → Mermaid 重绘；无支撑 → `[待补图]`

### 第二步：一键填充生成终版 docx

```bash
node scripts/fill-all.mjs <template.docx> <project-extract.json> <provenance.json> <out.docx>
```

链路 6 步：

| 步骤 | 脚本 | 输入 → 输出 | 说明 |
|---|---|---|---|
| S1 | fill-instances | template.docx → 实例扩缩后的 docx | 按 phases[]/modules[] 条数扩/缩模板占位 |
| S2 | apply-switches | S1 产物 → 删节后 docx + `.removed.json` | switches 关闭的条件节整体删除 |
| S3 | fill-tables | S2 产物 + `.removed.json` → 表格填充后的 docx | 28 张表按行蓝图填充，删节内蓝图跳过 |
| S4 | fill-text | S3 产物 + `.removed.json` → 正文填充后的 docx | 194 条 token 替换，删节内 token 跳过 |
| S5 | fill-images | S4 产物 → 终版 docx | 嵌入 system_composition / system_architecture 等图 |
| S6 | fill-appendix | S5 产物 → 终版 docx | 有 `skipped_inputs[]` 时追加“附录A 阶段执行情况” |

### 第三步：一键校验（必须通过）

```bash
node scripts/run-all-checks.mjs <template.docx> <tables.json> <project-extract.json> <provenance.json> [filled.docx]
# 或用 fixtures 里的 mock 默认跑一遍：
node scripts/run-all-checks.mjs --mock
node scripts/run-all-checks.mjs --variant
```

校验覆盖三层：

| 层级 | 脚本 | 编号 | 判定对象 |
|---|---|---|---|
| 模板级 | check-template | V1–V9 | 骨架完整性、Token 闭合、大纲级别显式 |
| 数据契约级 | check-extract | D1–D10 | 类型合规、必填项、provenance 覆盖率 |
| 产物级 | check-fill | F1–F11 | 占位符残留、表格对齐、删留一致、图片槽、标题大纲、标识回读、阶段跳过附录 |

**退出码**：全部通过=0，任一失败=1。不通过则按报告定位返工。

### 条件节删留接线点

apply-switches 输出的 `.removed.json` 是删节清单，被下游三处消费：
1. **fill-tables**（S3）：删节节内蓝图条目跳过，避免顺序对齐错位
2. **fill-text**（S4）：删节节内 token 跳过，避免误报"占位符未找到"
3. **check-fill**（F4）：删节节内 pending 不计入期望

## switches 配置

项目数据 JSON 里 `switches` 字段控制条件节删留：

| 开关 | 影响章节 | 含义 |
|---|---|---|
| deploy | 5.1.6 | 部署校验与驻场联调 |
| thirdparty_test | 5.1.7 / 5.1.8 | 第三方测试 / 现场验收 |
| integration | 5.1.9 | 系统集成 |
| hwci | 5.7 | CSCI/HWCI 集成测试 |
| system_qualification | 5.8 | 系统合格性测试 |
| models | 12.3 | 其他成果（模型类） |

关闭的开关对应章节从报告中整体删除，目录（TOC）域自动保留不处理。

## 跨 skill 工具复用

- `technical-proposal` skill 的模板结构分析脚本不复制，直接引用 `.trae/skills/technical-proposal/scripts/`
- 校验规则各 skill 独立（本 skill 为 GJB 438B 回顾型专属）

## 与 technical-proposal skill 的区别

| 维度 | technical-proposal | 本 skill（s-development-summary） |
|---|---|---|
| 时态 | 前瞻：打算怎么做 | 回顾：实际做了什么 |
| 内容来源 | 合同+需求分析→AI 推导设计 | 全部前序文档→AI 只能摘取 |
| AI 自由度 | 可以归纳设计、重绘图 | 仅搬运数据，不得推导 |
| 数字来源 | 可以按需求量化 | 必须从前序文档原文摘取 |
| 自查重点 | 合同指标引用一致、设计原则呼应 | 数据可溯源、图表真实性、零编造 |

## 废弃说明

旧链路（`scripts/run-pipeline.mjs` / `templates/GJB438B-summary-v2/`）已废弃，不再维护。新链路自 2026-11-07 起为本 skill 唯一入口。

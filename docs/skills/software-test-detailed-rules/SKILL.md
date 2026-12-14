---
name: software-test-detailed-rules
description: 依据 GJB 438C-2021 软件测试细则模板，生成软件测试细则文档，给出最细粒度的测试执行细则与记录要求。
inputs:
  - key: srs
    title: 需求规格说明书（评审修改版）
    required: true
    accept: [docx]
    source: upstream
    from: [TT10]
    match: 需求规格说明书
    description: 归零后的需求规格说明书，测试项划分与需求追踪的基准。
  - key: test_plan
    title: 软件测试计划
    required: false
    accept: [docx, md]
    source: upstream
    from: [TT04]
    description: 测试计划（STP），测试项标识清单与测试范围以它为准。
  - key: contract
    title: 合同或技术要求
    required: false
    accept: [docx, pdf]
    source: platform
    kind: contract
    description: 技术要求与验收条款，用于引用文档条目和通过准则核对。
  - key: technical_requirements
    title: 客户技术指标原文
    required: false
    accept: [docx, pdf, xlsx]
    source: upload
    description: 客户给出的指标原文，用于核对通过准则的数值口径。
---

# NW 软件测试细则 Skill

## 能力概述

本 Skill 基于 GJB 438C-2021 模板，生成**软件测试细则**，在测试说明基础上给出可直接执行的细粒度测试步骤、判定依据与记录要求。

- 模板文件：`templates/nw-test-detail.md`
- 依据标准：GJB 438C-2021
- 交付物：`output/<项目名称>-软件测试细则.docx`

## 平台模式（无人值守，优先级最高）

当前目录存在 `inputs/` 即为平台模式：没有人可以回答问题，必须一次执行完。

1. **不询问、不等待**：元信息（系统标识、系统名称与版本、编制单位与日期、密级）优先从 `inputs/` 的项目资料与 `02-项目背景` 取；确实缺失写「待确认」并记入 `qa.md`，**禁止输出 `NEEDS_INPUT:` 行**。
2. **需求基准**：`inputs/` 里的需求规格说明书是**归零后的评审修改版**，测试项与需求追踪一律以它为准；在 `qa.md` 注明所用文件名与版本。
3. **测试项标识**：带入了软件测试计划（STP）时，沿用其测试项标识清单；未带入时按模板规则自建标识（如 `[系统标识]-TC-功能码-序号`），并在 `qa.md` 注明「标识自建，待与 STP 对齐」。
4. **输出三件套**（缺一即失败）：
   - `output/<项目名称>-软件测试细则.md`（源稿）
   - `output/<项目名称>-软件测试细则.docx`（交付物）
   - `output/qa.md`（自检说明，平台自动收录）

   md 定稿后转换：
   ```bash
   bash scripts/build_docx.sh "output/<项目名称>-软件测试细则.md" "output/<项目名称>-软件测试细则.docx"
   ```
5. **记录表单留空**：细则中的执行结果、通过与否、测试人员、日期等记录栏是空白表单，**不预填、不编造任何执行结果**——细则是测试执行前的文档。

## 平台模式硬性规则

1. **必须生成 docx**：只出 md 视为执行失败；转换后确认 docx 能正常打开。
2. **不提问、不等待人工确认**；缺什么按上文规则标「待确认」后照常成文。
3. 不把模板示例、行业常识写成项目事实；测试项、指标、接口不虚构——资料里没有的标「待确认」。
4. 需求追踪双向可追溯：每条测试项能指回需求条目，需求条目能找到对应用例；找不到的在 `qa.md` 单列。
5. 产出只放 `output/`，临时文件放 `/tmp`；不修改 `inputs/` 里的原始资料。

## 触发条件

当用户请求涉及以下场景时激活本 Skill：

- "生成测试细则" / "软件测试细则"
- 需要输出可直接指导测试执行的细则文档

## 输入要求

平台模式下缺失项按项目资料补、补不了写「待确认」，不向用户询问；手动模式（无 `inputs/`）才按以下清单确认：

- **系统标识**：项目/系统缩写（用于文档编号、测试项标识前缀）
- **系统名称与版本**：合同或需求中规定的全称与版本号
- **编制单位与日期**：封面元信息
- **密级**：内部 / 秘密 / 机密
- **需求规格说明**：功能模块、性能指标、接口、安全保密等核心条目来源
- **测试说明（STD）/ 测试计划（STP）**：测试项划分与测试项标识清单（如已生成，skill: software-test-description / software-test-plan）
- **技术要求/合同编号**：引用文档条目

## 执行流程

1. **加载模板**：从 `templates/` 目录读取 `nw-test-detail.md`
2. **信息填充**：将封面元信息、引用文档、系统概述等通用占位符替换为项目实际值；缺的写「待确认」
3. **内容展开**：依据归零后的需求规格说明与已有测试文档，按模板章节结构填写逐步操作、输入数据、期望输出、判定准则与记录表单
4. **一致性校验**：
   - 测试项标识与 STP / STD / STR 系列文档保持一致（如它们已生成，沿用同一标识清单；对应 skill：software-test-plan、software-test-description、software-test-report）
   - 需求追踪关系双向可追溯
   - 章节号、表号、图号连续无跳号
5. **输出文档**：
   ```bash
   # md 源稿写到 output/ 后转换并自检
   bash scripts/build_docx.sh "output/<项目名称>-软件测试细则.md" "output/<项目名称>-软件测试细则.docx"
   ```
   同时写 `output/qa.md`：所用输入文件与版本、标识自建情况、待确认项、需求覆盖缺口、无缺口写「无」。

## 目录结构

```
skill/software-test-detailed-rules/
├── SKILL.md                  # 本文件，skill 定义
├── scripts/
│   └── build_docx.sh         # pandoc：md → docx
└── templates/
    └── nw-test-detail.md     # GJB 438C 测试细则模板
```

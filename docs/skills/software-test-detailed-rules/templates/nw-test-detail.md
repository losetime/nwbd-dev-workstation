# 软件测试细则（测试用例）

> 依据《测试大纲》《软件测试说明（STD）》编制。本文档将测试项细化为可执行的测试用例，明确用例标识、追踪关系、前提约束、操作步骤、期望结果与评估标准；测试执行结果记录于《软件测试报告（STR）》。

---

## 封面元信息

| 文档编号 | `[DOCUMENT_ID]` |
|---|---|
| 版本/修订号 | `[VERSION]` |
| 卷号 | `[卷号]` |
| 密级 | `[内部/秘密/机密]` |

软件测试细则

`[编制单位]`
`[日期]`

**编制**: _______________
**审核**: _______________
**标审**: _______________
**批准**: _______________

---

<!-- 以下四行为 spec-kit 流程元信息，仅供编写过程使用，不输出到交付文档 -->

**Feature Branch**: `<feature-name>`
**Created**: `<YYYY-MM-DD>`
**Status**: `[草稿 | 评审中 | 已批准]`
**Owner**: `<name>`

---

## 文档修订记录

| 版本 | 日期 | 章节 | 修订人 | 修改依据及内容 |
|---|---|---|---|---|
| `[V0.1]` | `[YYYY-MM-DD]` | 全文 | `[姓名]` | 新建 |
| `[V0.2]` | `[YYYY-MM-DD]` | `[章节]` | `[姓名]` | `[修改内容]` |

---

## 目录

> 由文档工具自动生成；交付前核对章节号、表号与页码。

---

## 1 范围

### 1.1 标识

系统名称：`[来源于需求/合同]`

系统编号：`[来源于需求/合同]`

系统版本：`[默认为 V1.0.0，来源于需求/合同]`

### 1.2 系统概述

以需规 §1.2（系统概述）为主，补充系统组成/CSCI/运行环境等信息。

### 1.3 文档概述

本文档是 `[系统名称]` 的软件测试细则文件，依据《`[测试大纲名称]`》《`[软件测试说明（STD）名称]`》和《`[需求规格说明名称]`》编写。本文档将测试项细化为可执行的测试用例，明确用例标识、追踪关系、前提约束、操作步骤和期望结果。

本文档与《`[软件测试说明（STD）名称]`》配套使用；测试执行结果记录于《软件测试报告（STR）》。

---

## 2 引用文档

表 1 引用文档

| 序号 | 文件名称 | 用途 |
|---|---|---|
| 1 | 《`[测试大纲名称]`》 | 作为测试范围、测试项、测试方法和通过准则的直接追踪依据。 |
| 2 | 《`[设计方案名称]`》 | 作为系统功能、性能、安全性测试的依据。 |
| 3 | 《`[技术要求名称]`》 | 用于核对性能、硬件配置、集成、服务和交付类验收内容。 |
| 4 | 《`[需求规格说明名称]`》 | 用于细化页面入口、字段、按钮和业务规则。 |
| 5 | 《`[软件测试说明名称]`》 | 用于保持测试项编号、测试方法与通过准则一致。 |
| 6 | `[接口文档/部署手册/用户手册]` | `[用于接口调用、部署配置和操作步骤细化]` |

---

## 3 测试准备

### 3.1 服务器及网络环境

准备测试大纲要求的服务器、`[GPU/NPU/加速卡]`、网卡、硬盘、RAID、高速网络交换机、配电、接地和综合布线环境；现场设备应处于可检查和可操作状态，相关设备清单、规格资料和证明材料齐全。

### 3.2 软件及模型环境

准备 `[操作系统]`、`[SDK 运行时]`、`[推理引擎]`、`[Java/Python/Golang SDK]`、`[Notebook/JupyterLab 环境]`，以及性能测试所需 `[模型名称/版本/精度]` 和 `[量化/蒸馏版本]`。

### 3.3 账号与测试数据

准备系统管理员、`[开发人员]`、普通用户等账号和必要的组织/权限数据；准备 `[多格式文档、OCR 扫描件、训练数据集、知识库问答数据、OpenAPI 定义、外部 API/数据库联调数据]` 以及异常/边界测试数据。

### 3.4 综合保障资料

准备培训记录、质保与售后承诺、设备/材料/施工资料、自主可控证明、保密制度及记录、网络安全检测/自评资料、出厂及现场验收资料、移交资料、项目进度记录和交付清单。

---

## 4 测试细则说明

### 4.1 用例编制原则

软件功能测试优先依据原型写到页面入口、字段、按钮和结果核验级；原型未提供明确入口但测试大纲/需求明确的能力，以可执行的接口、配置、资料或运行结果验证方式编写。配套服务器及综合保障类测试采用现场检查、命令/管理界面核验、资料审查和抽样验证方式。

功能测试层级按《需求规格说明》的实际结构组织：

- 默认：模块 → 功能项；
- 有子系统：子系统 → 模块 → 功能项；
- 有子模块：模块 → 子模块 → 功能项。

功能项作为最小测试对象，每个功能项下可按正常流程、边界条件和异常/越权场景拆分为多条用例。

### 4.2 追踪关系

每条用例追踪到《需求规格说明》的条目编号和功能项名称，例如“需求规格说明书：`[SRS-3.2.2.1]` `[精度支持]`”。用例标识在全文唯一，并与第 6 章“测试大纲覆盖关系”保持一致。

功能类用例在模块层级对应《软件测试说明》第 11.1 节正向追踪表：同一功能模块下的用例归并到该模块的功能模块标识（如 `[ZSXT-DCSL]`），模块名称填模块名，需求侧对应《需求规格说明》三级章节；其余类别按测试项标识逐行对应。

用例标识直接采用测试项标识，与《软件测试说明》一致，如 `[系统标识]-GN-[模块代码]-[功能代码]`；同一测试项需扩展多条用例时，在标识后追加两位序号区分。测试项标识规则与《软件测试说明》一致：功能测试项为 `[系统标识]-GN-[模块代码]-[功能代码]`（功能代码套用《需求规格说明》功能短名），其余类别测试项为 `[系统标识]-[类别]-[三位序号]`；类别代码：`GN` 功能、`XN` 性能、`JK` 接口、`AQBM` 安全保密、`KKX` 可靠性、`KWHX` 可维护性、`YYX` 易用性、`PTSS` 配套设施、`JCJF` 集成交付、`QTX` 齐套。

### 4.3 结果判定

全部关键步骤满足期望结果和评估标准时判定“通过”；任一关键步骤不满足时判定“不通过”；因测试环境、资料缺失或依赖条件不具备无法继续执行时记录为“阻塞/未执行”，不得替代功能或验收结论。

---

## 5 测试用例

本章按“功能测试 → 性能测试 → 接口测试 → 安全保密测试 → 可靠性测试 → 可维护性测试 → 易用性测试 → 配套设施与部署检查 → 集成、安全与交付检查 → 齐套性检查”的顺序编排，与测试大纲目录一致。

> 每个用例的“用例信息、操作步骤、结果记录”合并为一张 HTML 表格，以支持单元格合并。复制用例时须保持表格块连续，表内不要插入空行，表号单独成行置于表格上方。操作步骤不设序号列，全部操作以“1.、2.、3.”段落写入同一单元格；期望结果只写本功能最关键的一条结果；截图行仅预留填写空间，不放占位符。

> **章节扩展规则（编写时参考，交付前删除）**：本章子章节按《测试大纲》《软件测试说明》中的测试项逐项展开，大纲/说明有几个测试项就建几个对应层级的标题并各配一张用例表，表号与用例标识末位序号顺延；不得把多个测试项合并到一张表。功能测试按“模块（`####`）→ 功能项（`#####`）”建标题；性能、接口、安全保密、可靠性、可维护性、易用性、配套设施与部署检查、集成与交付、齐套性按各自的测试项或检查项直接建 `####` 级标题，不再套一层“性能测试”以外的分组。模板下文的单个子章节仅为示例，实际编写时按上述规则增删。

### 5.1 功能测试

#### 5.1.1 `[模块 1 名称]`

##### 5.1.1.1 `[功能项 1 名称]`

表 2 `[测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-GN-[模块代码]-[功能代码]</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[验证该功能在正常、边界或异常条件下的处理能力。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x.x.1] [功能项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [环境、账号、权限、数据、依赖服务等准备条件]<br>2. [初始化状态或前置操作]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：测试步骤全部执行完成，结果已记录。<br>异常终止条件：测试环境、依赖服务或基础数据异常，导致用例无法继续执行。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. [登录系统，进入功能入口，确认页面元素与权限]<br>2. [填写必填项，执行正常业务流程]<br>3. [构造边界数据或异常输入，提交]<br>4. [使用无权限角色或非法参数访问]</td><td colspan="2">[填写本功能最关键的一条期望结果，例如“业务处理成功，数据保存正确，状态同步更新”。]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

##### 5.1.1.2 `[功能项 2 名称]`

表 3 `[测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-GN-[模块代码]-[功能代码2]</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[填写]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x.x.2] [功能项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">[填写]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：测试步骤全部执行完成，结果已记录。<br>异常终止条件：测试环境、依赖服务或基础数据异常，导致用例无法继续执行。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. [填写操作]<br>2. [填写操作]</td><td colspan="2">[填写本功能最关键的一条期望结果]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.2 性能测试

#### 5.2.1 `[性能测试项名称]`

表 4 `[性能测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[性能测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-XN-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[验证在规定负载、数据规模和输入输出条件下，性能指标满足技术要求。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [性能测试项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [软硬件、网络、驱动和推理引擎按技术要求部署]<br>2. [模型/服务已部署并可调用]<br>3. [测试期间无无关高负载任务]<br>4. [性能脚本可固定输入输出长度并记录原始指标]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：测试步骤全部执行完成，结果已记录。<br>异常终止条件：出现无关高负载、模型/精度/输入输出长度与规定不一致、驱动或网络异常等影响结果可比性的情况，停止本轮测试并重新准备环境。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 确认测试环境、账号权限、依赖服务、测试数据和性能脚本均已准备完成。<br>2. 记录服务器软硬件环境、模型版本、推理引擎和测试参数。<br>3. 按规定输入/输出长度执行单请求测试，重复多次采集吞吐量和首响应时延。<br>4. 按规定并发数执行负载测试，持续运行并采集总吞吐量、错误率和资源占用。</td><td colspan="2">[单请求吞吐量≥xx Token/s、首响应时延≤xx s，并发总吞吐量≥xx Token/s、错误率≤x%]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.3 接口测试

#### 5.3.1 `[接口名称]`（接口 a）

表 5 `[接口测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[接口测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-JK-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[验证接口在正常、参数异常、未授权及依赖故障场景下的请求处理与响应正确性。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [接口名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [接口文档已确认，被测服务与依赖服务可访问]<br>2. [准备合法鉴权凭证、非法/无鉴权凭证及多种参数组合]<br>3. [具备接口调用工具，可模拟依赖不可用或超时]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：测试步骤全部执行完成，结果已记录。<br>异常终止条件：被测服务或依赖服务不可用，导致用例无法继续执行。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 按接口文档构造合法请求并发送，核对响应报文与业务结果。<br>2. 发送缺必填项、类型错误、超长值等非法请求。<br>3. 使用无鉴权或错误鉴权凭证发送请求。<br>4. 模拟依赖服务不可用、超时或重复提交场景。</td><td colspan="2">[合法请求返回预期结果；非法与未授权请求返回约定错误码且不产生脏数据；依赖异常时按设计报错或降级，无进程崩溃]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.4 安全保密测试

#### 5.4.1 身份认证

表 6 `[安全保密测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[安全保密测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-AQBM-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[验证身份认证、权限控制、数据隔离、存储与传输加密、日志审计或保密入网等安全保密能力。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [安全保密测试项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [准备不同角色/权限的账号及测试数据]<br>2. [具备抓包或安全测试工具，可检查存储与传输加密]<br>3. [具备查看操作日志与审计记录的权限]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：测试步骤全部执行完成，结果已记录。<br>异常终止条件：账号、环境或工具异常，导致用例无法继续执行。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 使用正确/错误口令登录，验证认证结果与连续错误锁定策略。<br>2. 使用低权限角色访问高权限功能或接口。<br>3. 使用不同账号交叉查询对方数据。<br>4. 检查数据库/文件敏感字段与传输报文是否加密，检查操作日志与审计记录。</td><td colspan="2">[正确口令通过认证，错误口令按策略锁定；越权访问被拒绝并记录审计日志；多用户数据不可见不可操作；敏感数据为密文、无明文泄露；日志完整不可篡改且敏感信息脱敏]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.5 可靠性测试

#### 5.5.1 `[可靠性测试项名称]`

表 7 `[可靠性测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[可靠性测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-KKX-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[验证系统在异常或故障场景下的提示、恢复和数据保持能力。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [可靠性测试项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [系统业务正常]<br>2. [准备可持续操作的业务页面和测试数据]<br>3. [允许在测试环境模拟网络中断或服务异常]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：测试步骤全部执行完成，结果已记录。<br>异常终止条件：故障无法按测试要求恢复，或环境损坏导致无法继续执行。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 执行业务操作，确认系统处于正常运行状态。<br>2. 模拟网络中断、服务异常或非正常退出。<br>3. 恢复网络或服务，继续执行原业务操作。<br>4. 核对恢复前后的业务数据和状态。</td><td colspan="2">[系统异常时给出明确提示且不崩溃，恢复后自动重连≤xx s，业务可继续，已提交数据不丢失]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.6 可维护性测试

#### 5.6.1 `[可维护性测试项名称]`

表 8 `[可维护性测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[可维护性测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-KWHX-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[验证日志、配置、升级回滚、备份恢复或文档的可维护性。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [可维护性测试项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [提供纳入检查范围的源代码、配置或运行环境]<br>2. [准备静态检查工具或管理权限]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：检查步骤全部执行完成，结果已记录。<br>异常终止条件：检查对象或工具不可用，导致无法继续检查。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 确认检查对象、版本和范围。<br>2. 检查日志、诊断信息、配置说明和操作手册。<br>3. 执行升级、回滚、备份或恢复操作。<br>4. 记录检查结果和不符合项。</td><td colspan="2">[日志可定位问题，配置可修改可回退，升级/回滚成功且数据完整，文档完整可执行]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.7 易用性测试

#### 5.7.1 `[易用性测试项名称]`

表 9 `[易用性测试用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[易用性测试用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-YYX-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[验证界面布局、操作提示、输入校验和错误提示的易用性。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [易用性测试项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [准备管理员及普通用户账号]<br>2. [主流浏览器可访问系统]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：检查步骤全部执行完成，结果已记录。<br>异常终止条件：页面无法访问或环境异常，导致无法继续检查。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 遍历主要页面，检查布局、术语和操作入口。<br>2. 检查输入框提示、必填标识和格式说明。<br>3. 输入非法、超长或格式错误数据并提交。<br>4. 触发权限不足、接口异常等错误场景。</td><td colspan="2">[界面布局简洁一致、入口可达，输入校验和错误提示清晰可理解，不暴露内部堆栈或编码]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键测试步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.8 配套设施与部署检查

#### 5.8.1 `[硬件检查项名称]`

表 10 `[硬件检查用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[硬件检查用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-PTSS-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[检查服务器、CPU、内存、加速卡、网卡、硬盘、RAID、交换机或操作系统配置及自主可控情况。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [硬件检查项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. 被检设备已到货/安装并处于可检查状态；<br>2. 设备清单、产品规格/合格证明、配置资料齐全；<br>3. 具备登录 BMC、操作系统、设备管理界面或交换机管理面的必要权限。</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：检查步骤全部执行完成，结果已记录。<br>异常终止条件：设备不可访问或资料缺失，导致无法继续检查。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 核对设备清单、型号、数量和安装上架情况。<br>2. 登录 BMC、操作系统或设备管理界面，查看硬件配置。<br>3. 核对操作系统授权、版本及自主可控证明。<br>4. 记录检查结果并留存配置命令输出或管理界面记录。</td><td colspan="2">[服务器、CPU、内存、加速卡、网卡、硬盘、RAID、交换机配置达到技术要求，操作系统授权有效并满足自主可控要求]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键检查步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.9 集成、安全与交付检查

#### 5.9.1 安装调试与系统集成

表 11 `[集成与交付检查用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[集成与交付检查用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-JCJF-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[检查安装调试与系统集成、综合布线/供配电/接地、保密与入网、交付移交与售后等情况。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [检查项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [系统已按部署手册完成安装与配置]<br>2. [移交文档、合同与交付清单齐全]<br>3. [具备现场检查与系统演示的条件]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：检查步骤全部执行完成，结果已记录。<br>异常终止条件：系统未安装完成或资料缺失，导致无法继续检查。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 按部署手册执行安装、配置与联调，演示核心业务流程。<br>2. 现场检查综合布线、供配电与接地情况。<br>3. 审查保密措施与网络接入合规性。<br>4. 对照合同审查移交手续与售后安排。</td><td colspan="2">[安装成功，系统集成运行正常；布线供电符合施工与安全要求；符合保密与入网要求；移交手续完整，售后条款明确可执行]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键检查步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

### 5.10 齐套性检查

齐套性检查采用审查方法，对照合同、技术要求和交付清单，在测试准备阶段预检、交付阶段正式检查，逐项核查交付资料的完整性、一致性与有效性。

#### 5.10.1 交付文档齐套性

表 12 `[齐套性检查用例名称]`

<table border="1" cellspacing="0" cellpadding="4" style="border-collapse:collapse;width:100%">
<colgroup><col style="width:22%"><col style="width:26%"><col style="width:16%"><col style="width:36%"></colgroup>
<tr><th style="text-align:left">测试用例名称</th><td>[齐套性检查用例名称]</td><th style="text-align:left">用例标识</th><td>[系统标识]-QTX-001</td></tr>
<tr><th style="text-align:left">用例说明</th><td colspan="3">[检查交付文档、证明材料、软件授权与物料、介质与实物、交付清单一致性等齐套性。]</td></tr>
<tr><th style="text-align:left">追踪关系</th><td colspan="3">需求规格说明书：[SRS-3.x] [齐套性检查项名称]</td></tr>
<tr><th style="text-align:left">前提和约束（包括初始化要求）</th><td colspan="3">1. [交付清单、合同与技术要求文件齐全]<br>2. [交付物已到位，可供清点与审查]</td></tr>
<tr><th style="text-align:left">终止条件</th><td colspan="3">正常终止条件：检查步骤全部执行完成，结果已记录。<br>异常终止条件：交付清单或交付物缺失，导致无法继续检查。</td></tr>
<tr><th colspan="4" style="text-align:left">操作步骤</th></tr>
<tr><th colspan="2" style="text-align:left">输入及操作说明</th><th colspan="2" style="text-align:left">期望结果</th></tr>
<tr><td colspan="2">1. 对照交付清单逐项清点文档种类、数量与版本。<br>2. 审查产品合格证明、自主可控证明、安全检测报告等证明材料。<br>3. 审查软件授权文件与物料清单，核对授权范围。<br>4. 清点介质与实物，抽查清单条目与实物、文档的对应关系。</td><td colspan="2">[文档齐全、版本一致、签署完整；证明材料齐全且在有效期内；授权有效、清单完整一致；介质可读、标签唯一、账物一致；无缺项多项，差异已说明]</td></tr>
<tr><th style="text-align:left">评估标准</th><td colspan="3">本测试用例的全部关键检查步骤均满足期望结果与评估标准时，标志本用例为“通过”；否则为“不通过”。</td></tr>
<tr><th style="text-align:left">测试结论</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试人员</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">测试日期</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">备注</th><td colspan="3"></td></tr>
<tr><th style="text-align:left">截图</th><td colspan="3" style="height:150px"></td></tr>
</table>

> 按模块、功能项或检查项复制上述用例块；每个用例使用独立表号，表号连续编排。功能项下存在多条用例时，可继续增加 `表 5-x`。

---

## 6 测试大纲覆盖关系

表 13 测试大纲覆盖关系

| 序号 | 测试大纲编号 | 测试大纲测试项 | 对应测试用例 | 覆盖状态 |
|---|---|---|---|---|
| 1 | `[5.1.1.1]` | `[测试项名称]` | `[用例标识]` `[用例名称]` | `[已覆盖/部分覆盖/未覆盖]` |
| 2 | `[5.1.1.2]` | `[测试项名称]` | `[用例标识]` `[用例名称]` | `[已覆盖/部分覆盖/未覆盖]` |
| 3 | `[5.2.1]` | `[测试项名称]` | `[用例标识]` `[用例名称]` | `[已覆盖/部分覆盖/未覆盖]` |

> 覆盖状态为“部分覆盖”或“未覆盖”时，应在备注中说明原因、风险及后续安排。

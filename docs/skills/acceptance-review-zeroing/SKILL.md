---
name: acceptance-review-zeroing
description: TT33 验收意见归零。汇总项目验收阶段形成的验收意见，逐条判定采纳或不采纳；对采纳项做影响分析、修改文档副本并回填修订记录；输出《验收意见归零报告》待确认版与终版，以及修改版文档。用于验收后整改与归零核查，不代替验收方确认，不编造验证结果。
outputs: multiple
inputs:
  - key: review_comments
    title: 验收意见清单或含意见跟踪表的会议纪要
    required: true
    accept: [docx, xlsx, pdf, md, txt]
    source: upload
    description: 按内容识别，文件名叫什么不影响；必须含「验收意见跟踪表」或「问题跟踪报表」类表格。
  - key: target_docs
    title: 被整改验收文档
    required: true
    accept: [docx]
    source: upstream
    from: [TT31]
    description: 需要整改的文档，必须包含文档内的修订记录表（版本/日期/章节/修订人/修改依据及内容）。
  - key: extra_docs
    title: 其他需整改文档
    required: false
    accept: [docx]
    source: optional
    description: 验收意见涉及的其他 docx；没有可不传。
  - key: review_record
    title: 验收记录或会议纪要
    required: false
    accept: [docx, pdf, md, txt]
    source: optional
    description: 验收时间、地点、主持/参会人、验收结论，用于报告概况。
  - key: basis_docs
    title: 整改依据文档
    required: false
    accept: [docx, pdf, md, txt]
    source: optional
    description: 基线、接口文档、上位规范等，用于扩大影响分析的可核对范围。
---

# 验收意见归零

把一次验收的意见逐条落到台账：判定采纳或不采纳，采纳的做影响分析、改文档副本、补修订记录，不采纳的写清澄清理由；最后出一份可核对、可追溯的归零报告和修改版文档。

## TT33 平台约定

- 本技能固定用于 TT33 验收意见归零，`review_type` 使用 `验收评审`。
- `target_docs` 默认由平台从 TT31 研制总结报告带入；验收意见还涉及其他 docx 时，用 `extra_docs` 上传。
- `review_comments` 必传，支持 docx/xlsx/pdf/md/txt；必须是验收意见跟踪表或含跟踪表的会议纪要。
- `review_record`、`basis_docs` 可选；如上传 docx，请确认不是被整改文档。
- 产出必须包含：验收意见归零报告待确认版 V0.x、终版 V1.0、实际修改的 docx 副本；只写 `output/`。
- 报告名称固定为《验收意见归零报告》，输出文件：
  - `01a-<项目>-验收意见归零报告（待确认版）V0.x.docx`
  - `01b-<项目>-验收意见归零报告（终版）V1.0.docx`
  - `02-<文档名>-Vx.y.docx`
- 平台模式下不提问、不等待确认；缺输入按契约提示上传，不编造验证结论、签字和确认人。
## 一、适用边界

- 输入是**已形成的验收意见**（跟踪表/问题表），技能负责汇总、判定、整改、成文，不重新组织验收。
- 只改文档副本，**原文档不动**；只改意见涉及的章节，不做润色、不改格式、不动目录。
- 改不动、定位不到、需要新增中间编号章节的，保留原样并标「未关闭」，不假装已改。
- 不编造提出人、验证结论、修订人、确认人；输入没有就写「待填/待确认」。
- 不代替验收方确认，不代替签字。
- **不从会议纪要正文抽取意见**：只读表格，不读叙述文字。

## 二、工作流

### 第 1 步 · 输入验收

```bash
python scripts/scan_intake.py --inputs "inputs" --out "output" \
  --project "<项目名称>" --review-name "<验收名称>" \
  --review-type "验收评审" --round "<轮次>"
```

按**表头关键词**识别意见源（序号/编号 + 意见内容/问题描述 + 提出人/责任人/状态），不认文件名；被整改验收文档取可解析的 docx 并探测其修订记录表与版本号（权威来源＝修订记录末行）。

产出 `output/intake.md`（资料核对表）、`intake.json`、`ledger.json`。

**阻断条件**（退出码 2，不产出半成品）：无意见源；无被整改验收文档；被整改验收文档缺修订记录表。其余缺失只提示、不阻断。

> 更细的识别与列映射规则见 `references/intake-rules.md`。

### 第 2 步 · 逐条判定（二选一）

在 `ledger.json` 的每条 `items[]` 上填 `disposition`：

| 判定 | 适用 | 后续 |
|---|---|---|
| `采纳` | 意见成立，需改文档 | 影响分析 → 整改 → 归零 |
| `不采纳` | 不成立或无法落实 | 写 `not_adopt_reason` + `basis` |

`not_adopt_reason` 必须是五类之一：`资料不足`、`表述歧义`、`超出范围`、`原文已覆盖`、`不成立`，并写具体情形；`basis` 填可核对依据（章节条款原文或缺失资料清单）。

**定位失败要分开判**：条款根本不存在→不采纳（超出范围）；条款存在但工具改不了→**采纳**并标「待人工实施」，仍为未关闭。

### 第 3 步 · 影响分析

对每条采纳项填 `impacts[]`（一意见可多条）：`doc_id`、`orig_section`、`new_section`、`change_type`、`issue`、`action`。

- 范围只限已上传文档；超出写「可能影响，但相关文档未提供」，不臆测。
- `change_type` 取：段内改写 / 表格改值 / 段后追加 / 新增章节 / 删除内容。
- **新增章节**必须写全新章节号（同级最大号+1）、标题与正文全文——确认后原样落文档。
- 同时按 `references/docx-editing.md` 生成 `edits.json`，每条带 `item` 和 `section`。

### 第 4 步 · 出待确认版报告

```bash
python scripts/build_report.py "output/ledger.json" \
  "output/01a-<项目>-验收意见归零报告（待确认版）V0.1.docx" --stage pending
```

此版全部意见为「未关闭」，结论固定「未归零：整改方案待确认、待实施」。

### 第 5 步 · 人工确认

用户确认整改方案或逐条提出修改；有修改就改台账、重出报告并升 V0.x。确认后台账冻结，后续任何改动需重新确认并升报告版本。

### 第 6 步 · 修改文档并升版

```bash
python scripts/revise_docx.py \
  --input "inputs/<原文档>.docx" \
  --output "output/02-<原文档名去掉旧版本>-Vx.y.docx" \
  --edits "output/edits.json" --state "output/.state.json"
```

- 版本按台账：`Vx.y` 升小版本，字母版进一位（Z→AA），日期型加「修订N」。
- 只改白名单章节；白名单外出现变化即**越界退出（码 3）且不写文件**。
- 有跳过条目退出码 4：对应意见一律标未关闭，不许写成已改。
- 未发生实际修改的文档**不升版、不产出新文件**。

### 第 7 步 · 回填修订记录

```bash
python scripts/revision_record.py --file "output/02-...-Vx.y.docx" \
  --version auto --old-version "V1.2" --date "<执行日>" \
  --sections "<章节号 章节名>、<章节号 章节名>" \
  --editor "待填" --basis "根据《<验收名称>意见》第N条修改"
```

- `--version auto` 按 `--old-version` 自动递增（V1.2→V1.3、A版→B版、Z版→AA版、日期型加「修订N」）；也可直接写死版本号。
- 先加 `--dry-run` 看识别到的是不是修订记录表、列映射对不对，再正式执行。
- 一行聚合多章节，顿号分隔；新增章节在章节名后标「（新增）」。
- 「修改依据及内容」只写依据，不写改动摘要；验收名称不可省，编号有则带。
- 定位不到修订记录表退出码 2，对应意见标未关闭，绝不往其它表格里写。
- `--old-version` 用于同步封面与页眉页脚的版本号。

### 第 8 步 · 回填台账

```bash
python scripts/finalize_ledger.py "output/ledger.json" \
  --changed "D1=Vx.y=/abs/output/02-....docx" \
  [--manual "R-05=人工修改 3.2.6"] \
  --confirmed --date "<执行日>"
```

按判据自动计算关闭状态与结论：采纳项需方案确认 + 修改全部应用 + 文档升版 + 修订记录已回填；不采纳项需方案确认 + 理由属五类 + 依据非空。人工实施、脚本改不了的条目用 `--manual` 写明实施位置，否则一律未关闭。

### 第 9 步 · 出终版报告并自检

```bash
python scripts/build_report.py "output/ledger.json" \
  "output/01b-<项目>-验收意见归零报告（终版）V1.0.docx" --stage final
python scripts/verify_consistency.py "output/ledger.json" --stage final
```

自检不通过（退出码 1）不得交付：编号重复、状态与理由不一致、修订记录漏章节、结论与未关闭数矛盾，都会被抓出来。

## 三、关闭判据与归零结论

| 类型 | 关闭条件（缺一即未关闭） |
|---|---|
| 采纳 | 影响分析明确到文档+章节；修改已应用；越界校验通过；修订记录已回填；方案已经确认 |
| 不采纳 | 原因属五类且具体；依据可核对；方案已经确认 |

**归零结论只有两个值**：`已归零` / `未归零`。禁止「基本归零」「有条件归零」。

## 四、红线

不编造提出人/验证结论/修订人/确认人 · 不改写意见原文 · 不覆盖原文档 · 不把「改不了」写成已关闭 · 不把「资料不足」写成「原文已覆盖」 · 不越过意见涉及章节做任何润色 · 不新增中间编号章节（一律转人工）

## 五、交付自查

- [ ] 意见条数与输入一致，编号唯一
- [ ] 每条都有处理方式、依据、关闭状态、责任人
- [ ] 采纳项均有影响分析与修订记录支撑
- [ ] 报告章节与修订记录章节互相覆盖
- [ ] 未升版文档已在版本对照表注明原因
- [ ] `revise_docx.py` 无 skipped、无越界
- [ ] `verify_consistency.py` 通过
- [ ] 无 TODO / 待补 / xxx 占位

## 六、输出文件

```
output/
  01a-<项目>-验收意见归零报告（待确认版）V0.x.docx
  01b-<项目>-验收意见归零报告（终版）V1.0.docx
  02-<文档名>-Vx.y.docx        仅实际修改的文档
  ledger.json  intake.md  intake.json  verify.json  qa.md
```

`qa.md` 记录：输入来源与识别结果、补编号情况、逐条修改对应的 edits、未关闭项、未自动修改的原因与假设。

## 七、参考

- `references/intake-rules.md` — 识别、列映射、版本规则、阻断条件
- `references/docx-editing.md` — edits.json 操作、锚点选择、越界校验
- `references/report-spec.md` — 报告结构、两版差异、表格列宽
- `references/ledger-schema.md` — ledger.json 全字段说明

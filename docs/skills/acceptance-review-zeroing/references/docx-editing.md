# edits.json 与文档修改规则

## 一、支持的操作

```json
[
  {"op":"replace_text","find":"原文","replace":"新文","all":false,"section":"3.2.5 考试安排","item":"R-01"},
  {"op":"replace_paragraph","anchor":"唯一识别文字","text":"整段新内容","item":"R-02"},
  {"op":"insert_after","anchor":"唯一识别文字","text":"第一段\n第二段","section":"3.2.5 考试安排","item":"R-03"},
  {"op":"append_section","anchor":"3.2.5 考试安排","title":"3.2.6 异常处理","body":["第一段","第二段"],"item":"R-04"},
  {"op":"set_cell","table":3,"row":2,"col":1,"text":"新值","item":"R-05"},
  {"op":"append_table_row","table":3,"cells":["A","B","C"],"item":"R-06"}
]
```

字段说明：

- `section`：白名单章节（章节号+名称）。`replace_text` 用它限定搜索范围；所有操作都用它参与越界校验。
- `anchor`：唯一的识别文字，禁止用「在线考试」这类到处出现的短词。
- `item`：意见编号，写进 `.edits.json` 日志，供回填台账时定位成败。

## 二、锚点选择

| 操作 | 锚点应选 |
|---|---|
| `replace_text` | 不需要锚点，但 `find` 必须够长且唯一；跨格式段落会丢失段内格式，只改短句 |
| `replace_paragraph` | 目标段落里的一段唯一文字；锚点是标题时脚本拒绝执行 |
| `insert_after` | 目标段落的一段唯一文字（插在它后面） |
| `append_section` | **上一节标题**；新章节追加到该节同级末尾，不在中间插号 |
| `set_cell` | 不需要锚点，用表格序号+行列 |
| `append_table_row` | 不需要锚点，复制最后一行格式 |

## 三、执行与校验

```bash
python scripts/revise_docx.py --input a.docx --output b.docx \
  --edits edits.json --state output/.state.json [--dry-run]
```

| 退出码 | 含义 | 处理 |
|---|---|---|
| 0 | 全部应用且无越界 | 继续 |
| 2 | 输出路径等于输入 | 改输出名 |
| 3 | 有越界（**未写文件**） | 调整 `section`/锚点后重跑 |
| 4 | 有跳过条目（已写文件） | 对应意见标未关闭，修正锚点后重跑 |

越界判定：修改前后按「最近一级标题」聚合正文，白名单章节之外出现内容变化、章节新增或缺席，即判越界。

`--state` 记录输入哈希，重复执行同一输入会自动跳过，避免二次升版。

## 四、新增章节的硬约束

1. 只在**同级末尾追加**（同级最大号+1），不做中间插号与编号重排；
2. 标题样式复制同级章节标题，正文样式复制本节正文；
3. 正文内容必须来自归零报告里已确认的文字，执行时不得现写技术内容；
4. 插入后目录需在 Word 中更新（脚本已置 `updateFields`），静态目录需人工更新。

## 五、修订记录

```bash
python scripts/revision_record.py --file b.docx --version auto --old-version V1.2 \
  --date 2026-12-13 --sections "3.1 用户管理、3.2.5 考试安排" --editor 待填 \
  --basis "根据《需求验收意见》第3条修改"
```

- 先加 `--dry-run` 确认定位到的是修订记录表、列映射正确。
- `--version auto` 按 `--old-version` 自动递增：V1.2→V1.3、A版→B版、Z版→AA版、日期型加「修订N」；无法识别时退出码 5。
- 一行聚合多章节，顿号分隔，新增章节标「（新增）」。
- 「修改依据及内容」只写依据，不写改动摘要。
- 修订人无依据时填「待填」，不猜人名。
- 日期填执行日；`--old-version` 同时用于同步封面与页眉页脚版本号（带边界匹配，不会误伤 V1.2.1）。
- 找不到修订记录表退出码 2 —— 绝不能往其它表格里写。

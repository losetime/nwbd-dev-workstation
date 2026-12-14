# ledger.json 字段说明

台账是整条流程的唯一数据源：报告、修改、校验都从它读取。由 `scan_intake.py` 生成，人工补判定与影响分析，`finalize_ledger.py` 回填结果。

```json
{
  "schema_version": "1.0",
  "review": {
    "project": "课程考核管理系统",
    "name": "需求验收",
    "type": "需求验收",
    "round": "第1轮",
    "time": "2026-12-10",
    "place": "三楼会议室",
    "host": "王主任",
    "attendees": "王主任、李工、张工",
    "object": "被验收文档清单",
    "baseline": "文档名 V1.2",
    "conclusion": "原则通过，按意见修改后复核",
    "company": ""
  },
  "target_docs": [{
    "id": "D1",
    "name": "课程考核管理系统-软件需求规格说明书-V1.2.docx",
    "path": "…/inputs/….docx",
    "version": "V1.2",
    "version_source": "修订记录表末行",
    "revision_table": {"table": 0, "header_row": 0, "header": ["版本","日期","章节","修订人","修改依据及内容"], "rows": 2},
    "new_version": "V1.3",
    "new_path": "…/output/02-…-V1.3.docx",
    "changed": true,
    "revision_done": true,
    "result": "已升版 V1.3 并回填修订记录"
  }],
  "items": [{
    "no": "R-01",
    "source_no": "1",
    "platform_no": false,
    "duplicates": 1,
    "conflict": "",
    "proposer": "王主任",
    "category": "必须修改",
    "content": "意见原文，不改写",
    "disposition": "采纳",
    "not_adopt_reason": "",
    "basis": "",
    "impacts": [{
      "doc_id": "D1",
      "orig_section": "3.2.5 考试安排",
      "new_section": "3.2.5 考试安排",
      "change_type": "段后追加",
      "issue": "现状问题",
      "action": "整改内容"
    }],
    "evidence": "实际修改位置",
    "verification": "自查通过（2026-12-13）；方案确认（2026-12-13）",
    "owner": "李工",
    "status": "已关闭",
    "open_reason": "",
    "confirmed": true,
    "source_file": "…纪要.docx",
    "source_table": 0,
    "raw_status": "待整改",
    "raw_reply": ""
  }],
  "confirmation": {"confirmed": true, "date": "2026-12-13", "note": ""},
  "report": {"pending_version": "V0.1", "final_version": "V1.0", "date": "2026-12-13"},
  "conclusion": "已归零：全部 4 条意见均已关闭。",
  "attachments": ["课程考核管理系统需求验收会议纪要.docx"]
}
```

## 字段约束

| 字段 | 取值 |
|---|---|
| `disposition` | `采纳` / `不采纳`，二值 |
| `not_adopt_reason` | 资料不足 / 表述歧义 / 超出范围 / 原文已覆盖 / 不成立 |
| `status` | `已关闭` / `未关闭`，与 `disposition` 正交 |
| `change_type` | 段内改写 / 表格改值 / 段后追加 / 新增章节 / 删除内容 |
| `doc_id` | 必须存在于 `target_docs` |
| `open_reason` | 未关闭时必填，写明缺哪一项 |
| `evidence` | 采纳项已关闭时必填，指向实际修改位置 |

## 不变式

1. 编号唯一；补编号的 `platform_no=true`。
2. `disposition` 为采纳 ⇒ `impacts` 非空（除非明确标待定位并保持未关闭）。
3. `status=已关闭` 且采纳 ⇒ 对应文档 `changed=true`、`revision_done=true`，章节出现在修订记录中。
4. `confirmation.confirmed=false` ⇒ 全部 `未关闭`。
5. `conclusion` 与未关闭数一致：0 条只能写「已归零」，否则只能写「未归零」。

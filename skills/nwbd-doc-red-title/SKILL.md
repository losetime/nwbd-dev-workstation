---
name: nwbd-doc-red-title
description: 写文档的示例技能：把 Markdown 转成 Word（.docx），所有标题统一红色（C00000），正文黑色。当用户要求写文档、报告、说明、方案，并希望标题有统一配色时使用。
---

# 文档标题标红

把内容写成普通 Markdown，再用脚本转成 Word；脚本会把标题统一标红，正文保持黑色。

## 用法

1. 先写一份 Markdown 草稿（`#` / `##` / `###` 是标题，`- ` 是项目符号）：

   ```markdown
   # 需求规格说明书

   ## 1. 背景

   这里是正文。

   ## 2. 范围

   - 第一条
   - 第二条
   ```

2. 转成 Word：

   ```powershell
   python scripts/make_doc.py 草稿.md 需求规格说明书.docx
   ```

   ```bash
   python3 scripts/make_doc.py 草稿.md 需求规格说明书.docx
   ```

3. 告诉用户生成的 `.docx` 路径；需要归档到研发工作台时，用工作台脚本 `upload` 上传。

## 规则

- 标题（`#`、`##`、`###`）由脚本统一设为红色 `#C00000`，不要在 Markdown 里手动加颜色。
- 正文黑色，段落间距与行距由脚本统一。
- 不要生成空文档或占位内容；文档内容必须来自任务要求或用户提供的信息。
- 只依赖 Python 3 标准库，不需要安装 python-docx。

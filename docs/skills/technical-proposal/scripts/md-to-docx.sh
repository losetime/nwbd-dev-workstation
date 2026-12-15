#!/usr/bin/env bash
# 将总体技术方案 Markdown 转换为 Word(.docx)文档。
#
# 用法:
#   ./md-to-docx.sh <input.md> [output.docx] [reference.docx]
#
# 依赖:pandoc (https://pandoc.org/installing.html)
#   macOS:  brew install pandoc
#   Linux:  sudo apt install pandoc
#
set -euo pipefail

INPUT_FILE="${1:-}"
OUTPUT_FILE="${2:-}"
REFERENCE_DOC="${3:-}"

if [[ -z "$INPUT_FILE" ]]; then
    echo "用法: $0 <input.md> [output.docx] [reference.docx]" >&2
    exit 1
fi

if ! command -v pandoc >/dev/null 2>&1; then
    echo "错误: 未找到 pandoc。请安装: https://pandoc.org/installing.html" >&2
    exit 1
fi

if [[ ! -f "$INPUT_FILE" ]]; then
    echo "错误: 输入文件不存在: $INPUT_FILE" >&2
    exit 1
fi

if [[ -z "$OUTPUT_FILE" ]]; then
    OUTPUT_FILE="${INPUT_FILE%.md}.docx"
fi

WORK_DIR="$(dirname "$INPUT_FILE")"
INPUT_NAME="$(basename "$INPUT_FILE")"

# 切换到输入文件目录,让相对图片路径能被 pandoc 解析
cd "$WORK_DIR"

PANDOC_ARGS=(-f markdown -t docx -o "$OUTPUT_FILE")

if [[ -n "$REFERENCE_DOC" && -f "$REFERENCE_DOC" ]]; then
    PANDOC_ARGS+=(--reference-doc "$REFERENCE_DOC")
    echo "使用样式模板: $REFERENCE_DOC"
fi

echo "转换中: $INPUT_NAME -> $OUTPUT_FILE"
pandoc "${PANDOC_ARGS[@]}" "$INPUT_NAME"

echo "完成: $OUTPUT_FILE"
echo "提示: 图片占位符需后续在 Word 中手动补图。"

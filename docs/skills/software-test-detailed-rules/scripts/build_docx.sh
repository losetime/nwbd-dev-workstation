#!/usr/bin/env bash
# 把 Markdown 转成 Word；图片按输入文件所在目录的相对路径解析。
set -euo pipefail

INPUT="${1:-}"
OUTPUT="${2:-}"
if [[ -z "$INPUT" ]]; then
    echo "用法: $0 <input.md> [output.docx]" >&2
    exit 1
fi
if [[ ! -f "$INPUT" ]]; then
    echo "输入文件不存在: $INPUT" >&2
    exit 1
fi
if [[ -z "$OUTPUT" ]]; then
    OUTPUT="${INPUT%.md}.docx"
fi
if ! command -v pandoc >/dev/null 2>&1; then
    echo "未找到 pandoc" >&2
    exit 1
fi

DIR="$(cd "$(dirname "$INPUT")" && pwd)"
IN_NAME="$(basename "$INPUT")"
OUT_DIR="$(cd "$(dirname "$OUTPUT")" 2>/dev/null && pwd || true)"
if [[ -z "$OUT_DIR" ]]; then
    mkdir -p "$(dirname "$OUTPUT")"
    OUT_DIR="$(cd "$(dirname "$OUTPUT")" && pwd)"
fi
OUT_NAME="$(basename "$OUTPUT")"

cd "$DIR"
pandoc -f markdown -t docx --resource-path=. -o "$OUT_DIR/$OUT_NAME" "$IN_NAME"
echo "已生成: $OUT_DIR/$OUT_NAME"

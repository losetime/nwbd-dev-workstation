#!/usr/bin/env python3
"""把 Markdown 里的 ```dot 代码块渲染为 PNG 并替换为图片引用。

用法：
    python3 render_dot.py --doc path/to/doc.md --assets-dir assets

输出：
    - assets/diagram-01.png、diagram-02.png...
    - 原 Markdown 就地更新，dot 块替换为 ![图N](assets/diagram-NN.png)
    - 同目录 dot-render-report.json：成功/失败清单
"""

import argparse
import json
import os
import re
import subprocess
import sys

FENCE = re.compile(r"```dot\s*\n(.*?)```", re.S)
MERMAID = re.compile(r"```mermaid")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--doc", required=True)
    parser.add_argument("--assets-dir", default="assets")
    args = parser.parse_args()

    doc_path = os.path.abspath(args.doc)
    doc_dir = os.path.dirname(doc_path)
    assets_dir = os.path.join(doc_dir, args.assets_dir) if not os.path.isabs(args.assets_dir) else args.assets_dir
    os.makedirs(assets_dir, exist_ok=True)

    text = open(doc_path, encoding="utf-8").read()
    state = {"index": 0, "ok": [], "failed": []}

    def render(match):
        state["index"] += 1
        idx = state["index"]
        dot = match.group(1)
        base = f"diagram-{idx:02d}"
        dot_path = os.path.join(assets_dir, base + ".dot")
        png_path = os.path.join(assets_dir, base + ".png")
        open(dot_path, "w", encoding="utf-8").write(dot)
        cmd = [
            "dot", "-Tpng", "-Gdpi=200",
            "-Gfontname=Noto Sans CJK SC",
            "-Nfontname=Noto Sans CJK SC",
            "-Efontname=Noto Sans CJK SC",
            dot_path, "-o", png_path,
        ]
        try:
            proc = subprocess.run(cmd, capture_output=True, text=True, timeout=60)
        except Exception as exc:
            state["failed"].append({"index": idx, "error": str(exc)})
            return match.group(0)
        if proc.returncode != 0 or not os.path.exists(png_path):
            state["failed"].append({"index": idx, "error": (proc.stderr or "dot 渲染失败").strip()[:500]})
            return match.group(0)
        rel = os.path.relpath(png_path, doc_dir).replace("\\", "/")
        state["ok"].append({"index": idx, "image": rel, "dot": os.path.relpath(dot_path, doc_dir).replace("\\", "/")})
        return f"![图{idx}]({rel})"

    new_text = FENCE.sub(render, text)
    open(doc_path, "w", encoding="utf-8").write(new_text)

    mermaid_count = len(MERMAID.findall(new_text))
    report = {
        "ok": state["ok"],
        "failed": state["failed"],
        "mermaid_blocks": mermaid_count,
    }
    report_path = os.path.join(doc_dir, "dot-render-report.json")
    json.dump(report, open(report_path, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    print(json.dumps({"ok": len(state["ok"]), "failed": len(state["failed"]),
                      "mermaid_blocks": mermaid_count, "report": report_path}, ensure_ascii=False))
    if state["failed"] or mermaid_count:
        sys.exit(1)


if __name__ == "__main__":
    main()

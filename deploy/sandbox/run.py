#!/usr/local/bin/python3
"""沙箱执行入口：调用 OpenCode CLI 按技能包完成一次任务。

约定（与 runner 一致）：
  /workspace/PROMPT.md   任务说明（含执行规则）
  /workspace/NOTES.md    用户备注
  /workspace/inputs/     技能输入文件
  /workspace/output/     产出目录
  /workspace/result.json 结果（本脚本写）
"""

import json
import os
import pathlib
import subprocess
import sys

WORKSPACE = pathlib.Path("/workspace")
OUTPUT = WORKSPACE / "output"
RESULT = WORKSPACE / "result.json"
HOME = pathlib.Path(os.environ.get("HOME") or "/opt/sandbox")


def write_config(model: str, base: str) -> pathlib.Path:
    """按运行时模型名写 opencode 配置，模型名来自平台配置，不写死。"""
    config_dir = HOME / ".config" / "opencode"
    config_dir.mkdir(parents=True, exist_ok=True)
    config_path = config_dir / "opencode.json"
    config = {
        "$schema": "https://opencode.ai/config.json",
        "model": f"nwbd/{model}",
        "provider": {
            "nwbd": {
                "npm": "@ai-sdk/openai-compatible",
                "name": "NWBD Model Gateway",
                "options": {
                    "baseURL": base.rstrip("/") + "/openai/v1",
                    "apiKey": "{env:NWBD_MODEL_KEY}",
                },
                "models": {model: {"name": model}},
            }
        },
    }
    config_path.write_text(json.dumps(config, ensure_ascii=False, indent=2), encoding="utf-8")
    return config_path


def finish(status: str, message: str) -> None:
    payload = {
        "status": status,
        "message": message,
        "files": sorted(
            str(p.relative_to(OUTPUT)).replace(os.sep, "/")
            for p in OUTPUT.rglob("*")
            if p.is_file()
        )
        if OUTPUT.exists()
        else [],
    }
    RESULT.write_text(json.dumps(payload, ensure_ascii=False), encoding="utf-8")
    print(f"[sandbox] status={status} message={message}", flush=True)
    sys.exit(0)


def tail(text: str, limit: int = 4000) -> str:
    text = text.strip()
    return text if len(text) <= limit else "…" + text[-limit:]


def harvest_work() -> list:
    """技能脚本常先把成品写在 work/，这里把交付文件收进 output/。"""
    work = WORKSPACE / "work"
    if not work.exists():
        return []
    got = []
    for path in work.rglob("*"):
        if not path.is_file():
            continue
        ext = path.suffix.lower()
        if ext not in {".pptx", ".docx", ".pdf", ".xlsx"} and path.name.lower() != "qa.md":
            continue
        target = OUTPUT / path.name
        if target.exists() and target.stat().st_size >= path.stat().st_size:
            continue
        target.write_bytes(path.read_bytes())
        got.append(target)
    return got


def main() -> None:
    model = (os.environ.get("NWBD_MODEL_NAME") or "").strip()
    base = (os.environ.get("NWBD_MODEL_BASE") or "").strip()
    skill = (os.environ.get("NWBD_SKILL_NAME") or "").strip()
    if not model or not base:
        finish("failed", "沙箱缺少模型配置（NWBD_MODEL_BASE / NWBD_MODEL_NAME）")
    if not (os.environ.get("NWBD_MODEL_KEY") or "").strip():
        finish("failed", "沙箱缺少模型 API Key")

    prompt_path = WORKSPACE / "PROMPT.md"
    if not prompt_path.exists():
        finish("failed", "工作区缺少 PROMPT.md")
    prompt = prompt_path.read_text(encoding="utf-8")

    inputs = [p for p in (WORKSPACE / "inputs").glob("*") if p.is_file()] if (WORKSPACE / "inputs").exists() else []
    optional_inputs = (os.environ.get("NWBD_SKILL_INPUTS_OPTIONAL") or "").strip().lower() in {"1", "true", "yes"}
    if not inputs and not optional_inputs:
        finish("needs_input", "技能需要输入文件，请上传内容文档和样式模板后继续执行。")

    OUTPUT.mkdir(parents=True, exist_ok=True)
    logs = WORKSPACE / "logs"
    logs.mkdir(parents=True, exist_ok=True)

    config_path = write_config(model, base)
    env = dict(os.environ)
    env["HOME"] = str(HOME)
    env["OPENCODE_CONFIG"] = str(config_path)
    env["PYTHONUNBUFFERED"] = "1"

    cmd = [
        "opencode", "run",
        "--standalone",
        "--model", f"nwbd/{model}",
        "--auto",
        prompt,
    ]
    print(f"[sandbox] skill={skill} model={model} inputs={len(inputs)}", flush=True)
    log_path = logs / "opencode.log"
    with log_path.open("w", encoding="utf-8") as log:
        try:
            proc = subprocess.run(
                cmd, cwd=str(WORKSPACE), env=env,
                stdout=log, stderr=subprocess.STDOUT, text=True,
            )
            exit_code = proc.returncode
        except Exception as err:  # noqa: BLE001
            finish("failed", f"启动 OpenCode 失败：{err}")

    output = log_path.read_text(encoding="utf-8", errors="replace")
    if "NEEDS_INPUT:" in output:
        reason = output.split("NEEDS_INPUT:", 1)[1].splitlines()[0].strip()
        finish("needs_input", reason or "缺少必要的输入，请补充后继续执行。")
    if "FAILED:" in output and not any(OUTPUT.rglob("*")):
        reason = output.split("FAILED:", 1)[1].splitlines()[0].strip()
        finish("failed", reason or "技能执行失败")

    produced = [p for p in OUTPUT.rglob("*") if p.is_file()]
    if not produced:
        produced = harvest_work()
    if not produced:
        finish("failed", f"OpenCode 退出码 {exit_code}，没有产出文件。日志：{tail(output, 1200)}")
    finish("ok", "技能执行完成，产出 " + "、".join(sorted(p.name for p in produced)))


if __name__ == "__main__":
    main()

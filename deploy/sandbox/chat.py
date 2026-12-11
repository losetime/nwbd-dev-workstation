#!/usr/local/bin/python3
"""任务对话入口：在持久工作区里继续 OpenCode 会话。

环境：
  NWBD_MODEL_BASE / NWBD_MODEL_NAME / NWBD_MODEL_KEY
  NWBD_CHAT_SESSION  OpenCode session id（不存在时创建）
输入：
  /workspace/CHAT_MESSAGE.txt  用户这条消息
输出：
  /workspace/chat_result.json  {status, reply, session_id, message}
  /workspace/logs/chat.log     完整日志
"""

import json
import os
import pathlib
import re
import subprocess
import sys

WORKSPACE = pathlib.Path("/workspace")
RESULT = WORKSPACE / "chat_result.json"
HOME = WORKSPACE / ".home"
ANSI = re.compile(r"\x1b\[[0-9;?]*[a-zA-Z]")
NOISE = ("> build", "←", "→", "$ ", "[sandbox]")


def openai_base(base: str) -> str:
    """兼容平台网关和标准 OpenAI 兼容端点。"""
    value = base.strip().rstrip("/")
    return value if value.lower().endswith("/v1") else value + "/openai/v1"


def write_config(model: str, base: str) -> pathlib.Path:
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
                    "baseURL": openai_base(base),
                    "apiKey": "{env:NWBD_MODEL_KEY}",
                },
                "models": {model: {"name": model}},
            }
        },
    }
    config_path.write_text(json.dumps(config, ensure_ascii=False, indent=2), encoding="utf-8")
    return config_path


def finish(status: str, reply: str, message: str, session: str) -> None:
    RESULT.write_text(json.dumps({
        "status": status, "reply": reply, "message": message, "session_id": session,
    }, ensure_ascii=False), encoding="utf-8")
    print(f"[chat] status={status} session={session}", flush=True)
    sys.exit(0)


def clean_reply(raw: str) -> str:
    text = ANSI.sub("", raw)
    kept = []
    for line in text.splitlines():
        stripped = line.strip()
        if not stripped:
            kept.append("")
            continue
        if any(stripped.startswith(marker) for marker in NOISE):
            continue
        kept.append(line)
    body = "\n".join(kept).strip()
    if len(body) > 6000:
        body = "…" + body[-6000:]
    return body


def main() -> None:
    model = (os.environ.get("NWBD_MODEL_NAME") or "").strip()
    base = (os.environ.get("NWBD_MODEL_BASE") or "").strip()
    session = (os.environ.get("NWBD_CHAT_SESSION") or "").strip()
    if not model or not base:
        finish("failed", "", "缺少模型配置", session)
    if not (os.environ.get("NWBD_MODEL_KEY") or "").strip():
        finish("failed", "", "缺少模型 API Key", session)

    message_path = WORKSPACE / "CHAT_MESSAGE.txt"
    if not message_path.exists():
        finish("failed", "", "缺少 CHAT_MESSAGE.txt", session)
    message = message_path.read_text(encoding="utf-8").strip()
    if not message:
        finish("failed", "", "消息为空", session)

    write_config(model, base)
    env = dict(os.environ)
    env["HOME"] = str(HOME)
    env["OPENCODE_CONFIG"] = str(HOME / ".config" / "opencode" / "opencode.json")
    env["PYTHONUNBUFFERED"] = "1"

    cmd = ["opencode", "run", "--standalone", "--model", f"nwbd/{model}", "--auto"]
    if session:
        cmd += ["--session", session]
    cmd.append(message)

    logs = WORKSPACE / "logs"
    logs.mkdir(parents=True, exist_ok=True)
    log_path = logs / "chat.log"
    print(f"[chat] session={session or '(new)'} model={model}", flush=True)
    with log_path.open("w", encoding="utf-8") as log:
        try:
            proc = subprocess.run(
                cmd, cwd=str(WORKSPACE), env=env,
                stdout=log, stderr=subprocess.STDOUT, text=True,
            )
            code = proc.returncode
        except Exception as err:  # noqa: BLE001
            finish("failed", "", f"启动 OpenCode 失败：{err}", session)

    raw = log_path.read_text(encoding="utf-8", errors="replace")
    reply = clean_reply(raw)
    marker = raw.rfind("REPLY:")
    if marker >= 0:
        tail = ANSI.sub("", raw[marker + len("REPLY:"):]).strip()
        if tail:
            reply = tail
    if code != 0 and not reply:
        tail = raw.strip()[-800:]
        finish("failed", "", f"OpenCode 退出码 {code}：{tail}", session)
    if reply.startswith("Error:") or "Expected a string starting with" in reply:
        finish("failed", "", reply.strip(), session)
    finish("success", reply or "（没有返回文本，去 output/ 看看文件变更）", "", session)


if __name__ == "__main__":
    main()

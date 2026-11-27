#!/bin/sh
set -e

# 容器内只做一件事：按 PROMPT.md 和技能包执行任务，结果写到 /workspace/result.json。
# 工作区由 runner 通过 docker cp 导入，/workspace 必须可写。
mkdir -p /workspace/output /workspace/logs

exec python3 /app/run.py

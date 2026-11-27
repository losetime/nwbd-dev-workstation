# 技能执行沙箱

一次性容器：runner 创建容器、`docker cp` 导入工作区、`start -a` 执行、取回 `output/` 和 `result.json`，
容器退出后删除。沙箱不连平台数据库、不认领任务，只读写自己的 `/workspace`。

## 构建

```bash
docker build -t nwbd-sandbox:latest deploy/sandbox
```

首次构建会装 LibreOffice、中文字体和 Python 依赖，约 1.5–2.5 GB，只做一次。
国内网络可覆盖镜像源：

```bash
docker build \
  --build-arg APT_MIRROR=http://mirrors.aliyun.com/debian \
  --build-arg PIP_INDEX=https://mirrors.aliyun.com/pypi/simple \
  --build-arg NPM_REGISTRY=https://registry.npmmirror.com \
  -t nwbd-sandbox:latest deploy/sandbox
```

升级 OpenCode 时改 `OPENCODE_VERSION` 构建参数。

## 工作区约定

| 路径 | 方向 | 说明 |
|---|---|---|
| `/workspace/PROMPT.md` | 进 | 任务说明与执行规则（禁止提问、缺输入输出 `NEEDS_INPUT:`） |
| `/workspace/NOTES.md` | 进 | 用户备注 |
| `/workspace/inputs/` | 进 | 技能输入文件（内容文档、样式模板） |
| `/workspace/.opencode/skills/<name>/` | 进 | 技能包，OpenCode 按 `SKILL.md` 加载 |
| `/workspace/output/` | 出 | 交付文件；`qa.md` 会被复核者读到 |
| `/workspace/result.json` | 出 | `{status: ok\|needs_input\|failed, message, files}` |
| `/workspace/logs/opencode.log` | 出 | 执行日志 |

## 运行方式

runner 负责全部编排，手工验证时：

```bash
docker create --name sbx-test --network host -e NWBD_MODEL_KEY=... nwbd-sandbox:latest
docker cp ./workspace/. sbx-test:/workspace
docker start -a sbx-test
docker cp sbx-test:/workspace/output ./workspace/output
docker rm -f sbx-test
```

## 环境变量

| 变量 | 说明 |
|---|---|
| `NWBD_MODEL_BASE` | 模型网关地址，沙箱按 OpenAI 兼容协议接 `{base}/openai/v1` |
| `NWBD_MODEL_NAME` | 模型名，例如 `deepseek-v4.1-flash` |
| `NWBD_MODEL_KEY` | 模型 API Key，由 runner 注入，不写进镜像 |
| `NWBD_SKILL_NAME` | 本次执行的技能名，仅用于日志 |

## 资源与超时

runner 侧限制：`4g` 内存、`2` CPU、`1024` 进程、60 分钟超时（`NWBD_WS_SANDBOX_*` 可调）。
LibreOffice 只做 headless 转换（`soffice --headless --convert-to pdf`），不用 PowerPoint COM。

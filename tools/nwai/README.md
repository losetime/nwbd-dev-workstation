# nwai（诺维 AI 本地执行端）

把平台上的 **编码 / 自测试** 任务拉到本地，在独立的 git worktree 里用 OpenCode 执行，
再把 diff、变更文件包和执行日志回传平台。

## 安装（Windows）

```powershell
irm https://devpm.workbench.nwbd.net/install/install-nwai.ps1 | iex
```

脚本会自动补齐 Node（便携版）和 OpenCode（锁定版本），不需要管理员权限。
新开一个终端后继续。

## 登录

```powershell
nwai login
```

会自动打开浏览器，确认「允许接入」后终端直接拿到令牌；无需复制 token。

> 无图形界面时可用：`nwai login --platform <地址> --token <令牌>`

## 使用

```powershell
# 绑定项目与本地仓库
nwai project --code 26HT112 --repo D:\work\course-system --base main

# 查看我的编码/自测试任务
nwai list

# 拉任务包
nwai pull 01M9HT...

# 本地执行（独立 worktree + task/<id> 分支）
nwai run 01M9HT...

# 回传 diff / 变更文件包 / 日志
nwai push 01M9HT...
```

## 命令

| 命令 | 说明 |
|---|---|
| `nwai login` | 浏览器授权登录 |
| `nwai project` | 绑定项目 → 本地仓库 |
| `nwai projects` | 查看已绑定项目 |
| `nwai list` | 我的编码/自测试任务 |
| `nwai pull <id>` | 拉取任务与任务包 |
| `nwai run <id>` | 本地执行 |
| `nwai push <id>` | 回传产出 |
| `nwai clean <id>` | 清理本地工作区和任务目录 |
| `nwai status` | 查看登录、模型、opencode 状态 |
| `nwai update` | 更新到平台发布的最新版本 |

## 运行机制

1. `run` 先调平台开始任务（轮次 +1）
2. 在 `~/.nwai/worktrees/<taskId>-r<轮次>` 创建 git worktree，分支 `task/<短ID>-r<轮次>`
3. 按任务包生成 `PROMPT.md`，写入 `.opencode/opencode.json`（模型配置，执行完恢复）
4. 调 `opencode run --auto --file PROMPT.md`
5. 生成 `changes.diff`、`changed-files.txt`、`changes.zip`

## 本地状态

```
~/.nwai/
├── config.json          # 平台地址、设备 token、项目→仓库映射（0600）
├── tasks/<taskId>/      # 任务包、提示词、diff、zip、日志
└── worktrees/<taskId>-rN/
```

## 安全边界

- 不修改当前工作区；只在独立 worktree 和 `task/*` 分支上改
- 不自动 commit、不自动 push 远端
- 模型配置只写入当前 worktree 的 `.opencode/opencode.json`，执行后恢复

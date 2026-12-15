# nwai（诺维 AI 本地执行端）

把平台上的 **编码 / 自测试** 任务拉到本地，在本地仓库按任务包逐包实现代码，提交并推送到远端，同时把每个任务包的最新状态描述回写平台。

> 新版本主入口是本地 stdio MCP 服务 `nwbd-mcp`。在平台「用户信息 → Agent 接入」复制连接清单给
> opencode / Codex 等 Agent，由 Agent 安装并注册；旧的 `nwai` 命令保留兼容，不需要手动执行。

## MCP 工具

| 工具 | 说明 |
|---|---|
| `auth_start` / `auth_status` | 两阶段浏览器授权登录 |
| `project_repo_bind` | 绑定平台项目代码仓库，自动 clone 到本机工作区 |
| `project_list` / `project_bind` | 查看项目 / 兼容入口：绑定本机已有仓库目录 |
| `task_list` | 只列编码任务（TT18/TT19），带仓库配置与任务包进度 |
| `task_packages` | 查看任务包哪些已完成、哪些执行中、最新状态描述与更新时间、当前该做哪个 |
| `task_get` / `task_status` | 查看任务详情与任务包摘要 |
| `task_pull` | 自动准备本地工作区并拉到 `.nwbd/tasks/<taskId>/`，生成 `PROMPT.md` |
| `task_package_update` | 更新当前任务包最新状态描述（覆盖旧内容），待执行的任务包自动变为执行中 |
| `task_submit` | 本地 commit + push 后提交当前任务包：只改指定任务包为已完成并写入最新状态描述，不上传文件产出 |
| `doctor` | 环境自检 |

推荐顺序：`project_repo_bind`（平台未绑定仓库时）→ `task_list` → `task_packages` → `task_pull` → 逐包执行并用 `task_package_update` 更新进展 → 本地 commit/push 后用 `task_submit` 提交当前任务包。
平台仓库地址是事实来源，本地目录只是这台机器上的 clone；未绑定仓库的编码任务不能开始，任务列表也不会展示任务包。
本机默认工作区：`%USERPROFILE%\nwbd\workspaces\<项目编号>\<仓库名>`，可用 `workspace_root` 配置或 `NWBD_WORKSPACE_ROOT` 覆盖。

任务由宿主 Agent 执行，MCP 不启动子 Agent；`task_submit` 只操作指定的当前任务包，默认不完成整个任务。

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

# 提交一个任务包（可指定 --package <任务包ID或名称> --description <状态描述>）
nwai push 01M9HT... --package 任务包ID --description "当前进展说明"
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
| `nwai push <id>` | 提交当前任务包（提交并推送代码分支，写入状态描述） |
| `nwai clean <id>` | 清理本地工作区和任务目录 |
| `nwai status` | 查看登录、模型、opencode 状态 |
| `nwai update` | 更新到平台发布的最新版本 |

## 运行机制

1. `run` 先调平台开始任务（轮次 +1）
2. 在 `~/.nwai/worktrees/<taskId>-r<轮次>` 创建 git worktree，分支 `task/<短ID>-r<轮次>`
3. 按任务包生成 `PROMPT.md`，写入 `.opencode/opencode.json`（模型配置，执行完恢复）
4. 调 `opencode run --auto --file PROMPT.md`
5. Agent 在本地仓库提交并推送代码，任务包只保留最新状态描述与时间，不再上传 diff / zip / CHANGES.md 等文件产出

## 本地状态

```
~/.nwai/
├── config.json          # 平台地址、设备 token、项目→仓库映射（0600）
├── tasks/<taskId>/      # 任务包、提示词、日志
└── worktrees/<taskId>-rN/
```

## 安全边界

- 不修改当前工作区；只在独立 worktree 和 `task/*` 分支上改
- 本地代码完成后提交并推送到远端当前分支
- 模型配置只写入当前 worktree 的 `.opencode/opencode.json`，执行后恢复

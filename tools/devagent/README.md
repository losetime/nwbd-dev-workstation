# devagent（诺维研发工作台本地执行端）

把平台上的 **编码 / 自测试** 任务拉到本地，在独立的 git worktree 里用 OpenCode 执行，
再把 diff、变更文件包和执行日志回传平台。

## 前置

- Node.js ≥ 20
- 本机已安装并可用 `opencode`（`opencode --version` 能输出版本）
- 本机有对应项目的 git 仓库

## 安装

```bash
cd tools/devagent
npm link        # 生成全局命令 devagent
```

## 使用

```bash
# 1. 登录（token 从网页登录后的浏览器里复制）
devagent login --platform https://devpm.workbench.nwbd.net --token nwbdws_xxx

# 2. 绑定项目和本地仓库
devagent project --code 26HT112 --repo D:\work\course-system --base main

# 3. 看我的编码/自测试任务
devagent list

# 4. 拉任务包
devagent pull 01M9HT...

# 5. 本地执行（独立 worktree + task/<id> 分支）
devagent run 01M9HT...

# 6. 回传 diff / 变更文件包 / 日志
devagent push 01M9HT...
```

## run 做了什么

1. `POST /api/my/tasks/{id}/start`：任务置「进行中」、执行轮次 +1
2. 在 `~/.nwbd/devagent/worktrees/<taskId>-r<轮次>` 创建 git worktree，分支 `task/<短ID>-r<轮次>`
3. 按任务包生成 `PROMPT.md`（范围、需求、设计、构建/测试命令、验收项）
4. 调 `opencode run --auto --file PROMPT.md` 执行，日志写到 `run.log`
5. 生成 `changes.diff`、`changed-files.txt`、`changes.zip`

## push 做了什么

- 上传 `changes.diff`、`changes.zip`、`run.log`、`CHANGES.md`
- 把「待执行/执行中」的任务包改为「待复核」
- 加 `--complete` 时尝试完成任务（任务包未全部通过会被平台拦住）

## 本地状态

全部在 `~/.nwbd/devagent/`：

```
config.json            # 平台地址、token、项目→仓库映射（0600）
tasks/<taskId>/        # 任务包、提示词、diff、zip、日志
worktrees/<taskId>-rN/ # 独立工作区
```

## 安全边界

- 不修改当前工作区；只在独立 worktree 和 `task/*` 分支上改
- 不自动 commit、不自动 push 远端
- token 只存本机配置文件，不进仓库、不进日志

# 研发项目管理系统（nwbd-dev-workstation）

研发部（兼项目部）的内部项目管理系统，覆盖项目台账、阶段与任务、钉钉审批同步、项目策划/需求/设计/测试等技能执行、采购与质量通知协作、风险与变更管理，以及智能体流程推进。

系统由 Go 后端、Vue 3 前端、PostgreSQL、RabbitMQ、Nextcloud 文件存储、技能库与一次性技能沙箱组成；本地部署在 `deploy/local/`，正式环境部署在 `deploy/prod/`。

## 1. 当前能力

### 项目与任务
- 钉钉扫码登录、通讯录全量同步、岗位/角色/界面权限与「切换用户」调试能力
- 项目台账、项目详情、里程碑/节点计划、合同与预算、项目成员、风险管理、困难上报、变更管理、资源视图
- 项目配置（原「执行配置」）：按阶段列出项目任务类型的执行方式、负责人和跳过配置
  - 部门经理确认项目启动时弹出确认框，确认即固化当前生效配置；项目启动后锁定「跳过」，仍可调整执行方式和负责人
  - 项目配置弹窗可下载项目合同文件
- 任务下发、编辑、状态流转、复核、返工、子任务、任务包、工时确认、任务对话、产出上传/确认/归档
- 人工下发任务可在任务详情删除（仅项目经理/部门经理，且仅限人工下发任务；已废弃/自动任务不可删）
- 手动下发任务时按任务类型自动带出流程模板阶段，前后端校验阶段一致性；阶段推进和依赖下发按项目全局查重，同类型未废弃任务不会重复生成

### 技能与项目文档
- 技能统一来自线上技能库（`NWBD_WS_SKILLS_BASE`）；`SKILL.md` frontmatter 声明 `inputs`（platform/upstream/upload/optional）、`from`、`match`、`skip_sections` 与 `outputs`，运行器按当前发布版下载、校验并缓存
- 技能输入不足时任务转「待补充」，支持上传文件和备注后继续；技能支持 `scripts/preflight.py` 预检，返回 `NEEDS_INPUT:` 时直接等待补充
- 技能任务在一次性 `nwbd-sandbox` 容器中执行，支持技能包脚本、Python/Office 工具、中文字体和图表渲染；产出写回任务产出区并按任务类型归档
- 主要任务技能：
  - TT01 项目策划：`project-plan-writer`，基于合同初稿生成《项目策划任务书》10 张表文档
    - 进度计划严格按 `/workspace/PROJECT_CONFIG.json` 的有效阶段 `stages` 生成（数量、名称、顺序一致，不含跳过阶段）
    - 策划任务完成（合同实施项目含 04 审批通过收尾）时解析「项目风险识别」表，自动导入风险管理；按内容指纹幂等去重
  - TT07 需求分析：`requirements-analysis`，输出首次对接汇报 PPT（不含问题清单章节）、独立《需求分析问题清单》docx；收到问题清单答复后生成《需求分析报告》
  - TT11 总体技术方案：`technical-proposal`，输入为合同技术文件 + 项目策划任务书，前置依赖 TT01；默认岗位项目经理
  - TT34 项目硬件采购清单：`hardware-procurement-list`，输入来自 TT07 需求分析三件交付物中的最后一份《需求分析报告》（`match: 需求分析报告`），前置依赖 TT07；默认岗位项目经理
  - 其他：需求规格说明、评审意见归零、详细设计、测试用例、研制总结报告（TT31，GJB 438B，支持上游跳过阶段标注与附录 A）、验收意见归零（TT33）等
- TT31 上游跳过：平台按项目 playbook/执行规则动态判断上游任务是否跳过，输入计划标记 `skipped`；技能保留跳过章节并标注「阶段跳过」，在附录 A 汇总跳过阶段/输入，不编造产出
- TT34 采购比价「智能核对」辅助任务：采购部比价结果通知入站后自动下载比价文件、合同和项目策划，在后台生成核对结果，只展示在任务详情「智能核对」卡片，不进入产出、不改变 TT34 状态、不触发采购审批
- 项目策划书/任务产出支持在线预览（kkFileView，由 `NWBD_WS_PREVIEW_*` 控制）

### 智能体与流程
- `worker`：独立事件消费者，按 playbook 推进阶段、生成任务、评估门禁、处理 L1/L2/L3 提议、自治动作与通知扫描
- `runner`：认领 `execution_mode=agent` 的任务，调用模型或技能沙箱执行，写 `run` 记录；复核者按技能产出/qa.md/项目知识给出结论
- `consumer`：钉钉审批事件流消费者（04 项目策划、合同签订、变更、采购等审批同步）
- `reconcile`：手动触发一次审批缓存补账（正常由 consumer 的 Stream 建连/重连事件自动触发）
- `mock-approval`：本地联调用的钉钉审批模拟服务（端口 8788）
- 功能域覆盖 M0–M8：智能体基础、技能沙箱、复核/门禁/自动推进、知识/回归评测、受控自治与回滚、项目策划自动化、任务输入闭环、采购审批与通知协作
- 项目状态按阶段/任务派生：全部阶段完成 → 已结束；有阶段/任务开始 → 进行中；暂停/取消/售后保持人工设置

### 外部协作通知（RabbitMQ）
- 跨工作台通知统一走 RabbitMQ 固定 JSON 消息契约，完整规范见 `docs/工作台消息队列对接规范.md`；原跨工作台 HTTP 出站客户端与 `/api/public/integrations/*` 入站接口已下线
- 研发 → 质量：项目归档 `rd.project.archived` → `nw-workbench-quality.events.queue`
- 研发 → 总经办：项目结束 `rd.project.closed` → `nw-workbench-gmo.events.queue`
- 研发 → 生产：比价结果 `rd.price_compare.result` → `nw-workbench-production.events.queue`
- 采购 → 研发：比价完成 `procurement.price_compare.completed` → `nw-workbench-rd.events.queue`（消费后创建待办并异步准备 TT34 智能核对辅助任务）
- 质量 → 研发：审查不通过 `quality.review.rejected` → `nw-workbench-rd.events.queue`
- 质量 → 研发：通用工作台消息（审核/迎审/整改提醒/通用发送，无 `eventType`、`recipients` 非空）→ `nw-workbench-rd.events.queue`，按 `(messageId, staffId)` 幂等落 `workbench_inbox_message` 并对已绑定 `staff_id` 的本地在职账号投递站内通知（`workbench_message`）；固定契约与通用消息按报文特征分流、独立解析校验，详见 `docs/质量部-通用工作台消息接收说明.md`
- 出站使用事务性发件箱（`mq_outbox`），入站消费带 `(eventType, eventKey)` / `(messageId, staffId)` 幂等与死信队列 `nw-workbench-rd.events.dlq`；发件箱中继、研发队列消费与准备作业均由 `worker` 进程执行
- 生产 vhost `nw-workbench`，本地 vhost `nw-workbench-dev`；总入口队列 `nw-workbench.events.queue` 本系统不使用

### 总体工作台对接（feature flag 默认关闭）
- 对接总体工作台（`$OA=https://workbench.nwbd.net`，工作台 code `rd`）：正向 SSO 入口 `/sso-entry`、钉钉扫码经总体 `identity/resolve`、反向「回到总体」`tickets/issue`、能力快照与写操作实时 `check`、任务镜像 `tasks/create` + `tasks/report`（含 409 日志排查）、每日账号对账
- 开关与配置全部通过环境变量控制，默认关闭时保持原有本地钉钉登录/UI 权限/任务行为：
  - `NWBD_WS_OA_ENABLED`（默认 `false`）开启总体身份/SSO/钉钉 resolve/写操作 check/回到总体
  - `NWBD_WS_OA_TASK_SYNC_ENABLED`（默认 `false`）开启 worker 任务镜像 outbox 发送（任务写入钩子只在该开关打开时写 `oa_task_mirror`/`oa_outbox`）
  - `NWBD_WS_OA_RECONCILE_ENABLED`（默认 `false`）开启 worker 每日账号对账（`NWBD_WS_OA_RECONCILE_INTERVAL_HOURS` 默认 24）
  - `NWBD_WS_OA_APP_ID` / `NWBD_WS_OA_APP_SECRET` 只放服务器/本地 `.env`，不入库、不打印日志、不进前端
- 能力注册表固定 9 项（`project-board` / `task-board` / `todo-center` / `resource-view` / `risk-board` / `change-board` / `help-center` / `admin-console` / `agent-center`，version 1）；`oa-report` CLI 全量上报 `POST /api/sso/capabilities/report`（不传 `workspace`），上报后需总体管理员裁决授权后生效
- 会话来源记录在 `auth_token.source`：SSO `2h`（`NWBD_WS_OA_SSO_SESSION_HOURS`）、钉钉扫码 `30d`（`NWBD_WS_OA_DINGTALK_SESSION_DAYS`）；退出仅清本地会话
- 本地账号按 `staff_id` 关联：`name`/`dept`/`sub_unit_id`/`role_ids`/`oa_capabilities`/`oa_synced_at` 每次登录覆盖，`job_type`/`level`/`title` 保留本地；`dingtalk_userid` 可回填；`staffId` 与 `dingtalkUserId` 命中不同本地账号或 `staffId` 冲突时拒绝登录/SSO 并提示管理员人工处理，不自动合并
- 写操作 `check` 失败关闭：`allowed=false` 返回 403 并展示总体 `reason`；网络/超时/5xx/响应异常返回 503「权限校验服务暂不可用，请稍后重试」；不缓存、不校验 GET；项目新建/编辑与合同同步等客户/合同金额敏感操作按 `CONFIDENTIAL` 校验，其余默认 `INTERNAL`
- 任务登记范围：`task_type_code` 为 `TT01–TT34` 且全部参与人（负责人/创建人/项目参与中成员）为研发部在职人员；跳过 DT01–DT04、非研发部参与人与非 TT 类型（04 审批走钉钉，不是任务类型）；`requestId` 确定性生成并复用；409 不重试并调用 `tasks/logs` 记录诊断
- 数据库迁移 `0104_oa_integration`：`app_user` 扩展（`staff_id` 部分唯一索引、`sub_unit_id`、`role_ids`、`oa_capabilities`、`oa_synced_at`、`dingtalk_userid` 允许 NULL）、`auth_token.source`、`oa_task_mirror`、`oa_outbox`
- 相关接口：`POST /api/auth/sso/exchange`（公开，票据换本地会话）、`POST /api/auth/dingtalk/exchange`（开启 OA 后走 resolve）、`POST /api/auth/oa-return`（已登录，返回 `targetUrl` 原样跳转）、`GET /api/auth/me`（含 `staffId`/`subUnitId`/`roleIds`/`capabilities`/`oaEnabled`）、`GET /api/auth/config`（公开 `oaEnabled`/`oaBaseUrl`）

### MCP 与本地编码（nwai）
- 平台向 Agent 提供通用 stdio MCP 连接清单：`GET /api/mcp/manifest`（免登录）
- 编码/自测试任务（TT18/TT19）详情页展示「安装与配置 MCP」步骤：复制清单、注册 `nwbd` MCP、`auth_start`/`auth_status` 授权、`project_repo_bind` 绑定仓库、`task_list`/`task_packages`/`task_pull` 拉取任务包
- 本地编码按任务包推进：任务包状态为「待执行 / 执行中 / 已完成」，由本地 Agent 维护当前任务包；每个任务包保存最新状态描述（覆盖旧内容）和更新时间；代码改完由本地 Agent 提交并推送到远端仓库；`task_submit` 只提交当前任务包，不再上传 diff / zip / `CHANGES.md` 等文件产出
- MCP 工具：`auth_start`、`auth_status`、`project_repo_bind`、`project_list`、`project_bind`、`task_list`、`task_packages`、`task_get`、`task_status`、`task_pull`、`task_package_update`、`task_submit`、`doctor`
- 旧 `nwai` 本地执行端命令保留兼容（安装脚本见 `tools/nwai/install/install-nwai.ps1`），但新入口以 MCP 为准；MCP 不启动子 Agent，由宿主 Agent 执行任务

## 2. 目录结构

```
nwbd-dev-workstation/
├─ backend/                     Go 后端（标准库 HTTP + pgx）
│  ├─ cmd/api/                  API 服务
│  ├─ cmd/worker/               智能体事件消费与流程执行
│  ├─ cmd/runner/               平台任务执行器、技能沙箱调度、MCP/nwai 接口
│  ├─ cmd/consumer/             钉钉审批事件流消费者
│  ├─ cmd/reconcile/            手动审批缓存补账 CLI
│  ├─ cmd/oa-report/            总体能力清单全量上报 CLI
│  ├─ cmd/mock-approval/        本地 mock 审批服务
│  ├─ cmd/rebuild/             基于审批缓存的合同项目重建 CLI
│  ├─ internal/
│  │  ├─ api/                   HTTP 路由、鉴权、各业务接口与 MCP manifest
│  │  ├─ store/                 pgx SQL、业务规则、项目配置/风险/任务/流程
│  │  ├─ domain/                枚举、阶段模板、岗位映射、权限
│  │  ├─ auth/ org/ dingtalk/   钉钉登录、通讯录与审批客户端
│  │  ├─ plandoc/               项目策划任务书解析
│  │  ├─ sandbox/               技能沙箱控制面（Job/输入/输出/PROMPT）
│  │  ├─ skills/                技能库客户端、清单解析、技能输入计划
│  │  ├─ deposit/ nextcloud/ filedir/ 项目文件与 Nextcloud 归档
│  │  ├─ wbmq/                 跨工作台 RabbitMQ 消息契约、中继、消费者与死信
│  │  ├─ oa/  oatask/  oasync/ 总体工作台客户端/能力注册表、任务镜像 outbox、每日账号对账
│  │  ├─ assistprep/           采购比价智能核对辅助任务准备作业
│  │  ├─ procurement/          采购审批
│  │  ├─ metrics/ approvalsync/ contractsync/ planapproval/
│  │  ├─ db/                    连接池 + 内嵌迁移（migrations/）
│  │  ├─ taskpackage/           编码任务包拆解/导出
│  │  └─ model/                 模型网关（OpenAI 兼容）
├─ frontend/                    Vue 3 + Vite + Tailwind 4
│  └─ src/
│     ├─ views/                 项目、任务、待办、风险、变更、资源、智能体中心、账号等
│     ├─ components/            通用弹窗、任务表单、项目配置、风险/变更/文件组件
│     ├─ @api/                  接口封装
│     └─ store/ composables/    登录态、Toast、对话坞等
├─ docs/                        接口/模型文档与各技能源码、zip 包
├─ tools/nwai/                  本地执行端（MCP 安装脚本与兼容 CLI）
├─ deploy/                      local/、prod/ 部署配置与共用 sandbox 镜像
└─ README.md
```

## 3. 本地启动

```bash
cd deploy/local
cp .env.example .env      # 填数据库口令、钉钉/审批凭据、Nextcloud 等配置
docker compose up -d --build
```

也可以用仓库根目录方式：

```bash
docker compose --env-file deploy/local/.env -f deploy/local/docker-compose.yml up -d --build
```

| 入口 | 地址 |
|---|---|
| 前端 | http://127.0.0.1:8090 |
| API | http://127.0.0.1:8092/api/health |
| PostgreSQL | 127.0.0.1:5434（库/用户见 `deploy/local/.env`） |
| Nextcloud | http://127.0.0.1:8081 |
| mock-approval | http://127.0.0.1:8788 |
| kkFileView（preview profile） | http://127.0.0.1:8012 |

本地服务容器：`db`、`nextcloud`、`api`、`consumer`、`worker`、`runner`、`web`、`mock-approval`，预览可选 `kkfileview`（`--profile preview`）。

改代码后只重建对应镜像：

```bash
docker compose --env-file deploy/local/.env -f deploy/local/docker-compose.yml up -d --build api worker runner consumer mock-approval
docker compose --env-file deploy/local/.env -f deploy/local/docker-compose.yml up -d --build web
```

## 4. 正式环境部署

正式环境使用 `deploy/prod/docker-compose.yml`（服务器 `47.95.249.44`，工程名 `nw-workbench-rd`）：

- 域名：
  - 前端：`https://rd.workbench.nwbd.net`
  - 后端：`https://service-rd.workbench.nwbd.net`
- 端口：前端 `nw-workbench-rd-web` 宿主 `9020`，后端 `nw-workbench-rd-api` 宿主 `9021`
- 数据库：`47.95.249.44:5432` 上的独立库 `nw_workbench_rd`（独立用户 `nw_workbench_rd`）
- Nextcloud：`https://files.workbench.nwbd.net`；预览：`https://preview.workbench.nwbd.net`，回源 `https://service-rd.workbench.nwbd.net`
- 技能库：`https://skills.nwbd.net`
- 镜像：`nw-workbench-rd-api:latest`、`nw-workbench-rd-web:latest`、`nw-workbench-rd-sandbox:latest`
- 服务：`web / api / api-mock / consumer / worker / runner / mock-approval`（正式环境保留 mock 控制台，`/mock/` 由 Basic Auth 保护；主 `api` 仍走真实钉钉）
- 钉钉审批事件流只能有一个 `consumer` 实例；`NWBD_WS_ACT_AS_ENABLED=false`

完整构建、发版、验证步骤见 `deploy/prod/README.md`。

## 5. 关键配置

常用环境变量（默认值以 `backend/internal/config/config.go` 与 `deploy/local/docker-compose.yml` 为准）：

| 变量 | 说明 |
|---|---|
| `POSTGRES_PASSWORD` | 本地数据库口令 |
| `DD_CLIENT_ID` / `DD_CLIENT_SECRET` | 钉钉扫码登录/通讯录应用 |
| `PUBLIC_BASE_URL` / `LOGIN_REDIRECT` | 平台对外地址、钉钉登录回调地址（必须与钉钉后台完全一致） |
| `APPROVAL_CLIENT_ID` / `APPROVAL_CLIENT_SECRET` / `APPROVAL_AGENT_ID` | 钉钉审批应用凭据 |
| `APPROVAL_PROCESS_CODE` / `CONTRACT_PROCESS_CODE` / `CHANGE_PROCESS_CODE` / `PROCUREMENT_PROCESS_CODE` | 04 项目策划、合同、变更、采购审批流程编码 |
| `NWBD_WS_PROCUREMENT_TYPE` / `_COMPANY` / `_PROJECT_NO` / `_FIELDS` | 采购审批表单控件值 |
| `NEXTCLOUD_BASE` / `NEXTCLOUD_USER` / `NEXTCLOUD_PASSWORD` / `NEXTCLOUD_ROOT` | Nextcloud 文件存储服务账号与项目根目录 |
| `SKILLS_BASE` | 线上技能库地址，默认 `https://skills.nwbd.net` |
| `SKILLS_TOKEN` | 技能库访问令牌（按技能库要求配置） |
| `MODEL_BASE` / `MODEL_NAME` / `MODEL_API_KEY_FILE` | 模型网关配置 |
| `SANDBOX_ENABLED` / `SANDBOX_IMAGE` / `SANDBOX_WORKDIR` / `SANDBOX_TIMEOUT_SECONDS` | 技能沙箱开关、镜像、工作区与超时 |
| `NWBD_WS_PREVIEW_BASE` / `NWBD_WS_PREVIEW_FILE_BASE` / `NWBD_WS_PREVIEW_SECRET` / `NWBD_WS_PREVIEW_TTL_SECONDS` | 在线预览配置（kkFileView） |
| `NWBD_WS_MQ_URL` / `NWBD_WS_MQ_VHOST` / `NWBD_WS_MQ_USER` / `NWBD_WS_MQ_PASSWORD` | RabbitMQ 连接（生产 vhost `nw-workbench`，本地 `nw-workbench-dev`；密码仅放未入库 `.env`） |
| `NWBD_WS_MQ_QUEUE_RD` / `_QUALITY` / `_GMO` / `_PRODUCTION` / `_RD_DLQ` | 四个工作台事件队列与研发死信队列名覆盖（默认 `nw-workbench-*.events.queue` / `nw-workbench-rd.events.dlq`） |
| `NWBD_WS_QUALITY_NOTICE_SOURCE` | 项目归档消息 `data.source`，默认 `rd-workbench` |
| `NWBD_WS_OA_ENABLED` | 总体身份/权限总开关（默认 `false`；开启后走总体 SSO、钉钉 resolve、写操作 check、回到总体） |
| `NWBD_WS_OA_BASE_URL` | 总体工作台基址，默认 `https://workbench.nwbd.net` |
| `NWBD_WS_OA_APP_ID` / `NWBD_WS_OA_APP_SECRET` | 总体签发的应用凭据（线下获取，只放未入库 `.env`） |
| `NWBD_WS_OA_WORKSPACE` | 工作台 code，默认 `rd` |
| `NWBD_WS_OA_TIMEOUT_CONNECT_SECONDS` / `NWBD_WS_OA_TIMEOUT_READ_SECONDS` | 总体连接/读取超时，默认 `5` / `10` 秒 |
| `NWBD_WS_OA_TASK_SYNC_ENABLED` / `NWBD_WS_OA_RECONCILE_ENABLED` | 任务镜像 outbox 发送与每日账号对账开关（默认 `false`；需 `worker` 进程） |
| `NWBD_WS_OA_RECONCILE_INTERVAL_HOURS` | 账号对账间隔小时，默认 `24` |
| `NWBD_WS_OA_SSO_SESSION_HOURS` / `NWBD_WS_OA_DINGTALK_SESSION_DAYS` | SSO 会话 2 小时 / 钉钉扫码会话 30 天 |
| `NWBD_WS_OA_CAPABILITY_REPORT_ENABLED` | 可选：管理端能力上报开关占位（CLI `oa-report` 可直接执行） |
| `NWBD_WS_MQ_PREFETCH` / `NWBD_WS_MQ_OUTBOX_MAX_ATTEMPTS` / `NWBD_WS_MQ_CONSUMER_MAX_ATTEMPTS` / `NWBD_WS_MQ_OUTBOX_INTERVAL_SECONDS` / `NWBD_WS_MQ_CONSUMER_RETRY_BASE_SECONDS` | 消费并发、发件箱与消费者重试、中继间隔等可选调优 |
| `NWBD_WS_NWAI_ENABLED` / `_MODEL_SHARE` / `_VERSION` / `_MIN_OPENCODE` | MCP/本地执行端配置 |
| `ACT_AS_ENABLED` | 页头切换用户（本地测试） |
| 人员管理 → 同步通讯录 | 手动触发钉钉通讯录同步 |

本地 `deploy/local/.env` 的 `MODEL_ENV_FILE` 指向用户目录密钥文件；不要把真实密钥提交到仓库。

## 6. 关键接口

完整路由见 `backend/internal/api/api.go`，常用接口：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` / `/api/ready` | 健康检查 |
| GET | `/api/mcp/manifest` | MCP 连接清单（免登录） |
| GET | `/api/auth/config` / `/api/auth/me` | 登录配置、当前用户（含总体 `capabilities` 快照） |
| POST | `/api/auth/sso/exchange` | 总体正向票据换本地 SSO 会话（公开；错误原样展示总体 message） |
| POST | `/api/auth/oa-return` | 领取回跳总体一次性票据，返回 `targetUrl`/`workspace`/`expiresAt` |
| POST | `/api/auth/device` / `/api/auth/device/poll` | 设备码授权登录 |
| GET | `/api/nwai/authorize/info` / `/api/nwai/model` / `/api/nwai/version` | nwai 授权与模型配置 |
| GET/POST | `/api/projects`、`/api/projects/{id}` | 项目列表/创建/详情 |
| GET/PUT | `/api/projects/{id}/execution-config` | 项目配置（启动后跳过锁定） |
| GET | `/api/projects/{id}/plan/file` | 下载项目策划书 |
| GET | `/api/projects/{id}/contract/file` | 下载项目合同初稿 |
| PATCH | `/api/projects/{id}/decisions/{decisionId}` | 确认启动/阶段推进等提议 |
| POST | `/api/projects/{id}/start-proposal` | 重新发起项目启动确认 |
| GET/POST/PATCH | `/api/risks`、`/api/projects/{id}/risks`、`/api/risks/{id}` | 风险管理（含策划风险导入） |
| GET/POST | `/api/changes`、`/api/projects/{id}/changes` | 变更管理 |
| GET/POST | `/api/issues` | 困难上报 |
| GET/PATCH | `/api/todos`、`/api/todos/{id}/done` | 我的待办 |
| GET | `/api/my/tasks`、`/api/my/tasks/{id}` | 我的任务/任务详情 |
| DELETE | `/api/my/tasks/{id}` | 删除人工下发任务（项目经理/部门经理） |
| GET/POST/PATCH | `/api/my/tasks/{id}/artifacts` 等 | 产出上传、下载、确认、返工 |
| GET/POST/PATCH | `/api/my/tasks/{id}/packages`、`/subtasks`、`/timesheet` | 任务包（状态与最新状态描述）、子任务、工时 |
| GET | `/api/my/tasks/{id}/assist-tasks/{kind}` | TT34 智能核对辅助结果 |
| GET/POST | `/api/my/tasks/{id}/conversation` 等 | 任务对话 |
| GET/POST | `/api/tasks/{id}/skill-inputs/...` | 技能输入轮次、上传与下载 |
| GET/POST/PATCH/DELETE | `/api/task-types` 等 | 任务类型与依赖配置（当前 38 项任务类型） |
| GET | `/api/skills`、`/api/skills/{name}` | 技能库代理 |
| POST | `/api/inbound-notices/{id}/confirm` / `/reject` | 外部入站事项确认/拒绝（内部登录接口；比价结论同事务写入 MQ 发件箱） |
| GET/POST/PATCH/DELETE | `/api/admin/...` | 智能体中心：流程、提议、知识、评测、自治、台账、合同同步 |

## 7. 相关文档

- `docs/P0-模型与接口.md`：数据模型、枚举、权限、接口与计算口径
- `docs/部门工作台对接-总体实施方案.md`、`docs/部门工作台对接-实施口径与待办.md`、`docs/部门工作台对接-研发侧答复回执.md`：总体工作台对接方案、口径与回执
- `docs/审批模拟服务.md`：本地审批模拟服务说明
- `docs/工时统计规则.md`、`docs/待办-技能输入契约.md`
- `docs/工作台消息队列对接规范.md`：跨工作台 RabbitMQ 固定消息契约、事件清单、ack/幂等/重试/DLQ 规则
- `docs/采购部-比价通知对接.md`、`docs/生产部-比价结果回传对接.md`、`docs/质量部-审查不通过通知对接.md`（已切换为 MQ 契约）
- `docs/首次对接技能改造.md`、`docs/缺陷记录-项目策划自动化.md`
- `docs/skills/`：各任务技能源码与 zip 包（含 requirements-analysis、technical-proposal、project-plan-writer、hardware-procurement-list、s-development-summary 等）
- `deploy/sandbox/README.md`、`deploy/prod/README.md`

## 8. 排查

| 现象 | 处理 |
|---|---|
| 扫码后报 `redirect_uri参数错误` | `LOGIN_REDIRECT` 不在钉钉回调列表里，或协议/端口/路径不一致 |
| 二维码在，扫完没反应（`11021`） | 页面地址与 `LOGIN_REDIRECT` 不一致；或使用了自动化浏览器 |
| 人员列表为空 | 看日志「通讯录同步完成」；检查钉钉通讯录权限范围 |
| 岗位不对 | 钉钉职位未命中关键词，可在系统管理里手工改（改后不再跟随同步） |
| 技能任务停在「待补充」 | 查看任务详情的技能输入卡片，按提示上传文件或备注后「保存并继续执行」 |
| 项目启动后无法改跳过 | 项目配置已锁定跳过项，这是预期行为；只能调整执行方式和负责人 |
| 技能执行失败/超时 | 查看 `run` 记录和任务详情日志；确认 `SANDBOX_ENABLED`、镜像、技能库地址与缓存 |
| 项目策划书进度计划阶段不一致 | 检查 `PROJECT_CONFIG.json` / 项目配置有效阶段；重新生成并运行 `validate.py --project-config` |
| 产出归档失败 | 检查 Nextcloud 服务账号配置与任务归档状态，可重试归档 |
| 发版后页面还是旧界面 | `index.html` 已设 `no-cache`，浏览器强刷一次（Ctrl+F5）；静态资源带 hash |

## 9. 后续方向

- 持续完善项目计划/任务/质量数据联动与智能体自治边界
- 扩展任务类型技能与文档模板，提升技能输入校验和预览能力
- 完善 MCP/nwai 本地编码体验与任务包拆解质量
- 持续清理历史文档与旧兼容入口，保持 README 与系统一致

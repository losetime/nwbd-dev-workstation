# 研发项目管理系统（nwbd-dev-workstation）

研发部（兼项目部）的内部项目管理系统。业务基线是 `02_可点击原型/研发管理系统原型.html`，
界面按诺维自己的视觉（纸墨色、直角、左侧导航）实现。

当前完成 **P0 + P1**：

- 钉钉扫码登录、人员档案（岗位由钉钉职位映射）、界面权限
- 钉钉通讯录**全量同步**（68 人），没登录过的人也能被分配任务
- 项目台账：列表卡片（阶段条、完成率、成员、未关闭风险）、新建项目（自动生成阶段里程碑）
- 项目详情五个区块：阶段与里程碑、合同与预算、项目任务、项目成员、风险管理
- 项目策划书：项目经理在「项目策划」任务的产出里传 .docx，解析后完成任务时自动回填阶段计划与预算
- 系统管理：人员岗位 / 级别 / 状态 / 界面权限

**只在本地 Docker 运行**，数据库与 `nwbd-file-manage` 完全隔离（独立库、独立网络、独立端口）。

---

## 1. 目录结构

```
nwbd-dev-workstation/
├─ backend/                  Go 1.24（标准库 HTTP + pgx）
│  ├─ cmd/api/main.go        配置 → 迁移 → 登录 / 同步 → HTTP
│  ├─ cmd/worker/main.go     智能体事件消费者与提议执行
│  ├─ cmd/runner/main.go     平台执行器：认领 agent 任务、调模型、产出、完成
│  └─ internal/
│     ├─ domain/             业务枚举、阶段模板、职位→岗位映射、权限默认值
│     ├─ metrics/            全部计算口径（含单测）
│     ├─ auth/               扫码登录、令牌、角色同步
│     ├─ org/                通讯录同步
│     ├─ dingtalk/           access_token、扫码换用户、部门与成员
│     ├─ store/              pgx 手写 SQL
│     ├─ filemanage/         文件管理内部接口（任务产出归档）
│     ├─ model/              模型网关（OpenCode Go，OpenAI 兼容）
│     ├─ plandoc/            项目策划任务书 docx 解析（含单测）
│     ├─ db/                 连接池 + 内嵌迁移
│     └─ api/                路由、鉴权、项目与人员接口
├─ frontend/                 Vue 3 + Vite + Tailwind 4
│  └─ src/
│     ├─ views/projects/     项目列表、项目详情
│     ├─ views/admin/        系统管理 · 人员
│     ├─ views/login/        钉钉扫码
│     ├─ utils/project.ts    阶段模板、状态配色、金额格式
│     └─ @api/               projects / users / http
├─ deploy/                   docker-compose、nginx、.env
└─ docs/P0-模型与接口.md      数据模型、枚举、权限、接口、计算口径
```

## 2. 本地启动

```bash
cd deploy
cp .env.example .env      # 填数据库口令、钉钉凭据、文件管理内部令牌
docker compose up -d --build
```

| 入口 | 地址 |
|---|---|
| 前端 | http://127.0.0.1:8090 |
| API | http://127.0.0.1:8092/api/health |
| PostgreSQL | 127.0.0.1:5434（库/用户见 `.env`） |

改代码后只重建对应镜像：

```bash
docker compose build api && docker compose up -d api
docker compose build web && docker compose up -d web
```

## 2.1 生产部署（服务器 8.160.178.247，https://dev.workstation.nwbd.net）

生产用 `deploy/docker-compose.prod.yml`：不启自带 postgres，复用宿主机 `nova-postgres` 的
`nwbd_workstation` 库（账号 `nwbd_ws`）；web 只监听 `127.0.0.1:8090`，api 只监听本机 `8092`，
对外由宿主 Caddy 提供 HTTPS：

```caddyfile
dev.workstation.nwbd.net {
    reverse_proxy 127.0.0.1:8090
}
```

```bash
# 本地构建并打包镜像（服务器拉不到 Docker Hub）
cd deploy
docker compose build api web
docker save -o ws-images.tar nwbd-dev-workstation-api:latest nwbd-dev-workstation-web:latest

# 上传到 /opt/nwbd-dev-workstation/ 后，在服务器执行
docker load -i /opt/nwbd-dev-workstation/ws-images.tar
cd /opt/nwbd-dev-workstation/deploy
docker compose -f docker-compose.prod.yml up -d
```

必填的 `.env.server`（只放服务器）：`NWBD_WS_DATABASE_URL`、钉钉/审批凭据、
`NWBD_WS_PUBLIC_BASE_URL=https://dev.workstation.nwbd.net`、
`NWBD_WS_LOGIN_REDIRECT=https://dev.workstation.nwbd.net/login`、
`NWBD_WS_FILE_MANAGE_BASE/TOKEN`、`NWBD_WS_SKILLS_BASE`。

注意：

- 钉钉登录回调要在后台登记 `https://dev.workstation.nwbd.net/login`；
- 8090 只绑定本机，不需要对公网放行；对外只走 Caddy 的 443；
- 钉钉审批事件流只能有一个消费者：本地与线上不能同时启动 consumer；
- 换域名时只改 Caddyfile 与 `PUBLIC_BASE_URL` / `LOGIN_REDIRECT`，不用重新构建镜像。

## 2.2 智能体（M0–M7）

平台内置智能体的地基、流程执行、平台执行、复核、门禁、自动推进、项目知识、回归评测、受控自治、项目策划执行与任务技能输入。M0 做「感知 → 记录 → 可解释」，M1 让提议批准后开启阶段、生成任务，M2 让平台自己执行任务，M3 加复核、阶段门禁与按风险自动推进，M4 加项目知识、回归用例与质量/成本看板，M5 加三级自治开关、可回滚的自动动作与例外看板，M6 让项目策划由执行者生成 docx 并经复核、审批、归档、回填，M7 加任务执行方式、技能输入区、待补充闭环与 OpenCode 技能沙箱：

- **actor**：人 / 智能体 / 系统统一身份；人的 ID 与 `app_user` 保持一致，内置流程管家、项目策划执行者、复核者。
- **playbook**：项目类型 → 阶段 → 门禁策略 → 任务模板，版本化；任务模板已覆盖合同实施、自研、售前的主要阶段。
- **domain_event**：关键动作写 append-only 事件（项目创建/状态、任务创建/状态/完成、产出上传、里程碑、工时、审批、提议批准/执行、平台执行/复核、门禁评估、自动批准）。
- **decision**：智能体的提议与决定；L1 策略自动批准，L2/L3 等人确认；批准后由 worker 执行，失败会记录原因。
- **worker**：独立容器消费事件，不碰钉钉；认领租约 + `event_consumer` 保证同一事件只处理一次，同一提议生成的任务由 `(decision_id, name)` 唯一约束兜底。
- **runner**：独立容器先占空闲槽位再认领 `execution_mode = agent` 的任务，调用 OpenCode Go 或技能沙箱生成产出，写 `run` 记录；负责人仍是人，执行者记录为智能体。
- **复核**：执行完进入「待复核」；确定性检查 + 复核者 agent 给结论。低风险通过直接完成；高风险或关键阶段转「待确认」由项目经理确认；返工最多 2 轮，再不过升级。
- **门禁**：任务完成时按 playbook 模板评估阶段出口条件——必需任务完成、交付物存在、复核通过；结果写 `gate`。通过后生成「开启下一阶段并生成任务」提议；最后一个阶段通过即关闭当前里程碑。
- **自动推进**：L1 自动批准并执行（写 `decided_by=system`、`decision.auto_approved` 事件）；L2 项目详情「阶段推进待确认」卡片由项目经理批准；L3 只有部门经理能批。项目状态按阶段/任务派生：全部阶段完成 → 已结束，有阶段或任务开始 → 进行中，暂停/取消/售后保持人工。
- **知识（M4）**：策划书、任务结果、复核结论自动索引成 `knowledge_doc` / `knowledge_chunk`；检索用 BM25（词频、文档频率、长度归一化、标题/覆盖率/整句/时间加权），返回带 `[K1]` 引用的片段，同一资料最多取 2 段。生成时把引用和项目数据快照写进产出 `meta`，复核按同一编号核对。
- **复核的硬校验（M4）**：产出里的 `[K#]` 必须命中生成时提供的资料，编号不存在直接返工；复核者同时看到生成时的项目数据，避免把真实日期/状态当成编造。
- **回归用例（M4）**：`eval_case` / `eval_run` 保存固定输入、预期和执行结果；runner 用同一套提示词跑复核判断，按确定性规则评分（复核结论、意见关键词、引用有效性）。智能体中心「评测」页可新增、启停、运行用例，查看每次检查项与产出。启用用例最近一次未通过（含未执行、执行中、失败、错误）时，L1 自动推进降级为项目经理确认，写 `eval.health_blocked` 事件并在提议原因里注明。
- **质量与成本（M4）**：评测页汇总复核通过/返工率、平台执行成功率、门禁通过率、按期完成率、自动批准占比、回归通过率、token 与费用（执行 + 评测）；改模型、提示词、技能前先跑回归用例。
- **受控自治（M5）**：三级开关——全局总开关、项目开关、动作开关；项目默认关闭，需要逐项目启用。全局关掉后所有项目立即停止自动动作，已开始的执行不受影响。
- **自动动作（M5）**：`task.mark_delayed` 把过计划完成日的开放任务标记为已延期；`task.auto_assign` 在开启阶段时按能力和负载派单（impl → 软件开发 / 硬件开发，review → 测试，doc.write 仍归项目经理）；`task.auto_split` 按模板 `subtasks` 自动拆子任务；`stage.skip` 跳过模型判断不适用的可选阶段。每个动作写 `autonomy_action`（前后状态、摘要、是否可回滚），同时写领域事件和任务事件；同一动作对同一目标只执行一次。
- **回滚（M5）**：自动动作可回滚——恢复任务原状态、恢复负责人、删除未完成子任务、取消未开始的自动任务、恢复模板估算；已开始执行或已完成的工作不会被自动撤销。回滚后同一动作不会在下一轮扫描中重新执行。
- **例外看板（M5）**：逾期任务、门禁驳回、复核待确认、执行失败、待确认提议集中展示，带项目入口；待确认提议可直接批准 / 拒绝，复核待确认可直接通过 / 退回返工，执行失败可重新排队。人只处理这些例外，低风险动作交给自治。高风险动作仍走 L2/L3 人工确认。
- **效能洞察与校准（M5）**：评测页按任务类型汇总近 90 天完成量、有工时样本数、平均估算 / 实际、偏差和返工，并列出成员在办与逾期负载。`template.calibrate_estimate` 在样本 ≥5、偏差超过 ±30% 时把模板估算调整为平均实际工时（取整到 0.5h），可回滚；默认关闭，需要显式启用。
- **站内通知（M5）**：顶部铃铛显示未读数；待确认提议、复核待确认、门禁驳回、执行失败、任务逾期、任务指派、复核返工、阶段跳过和归档结果都会按人写通知，同一条目只提醒一次，点击直达项目或任务。通知只存工作台，不推送钉钉。
- **智能体配置（M7 起）**：智能体中心只有一个「智能体」页，每行「配置」可改名称、模型名、并发；runner 每次认领任务重新读配置，改名和换模型立即生效。任务类型不再绑定默认执行者，内置提示词模板（agent_skill）已下线，技能统一走技能库。
- **项目执行配置（M7.4）**：项目详情「执行配置」按里程碑列出项目任务类型（日常任务不出现），每行设置 agent / 人工、默认负责人（留空按能力自动派单）和「跳过」（本项目没有该任务时勾选，自动生成和阶段门禁都会忽略它）；解析顺序为里程碑规则 > 项目级规则 > 默认 agent。任务异常（待补充、复核、失败、逾期、归档）只通知任务负责人，项目经理不自动抄送；门禁驳回归项目经理，待确认提议按 L2 / L3 固定权限。转派任务时新旧负责人各收到一条通知，旧负责人的未读通知标记已读，待办与确认权限按新负责人实时生效；已完成/已取消任务不能转派。
- **任务对话（M7.5）**：人工执行的任务详情可以「与 agent 对话」，在持久工作区里继续改文件：每条消息起一个临时容器，单条超时 20 分钟（`NWBD_WS_CHAT_TIMEOUT_SECONDS`），超时保留工作区可继续；对话只改工作区，点「保存为产出」才生成任务产出；对话不进执行监控。右下角有全局「对话」入口，打开后是系统统一对话框：任务详情点「对话」加入，可同时挂多个任务、左右排列，关闭后后台继续，有回复时角标提示，刷新页面恢复已打开的会话；assistant 回复按 Markdown 渲染；每条消息由模型自动判断走「快速回答」（不起容器）还是「工作区执行」（需要读写文件时起沙箱）；任务完成删工作区、保留对话文本。
- **待办与台账（M7.3）**：我的待办 = 待处理（按处理人过滤：任务级归负责人，门禁归项目经理，L3 提议归部门经理）+ 执行监控（台账同款列表，最近 10 条）；智能体中心的「台账」按项目汇总提议、门禁、复核、执行和任务动作，「日志」为只读领域事件。
- **合同阶段对齐（M6）**：合同实施项目改为 11 个阶段（项目策划、需求分析、系统设计、硬件设计、采购生产、开发实现、测试出厂、现场调试、交付试用、合同验收、整改结项）。项目策划阶段包含 TT01–TT06（项目策划、首次对接、开发计划、测试计划、配置管理计划、质量保证计划）；硬件设计、现场调试是可选阶段；采购生产是正常阶段，启动后生成 TT34「项目硬件采购清单」任务，完成后由项目经理批准发起钉钉采购审批。
- **采购审批（M8）**：采购生产阶段不再跳过；`TT34` 任务（平台执行）完成后，流程管家提一条 L2 提议「为〈项目〉发起采购审批」，项目经理批准后以其钉钉身份发起钉钉「采购」审批。表单按控件 label 自动填：所属公司、申请人、部门、项目编号（关联当前项目的 03 合同审批实例）、采购类型（默认项目采购）、申请事由、金额（策划书硬件费用，元）、采购清单（清单链接）、备注；流程编码和 label 覆盖走 `NWBD_WS_PROCUREMENT_*`。发起成功即完成任务并评估门禁，进入开发实现；后续拒绝/撤销只通知项目经理，不回退流程。
- **项目策划执行（M6）**：合同项目可由管理员按合同实例补建；`TT01` 任务默认交给项目策划执行者。执行者按官方《项目策划任务书》骨架生成 docx（9 张表）、平台自检解析，草稿只存本系统；复核通过且 04 项目策划审批通过后，上传文件管理、写 `project_plan`、回填阶段计划和预算，最后删除本地草稿。
- **首阶段自动下发（M7.6）**：项目创建（`project.created`）后流程管家自动开启首个阶段；**项目策划阶段只下发 TT01**，TT02–TT06 在策划书归档后由部门经理的 L3 提议确认生成，按项目执行配置的负责人和执行方式创建。没有在任项目经理时不派单，给部门经理一条待办。worker 建任务时会合并任务类型绑定的技能（`task_type_skill`），自动生成的任务和手工下发拿到同一套技能。
- **项目策划合同初稿（M7.6）**：03 合同审批表单的「合同初稿文件存放位置」可以填文件管理项目页面链接（`https://files.nwbd.net/projects/<id>`）或文件直链，建项目时存进 `project.contract_draft_url`。页面链接用文件管理公开接口列目录（`NWBD_WS_FILE_MANAGE_PUBLIC_BASE` / `NWBD_WS_FILE_MANAGE_PUBLIC_TOKEN`），优先「售前与合同签订」里的合同初稿（名称含初稿 > 合同 > 协议，取最新 docx/pdf，排除研发系统自己的产出），现场生成 5 分钟下载地址后取文件；直链直接下载。TT01 技能执行前自动带入作为输入（上限 50MB），下载失败转「待补充」并写明原因；合同项目没有初稿地址时同样转「待补充」。
- **文件管理切线上（M7.6）**：本系统只保留一个文件管理访问令牌（公开接口）；合同初稿读取、任务产出归档、策划书/产出下载都走线上 `files.nwbd.net` 的公开 API，本地不再运行文件管理服务。归档按合同实例在公开项目列表里找项目 ID，再按任务类型的归档目录上传；上传和下载地址都现场生成，不依赖别人复制的 5 分钟链接。
- **技能输入预检（M7.6）**：技能包可以带 `scripts/preflight.py`，沙箱在调用 OpenCode 之前先跑；输出 `NEEDS_INPUT:` 时任务直接转「待补充」，不启动模型。项目策划技能用它检查合同初稿内容：技术范围/建设内容是硬门槛，再覆盖技术指标、交付/验收、工期、合同条款中的 2 项；技术指标允许缺失。只识别到评审意见时拦住，避免模型硬编。
- **04 审批提议（M7.6）**：合同项目自动生成 TT01 后，流程管家提一条 L3 提议「为〈项目〉发起 04 项目策划审批」，只有研发部部门经理能批准；批准后以其钉钉身份发起 04，项目经理取 TT01 负责人。复核通过但审批未通过时任务停在「待审批」；审批未发起时停在「待发起」。
- **技能输入声明（M7.6）**：技能包 `SKILL.md` frontmatter 可写 `inputs: none` / `optional`，不写默认必须补输入；项目策划任务默认不强制。

- **归档状态（M6）**：文件管理上传失败时任务停在「待归档」，保留草稿、不完成、不触发门禁，任务详情和例外看板显示原因并可重试；合同项目严格归档，平台自建项目回退「平台存储」。
- **任务执行方式（M7）**：每个任务带 execution_mode（agent / human），默认 agent；管家创建和人工创建都默认 agent，人工可在下发时或任务详情里改成人工。执行方式与是否绑定技能无关。runner 先拿到空闲槽位再认领，认领即执行，不会预领一堆任务排队；认领时才写入 executor_actor_id。
- **技能输入区（M7）**：技能缺输入时任务转「待补充」，任务详情和例外看板可以上传文件、填写备注，保存后继续执行。输入文件单独存 `task_skill_input_*`，和任务产出时间线分开；任务完成后清理文件内容，只保留文件名/备注/提交人等元数据。
- **技能输入契约（M7）**：第一版用「任务输入空间 + 自然语言备注」，不做按 skill 的字段表单；沙箱在 `workspace/inputs/` 读文件，在 `NOTES.md` 读备注；输入文件与任务产出分开存，任务完成后清理文件内容、保留元数据。
- **技能解析与下载（M7）**：执行时按 `task_skill` / `task_type_skill` 的 name 实时解析技能库当前发布版，下载 zip、校验 sha256、按 `name@sha` 缓存到 `skill_cache` 卷，并把实际版本写进 `run.skill_name/skill_version/skill_sha`。
- **技能执行沙箱（M7）**：runner 是控制面，每个技能任务 `docker run` 一个一次性 `nwbd-sandbox` 容器（镜像预装 OpenCode CLI、Python、python-pptx/docx、LibreOffice、中文字体）。沙箱不连数据库、不认领任务，`docker cp` 导入 `inputs/ skill/ PROMPT.md NOTES.md`，跑完取回 `output/` 和 `result.json`。缺输入返回 `needs_input` 转「待补充」，失败重试 2 次后停在「执行失败」。超时 60 分钟，到点已有产出仍按成功回收；复核判返工先转人工确认，不自动重跑。详见 `deploy/sandbox/README.md`。
- **技能产出的复核与归档（M7）**：复核者读 pptx 每页文字和技能自检 `qa.md`，不直接读二进制；通过后合同项目归档到文件管理（按任务类型的归档目录），自建项目留平台存储。
- **平台产出**：没有合同实例的项目也能保存产出（`task_artifact_blob`），下载走平台；有合同的项目后续再补归档到文件管理。

配置：

| 变量 | 默认 | 说明 |
|---|---|---|
| `NWBD_WS_AGENT_ENABLED` | `false` | worker 总开关；本地 compose 默认 `true` |
| `NWBD_WS_AGENT_INTERVAL_SECONDS` | `5` | worker 轮询间隔 |
| `NWBD_WS_RUNNER_ENABLED` | `false` | runner 总开关；本地 compose 默认 `true` |
| `NWBD_WS_RUNNER_INTERVAL_SECONDS` | `5` | runner 轮询间隔 |
| `NWBD_WS_AUTONOMY_INTERVAL_SECONDS` | `300` | 自治扫描间隔；本地 `.env` 可调小便于观察 |
| `NWBD_WS_NOTIFY_INTERVAL_SECONDS` | `60` | 站内通知扫描间隔；本地 `.env` 可调小便于观察 |
| `NWBD_WS_MODEL_BASE` | `https://opencode.ai/inference/go` | 模型网关地址 |
| `NWBD_WS_MODEL_NAME` | `deepseek-v4.1-flash` | 模型名 |
| `NWBD_WS_MODEL_API_KEY` | 空 | 模型 API Key；优先于文件 |
| `NWBD_WS_MODEL_API_KEY_FILE` | 空 | 密钥文件；本地 compose 挂载 `~/.config/nwbd-dev-workstation/model.env` |
| `NWBD_WS_MODEL_TLS12` | `false` | 强制 TLS 1.2（某些 Docker 桥接网络下 TLS 1.3 握手超时） |
| `MODEL_HOST_IP` | `104.18.11.66` | 本地 compose 固定 `opencode.ai` 的可用 IP（只影响本地 runner/worker，生产不用） |
| `NWBD_WS_PROCUREMENT_PROCESS_CODE` | `PROC-RIYJB6OV-…` | 钉钉「采购」审批流程编码，采购清单任务完成后由项目经理批准发起 |
| `NWBD_WS_PROCUREMENT_TYPE` | `项目采购` | 采购类型下拉的提交值，必须与钉钉模板选项完全一致 |
| `NWBD_WS_PROCUREMENT_COMPANY` | `诺维北斗` | 所属公司下拉的提交值 |
| `NWBD_WS_PROCUREMENT_PROJECT_NO` | `relate` | 项目编号控件：`relate` 关联当前项目审批单，`code` 直接填项目代号 |
| `NWBD_WS_PROCUREMENT_FIELDS` | 空 | 表单控件 label 覆盖（JSON），模板改版时用 |
| `NWBD_WS_FILE_MANAGE_BASE` | `http://nwbd-fm-api:8000` | 文件管理内部地址；本地 runner 用 `http://127.0.0.1:8082` |
| `NWBD_WS_FILE_MANAGE_TOKEN` | 空 | 文件管理内部令牌，归档必填 |
| `NWBD_WS_FILE_MANAGE_PUBLIC_BASE` | `https://files.nwbd.net` | 线上文件管理公开接口 |
| `NWBD_WS_FILE_MANAGE_PUBLIC_TOKEN` | 空 | 文件管理用户令牌（30 天）；初稿读取、归档和下载都用它 |
| `NWBD_WS_SKILLS_BASE` | `http://8.160.178.247:18138` | 技能库地址，执行时按名称取当前发布版 |
| `NWBD_WS_SKILL_CACHE_DIR` | `/var/lib/nwbd/skills` | 技能包缓存目录（按 `name@sha256` 存） |
| `NWBD_WS_SANDBOX_ENABLED` | `false` | 技能沙箱开关；本地 compose 默认 `true` |
| `NWBD_WS_SANDBOX_IMAGE` | `nwbd-sandbox:latest` | 沙箱镜像 |
| `NWBD_WS_SANDBOX_WORKDIR` | `/var/lib/nwbd/workspaces` | 任务工作区根目录 |
| `NWBD_WS_SANDBOX_NETWORK` | `host` | 沙箱容器网络 |
| `NWBD_WS_SANDBOX_MEMORY` / `_CPUS` | `4g` / `2` | 单任务资源上限 |
| `NWBD_WS_SANDBOX_TIMEOUT_SECONDS` | `3600` | 单任务超时；到点已有产出按成功回收 |
| `NWBD_WS_SANDBOX_EXTRA_HOST` | 空 | 固定 `opencode.ai` 的 IP，写成 `opencode.ai:1.2.3.4` |

本地 `deploy/.env` 里的 `MODEL_ENV_FILE` 指向用户目录的密钥文件；生产把 `NWBD_WS_MODEL_API_KEY` 放 `.env.server`（或同样挂载密钥文件），不要写进仓库。

本地 runner 和 worker 用 host 网络并固定 `opencode.ai` 的 IP，绕开 Docker Desktop 桥接网络访问 Cloudflare 的 TLS 超时；IP 写在 `deploy/.env` 的 `MODEL_HOST_IP`，Cloudflare 地址不可用时改这里即可。生产 runner/worker 仍用 bridge 网络。

页面：侧边栏 → 我的待办（待处理例外 + 执行监控，可直接批准 / 拒绝待确认提议）；智能体中心（智能体 / 流程 / 台账 / 知识 / 评测 / 自治 / 日志；台账按项目汇总提议、门禁、复核、执行和任务动作，日志为只读领域事件）；顶部铃铛为站内通知；任务详情的「执行方式」「技能输入」「复核」「归档」卡片；项目详情的「阶段推进待确认」和「门禁」列。

演示链路：

1. 项目策划任务完成 → `task.completed` → worker 评估项目策划门禁（必需任务、交付物、复核）→ 门禁通过生成提议（附需求分析的任务草案）：
   - L1：自动批准并执行，需求分析直接开始、任务生成；
   - L2：项目详情「阶段推进待确认」由项目经理批准；
   - L3：只有部门经理能批。
   需求分析全部任务完成后门禁通过，再推进系统设计；重复执行不会重复建任务。
2. 合同审批通过后自动建项目 → 流程管家自动生成首个阶段任务（TT01–TT06）→ 部门经理批准 04 提议并发起审批 → TT01 技能读合同初稿生成 docx 草稿 → 复核 → 审批和复核都通过后上传文件管理、回填阶段计划和预算、删除本地草稿；归档失败停在「待归档」，可重试。
3. 智能体中心 → 自治 → 开启全局和某个项目的自治 → worker 下一轮扫描：过计划完成日的任务自动标记为已延期；阶段开启时按能力和负载派单、按模板拆子任务（需开启对应动作）；可选阶段由模型判断后跳过。动作写入「最近自动动作」，可回滚。待办页集中展示逾期、门禁驳回、复核待确认、执行失败、待归档、待补充和待确认提议，并可直接批准 / 拒绝 / 重试。
3. 智能体中心 → 自治 → 开启全局和某个项目的自治 → worker 下一轮扫描：过计划完成日的任务自动标记为已延期；阶段开启时按能力和负载派单、按模板拆子任务（需开启对应动作）；可选阶段由模型判断后跳过。动作写入「最近自动动作」，可回滚。待办页集中展示逾期、门禁驳回、复核待确认、执行失败、待归档、待补充和待确认提议，并可直接批准 / 拒绝 / 重试。

项目状态由阶段和任务派生：全部阶段完成 → 已结束；有阶段或任务开始 → 进行中；暂停 / 取消 / 售后仍人工设置。

## 3. 关键配置

```dotenv
POSTGRES_PASSWORD=...
DD_CLIENT_ID=...             # 研发工作台自己的钉钉应用（登录与审批共用）
DD_CLIENT_SECRET=...
PUBLIC_BASE_URL=http://127.0.0.1:8090
LOGIN_REDIRECT=http://127.0.0.1:8090/login   # 必须与钉钉后台回调完全一致

# 通讯录全量同步间隔（分钟）
DIRECTORY_SYNC_MINUTES=30

# 线上技能库（nwbd-skills）
SKILLS_BASE=http://8.160.178.247:18138

# 文件管理（nwbd-file-manage）内部接口：任务产出统一归档到那边
# api 容器需加入 Docker 网络 nwbd-link-files-dev
FILE_MANAGE_BASE=http://nwbd-fm-api:8000
FILE_MANAGE_TOKEN=...         # 与文件管理 NWBD_FM_INTERNAL_TOKEN 一致
MAX_UPLOAD_MB=100

# 钉钉审批专用应用（04 项目策划流程：发起 / 状态）
APPROVAL_CLIENT_ID=...
APPROVAL_CLIENT_SECRET=...
APPROVAL_AGENT_ID=...
APPROVAL_PROCESS_CODE=PROC-2E309DC0-76E4-47D4-94C4-F0A2780B4100
CONTRACT_PROCESS_CODE=PROC-ACB82876-19CB-4B99-8FF1-8CAB8EB0223F
APPROVAL_STREAM_ENABLED=true

# 页头「切换用户」：打开后可在真实员工之间切换，便于测试
ACT_AS_ENABLED=true
```

## 4. 钉钉登录回调（必须两侧对齐）

「应用开发 → 登录与分享 → 回调域名」里登记完整 URL，本地和线上都要有：

```
https://files.nwbd.net/login
http://127.0.0.1:8090/login
```

- `LOGIN_REDIRECT` 必须与其中一条**完全一致**（协议、端口、路径）
- **页面地址必须与 `LOGIN_REDIRECT` 一致**，否则钉钉返回 `11021`（二维码在、手机扫完没反应）
- 改 `.env` 后要重启 api
- 排查不要用自动化接管的 Chrome（`navigator.webdriver=true` 会被风控拒）

## 5. 钉钉后台权限

- 「成员信息读权限」→ 钉钉管理员列表（角色同步）
- 通讯录读权限 → 部门列表、部门成员（**全量同步依赖它**）
- 应用可见范围要覆盖研发部与项目部，否则同步不到人
- 权限范围外的部门拉不到；同步只做新增/更新，不会把不可见的人标记离职

## 6. 岗位与权限

**岗位**由钉钉职位映射（规则见 `docs/P0-模型与接口.md`）：项目经理 / 部门经理 / 开发 / 测试 / UI / 其他。
管理员在「系统管理」里改过的岗位会标记为手工值，通讯录同步不再覆盖。

**界面权限** 8 项：我的项目 / 我的待办 / 我的任务 / 资源视图 / 风险管理 / 变更管理 / 困难上报 / 系统管理。
个人未单独配置时按岗位默认；数据范围按角色（部门经理全部、其他人只看自己参与的项目）。

## 7. 接口

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/auth/me` | 当前用户（含 job_type、perms） |
| GET | `/api/users` | 人员列表 |
| PATCH | `/api/users/{id}` | 改岗位 / 级别 / 状态 / 权限 |
| POST | `/api/users/sync` | 手动同步通讯录 |
| GET | `/api/projects` | 项目列表 |
| POST | `/api/projects` | 新建项目 |
| GET | `/api/projects/{id}` | 项目详情 |
| GET | `/api/projects/{id}/plan/file` | 下载项目策划书（平台自建项目也能下） |
| GET | `/api/admin/agents` | 智能体列表 |
| PATCH | `/api/admin/agents/{id}` | 启用 / 停用智能体 |
| GET | `/api/admin/playbooks` | 流程定义（阶段 + 门禁策略） |
| GET | `/api/admin/events` | 领域事件（含待处理统计） |
| GET | `/api/admin/decisions` | 智能体提议 |
| PATCH | `/api/admin/decisions/{id}` | 批准 / 拒绝提议（批准后由 worker 执行） |
| GET | `/api/admin/knowledge?project_id=&q=` | 项目知识库资料与检索 |
| GET | `/api/admin/eval/summary` | 质量与成本看板（含回归通过率） |
| GET | `/api/admin/eval/cases` | 回归用例列表（带最近结果） |
| POST | `/api/admin/eval/cases` | 新建回归用例 |
| PUT | `/api/admin/eval/cases/{id}` | 更新回归用例 |
| PATCH | `/api/admin/eval/cases/{id}` | 启用 / 停用回归用例 |
| DELETE | `/api/admin/eval/cases/{id}` | 删除回归用例 |
| POST | `/api/admin/eval/cases/{id}/run` | 运行用例（runner 异步执行） |
| GET | `/api/admin/eval/runs?case_id=&limit=` | 最近的用例执行记录 |
| GET | `/api/admin/autonomy` | 自治开关、项目开关、最近自动动作 |
| PUT | `/api/admin/autonomy/global` | 保存全局开关与动作开关 |
| PATCH | `/api/admin/autonomy/projects/{id}` | 开关单个项目的自治 |
| POST | `/api/admin/autonomy/actions/{id}/rollback` | 回滚一次自动动作 |
| GET | `/api/admin/exceptions` | 例外看板（逾期 / 门禁 / 复核 / 执行 / 提议） |
| POST | `/api/admin/exceptions/tasks/{id}/retry` | 清除执行错误，重新排队 |
| GET | `/api/admin/insights` | 任务类型估算偏差与成员负载（近 90 天） |
| PATCH | `/api/admin/agents/{id}` | 修改智能体名称 / 模型 / 并发，或启用停用 |
| GET | `/api/admin/ledger` | 台账：按项目汇总的历史时间线 |
| POST | `/api/admin/contracts/{instanceID}/sync` | 按合同审批实例补建/关联项目 |
| POST | `/api/admin/exceptions/tasks/{id}/retry-archive` | 重新排队归档 |
| GET | `/api/notifications?limit=` | 当前用户的站内通知与未读数 |
| PATCH | `/api/notifications/{id}/read` | 标记单条已读 |
| POST | `/api/notifications/read-all` | 全部标记已读 |
| PATCH | `/api/projects/{id}` | 编辑项目信息 |
| PATCH | `/api/projects/{id}/status` | 改项目状态 |
| PATCH | `/api/projects/{id}/risk-flag` | 标记风险标识 |
| PUT | `/api/projects/{id}/managers` | 更换项目经理 |
| POST | `/api/projects/{id}/milestones/plan` | 批量填节点计划 |
| PATCH | `/api/projects/{id}/milestones/{milestoneID}` | 单条里程碑 |
| POST | `/api/projects/{id}/tasks` | 下发任务 |
| PATCH | `/api/projects/{id}/decisions/{decisionId}` | 项目经理 / 部门经理确认阶段推进提议 |
| PATCH | `/api/tasks/{id}/status` | 任务状态流转 |
| PATCH | `/api/tasks/{id}/execution-mode` | 切换 agent / 人工执行 |
| GET | `/api/tasks/{id}/skill-inputs` | 任务技能输入轮次与文件 |
| POST | `/api/tasks/{id}/skill-inputs/{requestId}/submit` | 保存技能输入并继续执行 |
| GET | `/api/tasks/{id}/skill-inputs/files/{fileId}` | 下载技能输入文件 |
| GET | `/api/projects/{id}/candidates` | 可加入的候选人 |
| GET | `/api/my/tasks` | 我的任务看板（统计 / 筛选 / 搜索） |
| GET | `/api/todos` | 我的待办：待处理例外 + 执行监控（`?count=1` 只取计数） |
| GET | `/api/my/tasks/{id}` | 任务详情（含时间线、执行结果） |
| PATCH | `/api/my/tasks/{id}` | 编辑任务内容 |
| PATCH | `/api/my/tasks/{id}/status` | 任务状态流转 |
| POST | `/api/my/tasks/{id}/log` | 记录进展 |
| POST | `/api/my/tasks/{id}/complete` | 提交结果并完成 |
| POST | `/api/my/tasks/{id}/review` | 项目经理确认复核（通过 / 返工） |
| POST | `/api/my/tasks/{id}/execute` | 按技能触发执行（认领） |
| POST | `/api/my/tasks/{id}/artifacts` | 上传产出（multipart，转发文件管理归档；「项目策划」的 .docx 同时解析为策划书） |
| GET | `/api/my/tasks/{id}/artifacts/{artifactId}` | 下载产出（服务端代理文件管理文件流） |
| GET | `/api/task-types` | 任务类型字典（33 项项目任务） |
| GET | `/api/my/tasks/{id}/timesheet` | 工时确认建议 |
| POST | `/api/my/tasks/{id}/timesheet` | 确认工时 |
| GET | `/api/skills` | 技能库列表（代理 nwbd-skills） |
| POST | `/api/projects/{id}/members` | 增加成员 |
| PATCH | `/api/projects/{id}/members/{userID}` | 退出 / 恢复参与 |

## 8. 排查

| 现象 | 处理 |
|---|---|
| 扫码后报 `redirect_uri参数错误` | `LOGIN_REDIRECT` 不在回调列表里，或协议/端口/路径不一致 |
| 二维码在，扫完没反应（`11021`） | 页面地址与 `LOGIN_REDIRECT` 不一致；或用了自动化浏览器 |
| 人员列表为空 | 看日志「通讯录同步完成」；检查通讯录权限范围 |
| 岗位不对 | 钉钉职位没命中关键词，可在系统管理里手工改（改后不再跟随同步） |
| 产出上传失败 | 看返回提示；`docker logs nwbd-ws-api`，检查 `FILE_MANAGE_TOKEN` 与文件管理是否就绪 |
| 角色一直是 member | `43007` 表示缺「成员信息读权限」 |
| 发版后页面还是旧界面 | `index.html` 已设 `no-cache`，仍需浏览器强刷一次（Ctrl+F5）；JS/CSS 文件名带 hash，可长缓存 |

## 9. Skill 包（nwbd-dev-workstation）

`skills/nwbd-dev-workstation/` 是给 agent 用的技能包，按 `nwbd-file-upload` 的令牌约定实现：

```
skills/nwbd-dev-workstation/
├─ SKILL.md
└─ scripts/
   ├─ workstation.ps1   Windows
   └─ workstation.sh    macOS / Linux（需要 jq）
```

命令：`tasks` / `show` / `start` / `log` / `upload` / `subtasks` / `subtask-add` / `subtask-done` / `done` / `skills`。
执行流程（选任务 → 按绑定技能执行 → 子任务 → 产出 → 完成）见 `SKILL.md`。
令牌优先级：`-Token` → `NWBD_WS_TOKEN` → 本地配置 `~/.config/nwbd-dev-workstation/config.json`；没有或过期时退出码 2。
默认平台地址 `http://127.0.0.1:8092`，可用 `-BaseUrl` / `NWBD_WS_BASE_URL` 覆盖。

发布到技能库时把这个目录打包即可（当前仓库里只存源码，不做上传）。

## 10. 下一步
- P4：变更单 + 钉钉审批
- P5：风险 / 困难上报 / 我的待办
- P6：资源视图、项目驾驶舱


# 新服务器部署与发版清单

## 0. 目标形态

- 服务器：`47.95.249.44`
- 域名：`https://devpm.workbench.nwbd.net`
- 使用配置：`deploy/server/docker-compose.server.yml`
- 一个后端镜像 `nwbd-dev-workstation-api:latest`（linux/amd64）跑 4 个服务：
  `api` / `consumer` / `worker` / `runner`
- 测试环境额外跑 `api-mock` + `mock-approval`：
  - 主 `api` 走真实钉钉审批
  - `api-mock` 的审批客户端指向 `mock-approval`，只给 mock 控制台种子/清空数据
  - 控制台入口 `https://devpm.workbench.nwbd.net/mock/`，nginx Basic Auth 保护
- 前端：静态 `dist`，放 `/docker_data/nginx/html/nwbd-dev-workstation/`，由共享 nginx 对外提供 HTTPS
- 后端 API：宿主 `9092`（由安全组限制公网访问），共享 nginx 将 `/api/` 反代到 `host.docker.internal:9092`
- 数据库：宿主 `postgres-dev`（5433）上的 `devpm_workbench` 库，用户 `nwbd_devpm`
  - 不要使用或修改同一实例上的其他库
- 文件：Nextcloud `https://files.workbench.nwbd.net`，根目录 `项目`
- 预览：kkFileView `https://preview.workbench.nwbd.net`
- RabbitMQ：`amqp://47.95.249.44:5672`，生产 vhost 固定 `nw-workbench`，账号 `rabbitmq_admin`（密码只放 `.env.server`）
- 沙箱：`runner` 挂载 `/var/run/docker.sock`，按任务启动一次性 `nwbd-sandbox:latest` 容器
- 跨工作台消息由 `worker` 进程负责：发件箱中继、消费 `nw-workbench-rd.events.queue`、采购智能核对准备作业

## 1. 发布前本地准备

### 1.1 打包新版 nwai / MCP

线上 `/install/nwai-windows.zip` 由 nginx 从前端静态目录直接提供；MCP 代码更新后必须重新打包并放进前端 `public/install`，否则用户安装到的是旧版 MCP。

```bash
cd tools/nwai
npm run pack
cp dist/nwai-windows.zip ../frontend/public/install/nwai-windows.zip
cp install/install-nwai.ps1 ../frontend/public/install/install-nwai.ps1
```

### 1.2 构建前端

```bash
cd frontend
npm ci
npm run type-check
npm run build
```

确认产物中带有：

- 新版页面静态资源
- `dist/install/nwai-windows.zip`（新版 MCP）
- `dist/install/install-nwai.ps1`

### 1.3 构建后端镜像（linux/amd64）

```bash
docker build --platform linux/amd64 \
  -t nwbd-dev-workstation-api:<版本> \
  -t nwbd-dev-workstation-api:latest \
  backend
docker save -o nwbd-dev-workstation-api-<版本>.tar nwbd-dev-workstation-api:latest
```

### 1.4 构建沙箱镜像（linux/amd64）

沙箱镜像包含 LibreOffice、中文字体、Graphviz、Pandoc、Python 文档/表格/PDF 依赖和固定版本 OpenCode。只要 `deploy/sandbox` 有改动，就重新构建：

```bash
docker build --platform linux/amd64 \
  --build-arg APT_MIRROR=http://mirrors.aliyun.com/debian \
  --build-arg PIP_INDEX=https://mirrors.aliyun.com/pypi/simple \
  --build-arg NPM_REGISTRY=https://registry.npmmirror.com \
  -t nwbd-sandbox:latest deploy/sandbox
docker save -o nwbd-sandbox-<版本>.tar nwbd-sandbox:latest
```

当前沙箱已包含：

- LibreOffice：`libreoffice-impress`、`libreoffice-writer`、`libreoffice-core`
- 图形与文档工具：`graphviz`、`pandoc`、`poppler-utils`
- Python：`python-pptx`、`python-docx`、`lxml`、`pillow`、`pymupdf`、`markitdown[docx]`、`openpyxl`、`pypdf`

## 2. 服务器环境准备

- 目录：`/docker_images/nwbd-dev-workstation/deploy/`
- 配置：`.env.server`（不入库）和 `model.env`（只含 `NWBD_WS_MODEL_API_KEY=...`，chmod 600）
- 确认 `.env.server` 中至少包含：
  - `NWBD_WS_PUBLIC_BASE_URL=https://devpm.workbench.nwbd.net`
  - `NWBD_WS_LOGIN_REDIRECT=https://devpm.workbench.nwbd.net/login`
  - `NWBD_WS_CORS_ORIGINS=https://devpm.workbench.nwbd.net`
  - 数据库连接指向 `postgres-dev:5433/devpm_workbench`
  - 钉钉登录/审批、Nextcloud、技能库、模型、预览等凭据
  - RabbitMQ 配置：`NWBD_WS_MQ_URL=amqp://47.95.249.44:5672/`、`NWBD_WS_MQ_VHOST=nw-workbench`、`NWBD_WS_MQ_USER=rabbitmq_admin`、`NWBD_WS_MQ_PASSWORD=<服务器密码>`；队列名可用默认值（`nw-workbench-rd/quality/gmo/production.events.queue`、`nw-workbench-rd.events.dlq`），无需再配置旧 HTTP 通知/入站凭据
- 确认只有这一套新环境在运行；不要同时启动老服务器或第二个 `consumer`；不要连接或发布到总入口队列 `nw-workbench.events.queue`。

## 3. 发版步骤

### 3.1 上传并加载镜像

把 `nwbd-dev-workstation-api-<版本>.tar`、`nwbd-sandbox-<版本>.tar` 上传到 `/docker_images/nwbd-dev-workstation/`，然后：

```bash
docker load -i /docker_images/nwbd-dev-workstation/nwbd-dev-workstation-api-<版本>.tar
docker load -i /docker_images/nwbd-dev-workstation/nwbd-sandbox-<版本>.tar
```

### 3.2 重建测试数据库（推荐）

当前线上都是测试数据，发版时直接重建 `devpm_workbench`，无需保留旧数据，也不需要手工处理历史任务包状态：

1. 先停止新环境应用容器，确保没有数据库连接占用；
2. 只删除并重建 `devpm_workbench` 数据库，保留 `nwbd_devpm` 用户和密码；
3. **不要动 `postgres-dev` 实例上的其他数据库**；
4. 启动新版 `api`，由它自动执行 0001–当前最新（当前为 `0103_mq_workbench`，新增 `mq_outbox`、`mq_processed_event`、`task_assist_prepare_job`）迁移。

### 3.3 启动服务

先启动 API，确认迁移和健康检查成功：

```bash
cd /docker_images/nwbd-dev-workstation/deploy
docker compose -f docker-compose.server.yml up -d --force-recreate api
docker compose -f docker-compose.server.yml ps
docker compose -f docker-compose.server.yml logs --tail=100 api
```

再启动/重建其余服务：

```bash
docker compose -f docker-compose.server.yml up -d --force-recreate \
  api-mock consumer worker runner mock-approval
```

注意：

- `api` 只能有一个
- `consumer` 只能有一个，避免钉钉审批事件重复消费
- `runner` 需要有 `docker.sock` 权限，并能在宿主机上看到 `nwbd-sandbox:latest`
- `api-mock` 与 `mock-approval` 只通过共享 nginx 的 `/mock/` 暴露，不对公网直接发端口

### 3.4 发布前端与 MCP 安装包

把 `frontend/dist/` 下全部内容覆盖到：

```text
/docker_data/nginx/html/nwbd-dev-workstation/
```

确认目录下有新版：

```text
install/nwai-windows.zip
install/install-nwai.ps1
```

如果共享 nginx 配置有修改，执行 `docker exec nginx nginx -t && docker exec nginx nginx -s reload`。

## 4. 验证清单

### 基础

- [ ] `https://devpm.workbench.nwbd.net/api/health` 返回 ok
- [ ] 首页正常，子路由刷新不 404，静态资源为新版本
- [ ] 钉钉扫码登录成功（回调地址已登记）
- [ ] 04 项目策划审批 Stream：任务状态能实时回写
- [ ] 合同审批建项目 → 目录 + 子目录 + 评论正常

### 本次任务包与 MCP 改动

- [ ] 数据库迁移到 `0103_mq_workbench`；存在 `mq_outbox`、`mq_processed_event`、`task_assist_prepare_job`，且 `task_package` 有 `status_description`、`status_updated_at`
- [ ] 任务包状态只有 `待执行 / 执行中 / 已完成`
- [ ] 任务包下方显示最新状态描述、任务包名称、更新时间，更新时覆盖旧描述
- [ ] 编码/自测试任务页面不显示待确认产出和右下角文件产出区
- [ ] `/api/mcp/manifest` 返回 `https://devpm.workbench.nwbd.net/install/nwai-windows.zip`
- [ ] 新安装的 nwai 包含新版 MCP（支持 `task_package_update` 和单任务包 `task_submit`）
- [ ] 本地测试任务：更新任务包描述 → 自动变执行中；提交时自动 commit/push，只把当前任务包置为已完成

### 技能沙箱与文件

- [ ] `docker run --rm nwbd-sandbox:latest sh -c 'which soffice dot pandoc; python3 -c "import openpyxl, pypdf, pptx, docx, lxml, fitz; print(\"ok\")"'` 通过
- [ ] 技能任务能正常启动沙箱并产出；TT34 智能核对、总体技术方案图表、需求分析 Word 产出正常
- [ ] 产出上传 / 归档到 Nextcloud 正常
- [ ] 文件预览 `/onlinePreview` 正常
- [ ] `/mock/` 能打开，种子/清空测试数据正常
- [ ] `consumer` 日志中 Stream 建连/重连后的审批缓存补账无报错
- [ ] `worker` 日志显示 RabbitMQ 队列已就绪、发件箱中继/消费者/准备作业循环已启动
- [ ] 旧 `nw-workbench.events.queue` 未被发布或消费；生产队列 `nw-workbench-quality/gmo/production.events.queue`、`nw-workbench-rd.events.queue` 与死信队列 `nw-workbench-rd.events.dlq` 均为 durable
- [ ] 项目结束（手动/自动）后 `mq_outbox` 先有两条 `pending` 消息，发布成功后变为 `sent`（`rd.project.archived` / `rd.project.closed`）
- [ ] 比价确认/拒绝后接口立即返回成功，`mq_outbox` 生成 `rd.price_compare.result` 并变为 `sent`
- [ ] 向研发队列投递测试事件后创建对应入站事项/待办与智能核对准备作业；重复投递同一 `eventKey` 不重复创建

## 5. 回滚说明

- 旧后端镜像和旧前端静态目录发版前可各保留一份；沙箱旧镜像也可保留一份再加载新镜像。
- 因为测试库会在发版时重建，回滚旧版本时需要同时恢复旧镜像/旧前端，并把 `devpm_workbench` 重建回旧版本启动时能自动迁移的空库，再启动旧 `api`（不要在新库结构上直接跑旧镜像）。
- 如只是防意外，发版前可先 `docker tag nwbd-dev-workstation-api:latest nwbd-dev-workstation-api:rollback-<日期>`，前端目录备份一份。

# 正式环境部署与发版说明（nw-workbench-rd）

## 目标形态

- 服务器：`47.95.249.44`
- Compose 工程名：`nw-workbench-rd`
- 前端：`https://rd.workbench.nwbd.net`，`nw-workbench-rd-web` 容器，宿主端口 `9020`
- 后端：`https://service-rd.workbench.nwbd.net`，`nw-workbench-rd-api` 容器，宿主端口 `9021`
- 数据库：`postgresql://nw_workbench_rd:<DB_PASSWORD>@host.docker.internal:5432/nw_workbench_rd`（`postgres` 实例上的独立研发库）
- Nextcloud：`https://files.workbench.nwbd.net`，根目录 `项目`
- 在线预览：`https://preview.workbench.nwbd.net`，回源地址 `https://service-rd.workbench.nwbd.net`
- 技能库：`https://skills.nwbd.net`
- RabbitMQ：`amqp://47.95.249.44:5672`，生产固定 vhost `nw-workbench`，账号 `rabbitmq_admin`（密码只填 `.env`）
- 沙箱：`nw-workbench-rd-sandbox:latest`
- 服务组成：`web / api / api-mock / consumer / worker / runner / mock-approval`
- 跨工作台消息：`worker` 进程负责发件箱中继、消费 `nw-workbench-rd.events.queue`、采购智能核对准备作业与死信队列 `nw-workbench-rd.events.dlq`
- 正式环境保留 mock 控制台：`https://rd.workbench.nwbd.net/mock/`，nginx Basic Auth 保护；主 `api` 走真实钉钉，只有 `api-mock` 指向 `mock-approval`。

## 服务器目录

```text
/docker_images/nw-workbench-rd/
├─ prod/
│  ├─ docker-compose.yml
│  ├─ .env                 # 不入库，chmod 600
│  ├─ web-nginx.conf
│  ├─ shared-nginx.conf
│  ├─ model.env            # 不入库，chmod 600，只放模型 API Key
│  └─ README.md
├─ nw-workbench-rd-api-<版本>.tar
├─ nw-workbench-rd-web-<版本>.tar
└─ nw-workbench-rd-sandbox-<版本>.tar
```

共享 nginx 配置放到 `/docker_data/nginx/conf.d/nw-workbench-rd.conf`。

## 发布前本地准备

### 前端与后端镜像

```bash
docker build --platform linux/amd64 -t nw-workbench-rd-api:<版本> -t nw-workbench-rd-api:latest backend
docker build --platform linux/amd64 -t nw-workbench-rd-web:<版本> -t nw-workbench-rd-web:latest frontend
docker save -o nw-workbench-rd-api-<版本>.tar nw-workbench-rd-api:latest
docker save -o nw-workbench-rd-web-<版本>.tar nw-workbench-rd-web:latest
```

### 沙箱镜像

```bash
docker build --platform linux/amd64 \
  --build-arg APT_MIRROR=http://mirrors.aliyun.com/debian \
  --build-arg PIP_INDEX=https://mirrors.aliyun.com/pypi/simple \
  --build-arg NPM_REGISTRY=https://registry.npmmirror.com \
  -t nw-workbench-rd-sandbox:latest deploy/sandbox
docker save -o nw-workbench-rd-sandbox-<版本>.tar nw-workbench-rd-sandbox:latest
```

## 发版步骤

1. 上传镜像 tar 与部署文件到 `/docker_images/nw-workbench-rd/`；
2. 服务器执行：

```bash
docker load -i /docker_images/nw-workbench-rd/nw-workbench-rd-api-<版本>.tar
docker load -i /docker_images/nw-workbench-rd/nw-workbench-rd-web-<版本>.tar
docker load -i /docker_images/nw-workbench-rd/nw-workbench-rd-sandbox-<版本>.tar
```

3. 如共享 nginx 配置有变更，覆盖 `/docker_data/nginx/conf.d/nw-workbench-rd.conf` 后执行：

```bash
docker exec nginx nginx -t
docker exec nginx nginx -s reload
```

4. 启动正式服务：

```bash
cd /docker_images/nw-workbench-rd/prod
docker compose up -d --force-recreate
docker compose ps
docker compose logs --tail=100 api
docker compose logs --tail=100 consumer
```

注意：

- `api`、`consumer` 各只能有一个；
- 首次启动空库会自动执行全部迁移（当前最新 `0104_oa_integration`，新增总体对接用户字段/会话来源/`oa_task_mirror`/`oa_outbox`；`0103` 为 MQ 发件箱相关表）；
- 总体工作台对接默认关闭；拿到总体线下签发的 `NWBD_WS_OA_APP_ID` / `NWBD_WS_OA_APP_SECRET` 并在总体登记 `url_base=https://rd.workbench.nwbd.net` 后，按顺序在 `.env` 打开：先 `NWBD_WS_OA_ENABLED=true`（SSO/钉钉 resolve/写操作 check/回到总体），联调通过后再开 `NWBD_WS_OA_TASK_SYNC_ENABLED=true` 与 `NWBD_WS_OA_RECONCILE_ENABLED=true`（需重启 `api` 与 `worker`）；凭据只放服务器 `.env`，不要提交到仓库；
- 执行 `docker compose exec api /usr/local/bin/oa-report` 可全量上报 9 项能力清单（不传 workspace），上报后需总体管理员裁决授权后菜单/写操作才生效；
- `/sso-entry` 位于前端 nginx 根路径，现有 `try_files $uri $uri/ /index.html` SPA fallback 已覆盖；确认 `worker` 启用了总体任务同步/对账开关后再发布；
- 当前生产环境 `NWBD_WS_ACT_AS_ENABLED=true`（页头切换用户）；如不需要可改为 `false` 后重启 `api`；
- 钉钉登录回调已登记为 `https://rd.workbench.nwbd.net/login`；
- `.env` 需配置 RabbitMQ 连接：`NWBD_WS_MQ_URL=amqp://47.95.249.44:5672/`、`NWBD_WS_MQ_VHOST=nw-workbench`、`NWBD_WS_MQ_USER=rabbitmq_admin`、`NWBD_WS_MQ_PASSWORD=<服务器密码>`；队列名可用默认值（`nw-workbench-rd/quality/gmo/production.events.queue`、`nw-workbench-rd.events.dlq`），无需再配置旧 HTTP 通知/入站凭据；
- 不要连接或发布到总入口队列 `nw-workbench.events.queue`；`.env` 修改后重启对应服务即可生效。

## 验证清单

- [ ] `https://rd.workbench.nwbd.net/` 首页正常，子路由刷新不 404
- [ ] `https://rd.workbench.nwbd.net/api/health` 返回 ok
- [ ] `https://service-rd.workbench.nwbd.net/api/health` 返回 ok
- [ ] 钉钉扫码登录正常，回调为 `https://rd.workbench.nwbd.net/login`
- [ ] 审批 Stream 事件与审批缓存补账正常
- [ ] 合同/策划/采购/变更审批流程正常
- [ ] Nextcloud 目录、归档正常
- [ ] `https://preview.workbench.nwbd.net/onlinePreview` 文件预览正常
- [ ] 技能库 `https://skills.nwbd.net` 可访问，技能任务可执行
- [ ] 模型任务可执行，runner 能启动 `nw-workbench-rd-sandbox:latest`
- [ ] `https://rd.workbench.nwbd.net/mock/` 需要 Basic Auth 且可正常打开
- [ ] 人员管理页“同步通讯录”正常
- [ ] 数据库迁移到 `0104_oa_integration`；存在 `mq_outbox`、`mq_processed_event`、`task_assist_prepare_job`、`oa_task_mirror`、`oa_outbox` 与 `app_user.staff_id` 唯一索引
- [ ] 开启 `NWBD_WS_OA_ENABLED` 后「回到总体」可用、写操作 check 生效；关闭时保持旧登录与 ui_perms 行为
- [ ] `worker` 日志显示 RabbitMQ 队列已就绪、发件箱中继/消费者/准备作业循环已启动
- [ ] 不向 `nw-workbench.events.queue` 发布或消费；生产队列 `nw-workbench-quality/gmo/production.events.queue`、`nw-workbench-rd.events.queue` 与死信队列 `nw-workbench-rd.events.dlq` 均为 durable
- [ ] 项目结束（手动/自动）后 `mq_outbox` 先有两条 `pending` 消息，发布成功后变为 `sent`（`rd.project.archived` / `rd.project.closed`）
- [ ] 比价确认/拒绝后接口立即返回成功，`mq_outbox` 生成 `rd.price_compare.result` 并变为 `sent`
- [ ] 向研发队列投递测试事件后创建对应入站事项/待办与智能核对准备作业；重复投递同一 `eventKey` 不重复创建

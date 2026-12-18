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
- 沙箱：`nw-workbench-rd-sandbox:latest`
- 服务组成：`web / api / api-mock / consumer / worker / runner / mock-approval`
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
- 首次启动空库会自动执行全部迁移；
- 当前生产环境 `NWBD_WS_ACT_AS_ENABLED=true`（页头切换用户）；如不需要可改为 `false` 后重启 `api`；
- 钉钉登录回调已登记为 `https://rd.workbench.nwbd.net/login`；
- 外部接口环境变量后续填入 `.env` 后重启对应服务即可生效。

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

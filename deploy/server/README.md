# 新服务器部署清单（47.95.249.44 / devpm.workbench.nwbd.net）

## 0. 目标形态

- 一个镜像：`nwbd-dev-workstation-api:latest`（amd64），跑 5 个容器：
  `api` / `consumer` / `worker` / `runner` / `reconcile`
- 前端：静态 dist，放 `/docker_data/nginx/html/nwbd-dev-workstation/`
- 入口：共享 nginx，域名 `devpm.workbench.nwbd.net`，`/api/` 反代到宿主 `9092`
- 数据库：`postgres-dev`（宿主 5433），新库 `nwbd_workstation`，新用户 `nwbd_ws`
- 文件：Nextcloud `https://files.workbench.nwbd.net`，根目录 `项目`
- 预览：kkFileView `https://preview.workbench.nwbd.net`

## 1. 本地准备（我们）

```bash
# 后端镜像（linux/amd64）
docker build --platform linux/amd64 -t nwbd-dev-workstation-api:latest backend
docker save -o nwbd-dev-workstation-api.tar nwbd-dev-workstation-api:latest

# 沙箱镜像（linux/amd64，含 LibreOffice，较大）
docker build --platform linux/amd64 -t nwbd-sandbox:latest deploy/sandbox
docker save -o nwbd-sandbox.tar nwbd-sandbox:latest

# 前端
cd frontend && npm ci && npm run build
# 产出 frontend/dist → 服务器 /docker_data/nginx/html/nwbd-dev-workstation/
```

另外准备：

- `model.env`（只含 `NWBD_WS_MODEL_API_KEY=...`，chmod 600）
- `.env.server`（参考 `.env.server.example`，密码/密钥由部署人写入）

## 2. 服务器步骤（阿福）

1. 建目录：
   `/docker_images/nwbd-dev-workstation/deploy/`
2. `docker load` 两个 tar
3. 建库建用户（不要动 `infisical_db`）：

   ```sql
   CREATE USER nwbd_ws WITH PASSWORD '<random>';
   CREATE DATABASE nwbd_workstation OWNER nwbd_ws;
   ```

4. 上传 `docker-compose.server.yml`、`.env.server`、`model.env`
5. `docker compose -f docker-compose.server.yml up -d`
   - api 启动时自动跑迁移 0001–0071
6. 上传前端 dist 到 `/docker_data/nginx/html/nwbd-dev-workstation/`
7. 写 `/docker_data/nginx/conf.d/nwbd-dev-workstation.conf`（本目录已带）
8. 证书：
   - `01-http-acme.conf` 的 server_name 加 `devpm.workbench.nwbd.net`
   - `issue.sh` 的 `-d` 列表加同一域名
   - 跑 `issue.sh`，再 `reload.sh`
9. `docker exec nginx nginx -t` 后 reload

## 3. 切换与停旧（需要 owner 点头）

顺序：

1. 先停老服务器 `nwbd-fm-consumer`（防止和新 consumer 抢 03 事件、重复建目录/评论）
2. 新环境验证通过后，再停老服务器 `nwbd-ws-api`、`nwbd-ws-web`
3. 老 file-manage 的钉钉应用订阅按需取消

## 4. 验证清单

- [ ] `https://devpm.workbench.nwbd.net/api/health` 返回 ok
- [ ] 首页静态资源正常，刷新子路由不 404
- [ ] 钉钉扫码登录成功（回调地址已登记）
- [ ] 04 审批 Stream：任务状态能实时回写
- [ ] 合同审批建项目 → 目录 + 14 个子目录 + 评论
- [ ] 文件预览：`/onlinePreview` 能打开项目里的 docx
- [ ] `reconcile` 容器启动日志正常，日/月对账无报错
- [ ] 项目创建通知、启动确认提议、执行配置默认跳过生效
- [ ] 沙箱任务能跑（runner 有 docker.sock、sandbox 镜像已加载）
- [ ] 产出上传 / 归档到 Nextcloud 正常

## 5. 待 owner 确认

- 老服务由阿福停，还是 owner 自己停
- 钉钉应用 `dingt1c8vzpm9tdbvcvr` 的回调地址/可见范围由谁改
- 数据库名/用户是否就用 `nwbd_workstation` / `nwbd_ws`

# 研发工作台对质量部工作台 MQ 消息对接的回复

- **回复方**：研发部工作台（nwbd-dev-workstation）
- **致**：质量部工作台
- **日期**：2026-12-18
- **依据**：《质量部工作台 RabbitMQ 消息对接文档（通用工作台间消息）》v1.0（2026-12-18）

---

## 一、总体结论

1. **研发工作台采用兼容模式**：研发队列 `nw-workbench-rd.events.queue` 同时接收两类消息，质量部现有的**通用工作台间消息格式不需要修改**：
   - **通用工作台间消息**（审核通知、迎审通知、整改提醒、通用发送等）：保持贵方现行格式——无 `eventType`、无 `data`；`eventKey / senderStaffId / link` 为空时省略；`recipients` 必填非空，按贵方分组规则只把 `workbench=rd` 的收件人放入发往研发队列的报文。
   - **研发专项事件 `quality.review.rejected`**：按研发侧固定契约（固定 12 个顶层字段 + `data` 9 个字段、所有字段存在、未使用填 `""`、`recipients=[]`）经 MQ 发送。
2. 研发侧消费端按报文特征分流解析：含 `eventType` 的报文走专项固定契约，不含 `eventType` 且含 `recipients` 的报文走通用消息通道；两条通道独立解析、独立校验、独立落库，互不影响，不会把合法通用消息误判为无效专项消息。
3. 研发侧只关注并消费发往研发队列 `nw-workbench-rd.events.queue` 中发给研发部的消息；贵方向其他部门或其他队列发送消息的方式与范围不在本次联调范围内，按贵方既有规则处理即可。

---

## 二、对贵方 §8.2 待确认事项的答复

### 1. `senderWorkbench` 口径

统一使用总体注册工作台 code **`qa`**：

- 通用工作台间消息：`senderWorkbench=qa`、`senderName=质量部工作台`（与贵方现行实现一致）；
- 研发专项事件 `quality.review.rejected`：同样使用 `senderWorkbench=qa`、`senderName=质量部工作台`，不再使用 `quality`。研发侧同步修订专项对接文档。

### 2. 传输与账号

- **联调与生产统一使用生产环境 vhost `nw-workbench`**，不使用 `nw-workbench-dev`；地址 `amqp://47.95.249.44:5672`，账号 `rabbitmq_admin`，密码线下提供（不写入文档、代码、仓库或日志）。
- 交换机使用默认交换机 `""`，routing key 精确等于目标队列名 `nw-workbench-rd.events.queue`；发送开启 `mandatory=true` 与 publisher confirm。
- TLS（5671）、源 IP 白名单、vhost 最小权限专用账号属于平台侧统一安全加固项，后续由平台统一规划，不阻塞本次联调。

### 3. 可观测性（处理结果查询与失败排查）

- 研发侧暂不提供对外只读查询接口或死信通知接口。
- 专项事件（`quality.review.rejected`）永久无效或重试耗尽的消息会进入研发死信队列 **`nw-workbench-rd.events.dlq`**（包含失败原因、分类、尝试次数与原始消息），并记录研发 `worker` 日志；成功消费会按 `(eventType, eventKey)` 幂等处理。
- 通用消息合法报文会按 `(messageId, staffId)` 幂等落研发侧消息表并投递站内通知；无效报文记录日志/死信，便于排查。
- 排查时请提供：`messageId`、`eventKey`（如有）、发送时间、目标队列、`title`、期望现象与实际现象，双方线下核对。

### 4. `data.projectCode` 校验

- 研发侧暂无对外校验接口。`data.projectCode` 为研发工作台项目台账中的项目代号（例如 `26HT112`），须与研发系统项目 `code` 完全一致。
- 专项事件按 `projectCode` 自动定位项目、TT34/项目经理；项目不存在、找不到对应任务或接收人存在歧义时，消息视为永久无效并进入研发死信队列。
- 联调前双方线下核对当前有效项目代号清单。

### 5. 旧 HTTP 接口与旧凭据

- 研发侧旧的 HTTP 入站接口（含 `/api/public/integrations/quality/review-rejected`）及对应的 `appId/appSecret` 配置已全部删除并作废，不存在 HTTP 回退通道。
- 请贵方同步清理旧文档中的明文凭据与 `QW_RND_*` 旧配置。

### 6. 生产上线前确认

- 生产 vhost `nw-workbench`、目标队列 `nw-workbench-rd.events.queue` 及研发消费端已就绪；死信队列 `nw-workbench-rd.events.dlq` 由研发侧声明维护。
- 研发侧通用消息兼容版本目前尚未上线，**待研发侧兼容版本部署到生产后，再书面通知贵方开始联调/发送**；双方联系人及反馈群线下确认。

---

## 三、研发专项事件 `quality.review.rejected` 切 MQ 说明

贵方 `notifyPm` 目前仍走旧 HTTP，但研发侧旧 HTTP 接口已下线，**请按以下固定契约切到 MQ**（研发侧已支持该事件消费）：

- **目标**：默认交换机 `""`，routing key = `nw-workbench-rd.events.queue`。
- **消息属性**：`content_type=application/json`、`content_encoding=UTF-8`、`delivery_mode=2`（持久化）、`type=workbench.message`、`message_id=messageId`、`timestamp=createdAt`。
- **固定信封 12 字段**（全部存在，不省略、不输出 `null`）：

| 字段 | 取值/说明 |
|---|---|
| `messageId` | UUID v4，每条消息唯一，重试复用 |
| `eventKey` | 业务幂等键，全局唯一，重试复用 |
| `eventType` | 固定 `quality.review.rejected` |
| `senderWorkbench` | 固定 `qa` |
| `senderName` | 固定 `质量部工作台` |
| `senderStaffId` | 触发人 staffId，系统触发填 `""` |
| `title` | 标题；缺省建议「质量审查不通过，请确认」 |
| `content` | 说明/备注 |
| `link` | 可不使用，填 `""` |
| `createdAt` | ISO-8601 带 `+08:00` |
| `recipients` | 固定 `[]`（研发侧按 `projectCode` 定位项目经理） |
| `data` | 固定下 9 个字符串字段 |

- **`data` 固定 9 字段**（全部存在，未使用填 `""`）：
  `projectCode`（必填）、`projectName`、`occurredAt`、`fileUrl`、`dirName`、`source`、`note`、`decision`、`archivedAt`。
- **幂等**：研发侧按 `(eventType, eventKey)` 幂等；重复投递不会重复创建待办。`eventKey` 同一业务事件重试必须复用；新事件用新值。
- **研发侧处理结果**：按 `projectCode` 查项目 → 取当前在任项目经理第一人 → 写入其「我的待办 → 外部入站事项」；不改变项目状态。找不到项目/项目经理等永久无效消息转 `nw-workbench-rd.events.dlq`。

---

## 四、通用工作台间消息接收规则

- 接受贵方现行通用消息格式（含 `recipients` 四字段、可选字段空则省略、无 `eventType/data`、`content` 可为空字符串、`createdAt` 为 ISO-8601 带 `+08:00`），未知字段忽略。
- **接收人过滤**：只处理 `recipients` 中 `workbench` 为空或等于 `rd`、且 `staffId` 非空的收件人；其他工作台收件人忽略。
- **幂等**：研发侧按 `(messageId, staffId)` 去重；同一消息重复投递不会重复落库或重复提醒。
- **校验**：`messageId` 非空、`title` trim 后非空、`recipients` 非空；`createdAt` 作为业务时间保存；`link` 作为站内查看链接保存（如 `/tasks`）。
- 贵方通用消息当前已知限制（同 `eventKey` 失败不自动重发、消费端异常不重投等）研发侧知悉，不要求贵方本轮改造。

---

## 五、联调约定

1. **环境**：联调直接使用**生产环境** vhost `nw-workbench`，不使用 `nw-workbench-dev`；仅验证双方在研发队列 `nw-workbench-rd.events.queue` 上的收发。
2. **开始时间**：待研发侧通用消息兼容版本部署到生产后，由研发侧书面通知贵方再开始联调与发送；在此之前请勿在生产 vhost 触发联调消息。
3. **测试消息标识**：联调期间发送的消息标题请带明显标识（如 `【联调】...`），并提前约定研发侧测试接收人，避免被误当成正式通知。
4. **联调场景**：
   - 通用消息（单部门到研发队列）：确认研发侧对应收件人收到通知，重复投递不重复落库；多部门场景只需确认研发队列收到包含研发收件人的报文；
   - 专项 `quality.review.rejected`：按固定契约发送，确认研发侧生成对应项目经理待办；
   - 缺字段/非法报文：确认研发侧记录日志或进入 `nw-workbench-rd.events.dlq`。
5. **验收后确认**：联调完成后双方书面确认，再正式开启质量部生产侧的各类通知发送（审核通知、迎审通知、整改提醒、通用发送等）。

---

## 六、联系人

| 角色 | 联系人 | 联系方式 |
|---|---|---|
| 质量部工作台对接人 | 【待填写】 | 【待填写】 |
| 研发工作台对接人 | 【待填写】 | 【待填写】 |
| RabbitMQ 运维负责人 | 【待填写】 | 【待填写】 |

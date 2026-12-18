// Package config 读取运行期配置。
//
// 所有值来自环境变量（前缀 NWBD_WS_），密钥不落代码、不进镜像。
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config 是服务运行所需的全部配置。
type Config struct {
	AppName     string
	Environment string
	LogLevel    string
	HTTPAddr    string
	CORSOrigins []string

	DatabaseURL string

	DingTalkTimeout      time.Duration
	DingTalkClientID     string
	DingTalkClientSecret string
	DingTalkCorpID       string
	DingTalkAPIBase      string
	DingTalkOAPIBase     string

	// 审批专用应用（04 项目策划流程）：发起、撤销、状态读取、Stream 订阅
	ApprovalClientID      string
	ApprovalClientSecret  string
	ApprovalAgentID       int64
	ApprovalProcessCode   string
	ApprovalAPIBase       string
	ContractProcessCode   string
	ChangeProcessCode     string
	ApprovalStreamEnabled bool
	// 采购生产阶段：钉钉采购审批
	ProcurementProcessCode string
	ProcurementType        string
	ProcurementCompany     string
	// ProcurementProjectNo 决定「项目编号」控件怎么填：relate=关联当前项目审批单，code=填项目代号
	ProcurementProjectNo string
	// ProcurementFields 是表单控件 label 的 JSON 覆盖，形如 {"company":"所属公司",...}
	ProcurementFields string
	// 合同审批里「项目部经理指派项目经理」节点名称，节点完成即建项目
	ContractAssignNode string

	// PublicBaseURL 是本系统对外地址，用于拼登录页与跳转。
	PublicBaseURL string
	// PreviewBase 是 kkFileView 的对外地址，例如 https://preview.workbench.nwbd.net；留空表示不启用在线预览。
	PreviewBase string
	// PreviewFileBase 是 kkFileView 拉取文件时使用的本站地址；留空则用 PublicBaseURL。
	// 本地 kkFileView 容器访问宿主机时通常要填 http://host.docker.internal:8090。
	PreviewFileBase string
	// PreviewSecret 是预览直链的 HMAC 密钥；留空则进程内随机生成。
	PreviewSecret string
	// PreviewTTLSeconds 是预览直链有效期。
	PreviewTTLSeconds int
	// LoginRedirect 是钉钉扫码登录的 redirect_uri，必须与钉钉后台登记的一致。
	// 留空则用 PublicBaseURL + /login。
	LoginRedirect string
	// ActAsEnabled 打开「切换用户」：登录后可在页头切换成其他真实员工，便于测试。
	ActAsEnabled bool
	TokenTTLDays int
	// nwai 本地执行端
	NwaiEnabled     bool
	NwaiModelShare  bool
	NwaiVersion     string
	NwaiMinOpencode string

	// MaxUploadMB 单文件上限
	MaxUploadMB int
	// ArchiveSource 是项目归档通知 data.source 的取值。
	ArchiveSource string

	// RabbitMQ 跨工作台消息队列（凭据只通过环境变量/未入库 .env 提供）。
	MQURL                      string
	MQVHost                    string
	MQUser                     string
	MQPassword                 string
	MQQueueRD                  string
	MQQueueQuality             string
	MQQueueGMO                 string
	MQQueueProduction          string
	MQQueueRDDLQ               string
	MQPrefetch                 int
	MQOutboxMaxAttempts        int
	MQConsumerMaxAttempts      int
	MQOutboxIntervalSeconds    int
	MQConsumerRetryBaseSeconds int

	// Nextcloud：项目文件的唯一存储（原 nwbd-file-manage 已合并进来）
	NextcloudBase     string
	NextcloudUser     string
	NextcloudPassword string
	NextcloudRoot     string
	NextcloudTimeout  time.Duration

	// 目录建好后回写审批评论
	FileCommentEnabled bool
	// FileCommentUser 是评论人 userId；留空用审批发起人
	FileCommentUser string

	// DevToken 是本地开发接口的令牌；仅 local/test 环境生效
	DevToken string
	// MockContractDocx 是本地 mock 建项目时自动放进「售前与合同签订」的合同文件。
	// 留空则不启用；路径在容器内，需要 compose 挂载。
	MockContractDocx string
	// MockContractName 是上传到 Nextcloud 后使用的文件名；留空取源文件名。
	MockContractName string

	// 线上技能库（nwbd-skills）
	SkillsBase    string
	SkillsToken   string
	SkillsTimeout time.Duration

	// 总体工作台对接（默认关闭，开启后身份/权限/任务镜像按总体口径）
	OAEnabled                 bool
	OABaseURL                 string
	OAAppID                   string
	OAAppSecret               string
	OAWorkspace               string
	OATimeoutConnect          time.Duration
	OATimeoutRead             time.Duration
	OATaskSyncEnabled         bool
	OAReconcileEnabled        bool
	OAReconcileIntervalHours  int
	OASSOSessionHours         int
	OADingTalkSessionDays     int
	OACapabilityReportEnabled bool

	// 智能体 worker：事件消费与提议（M0 只记录，不改项目状态）
	AgentEnabled         bool
	AgentIntervalSeconds int
	// 受控自治扫描间隔（M5）
	AutonomyIntervalSeconds int
	// 站内通知扫描间隔
	NotifyIntervalSeconds int

	// 模型网关（OpenCode Go，OpenAI 兼容）
	ModelBaseURL    string
	ModelAPIKey     string
	ModelAPIKeyFile string
	ModelName       string
	ModelTimeout    time.Duration
	// 模型调用强制 TLS 1.2（某些 Docker 桥接网络下 TLS 1.3 握手会超时）
	ModelTLS12 bool

	// 平台执行 runner：认领 agent 任务并执行
	RunnerEnabled         bool
	RunnerIntervalSeconds int

	// 技能执行沙箱（M7）：技能包缓存 + 一次性容器
	SkillCacheDir  string
	SandboxEnabled bool
	SandboxImage   string
	SandboxWorkDir string
	SandboxNetwork string
	SandboxMemory  string
	SandboxCPUs    string
	SandboxTimeout time.Duration
	// 已退出沙箱容器（孤儿）的每日清理时刻 HH:MM
	SandboxReapAt string
	// 任务对话：单条消息超时与并发
	SandboxExtraHost string
	ChatTimeout      time.Duration
	ChatConcurrency  int
}

// Load 读取并校验配置。缺关键项时返回错误，让容器直接退出而不是带病运行。
func Load() (Config, error) {
	cfg := Config{
		AppName:     env("NWBD_WS_APP_NAME", "nwbd-dev-workstation"),
		Environment: env("NWBD_WS_ENVIRONMENT", "local"),
		LogLevel:    env("NWBD_WS_LOG_LEVEL", "INFO"),
		HTTPAddr:    env("NWBD_WS_HTTP_ADDR", ":8000"),

		DatabaseURL: env("NWBD_WS_DATABASE_URL", "postgresql://dev_workstation:dev_workstation@db:5432/dev_workstation"),

		DingTalkTimeout:      time.Duration(envInt("NWBD_WS_DINGTALK_TIMEOUT_SECONDS", 10)) * time.Second,
		DingTalkClientID:     env("NWBD_WS_DINGTALK_CLIENT_ID", ""),
		DingTalkClientSecret: env("NWBD_WS_DINGTALK_CLIENT_SECRET", ""),
		DingTalkCorpID:       env("NWBD_WS_DINGTALK_CORP_ID", ""),
		DingTalkAPIBase:      strings.TrimRight(env("NWBD_WS_DINGTALK_API_BASE", "https://api.dingtalk.com"), "/"),
		DingTalkOAPIBase:     strings.TrimRight(env("NWBD_WS_DINGTALK_OAPI_BASE", "https://oapi.dingtalk.com"), "/"),

		ApprovalClientID:      env("NWBD_WS_APPROVAL_CLIENT_ID", ""),
		ApprovalClientSecret:  env("NWBD_WS_APPROVAL_CLIENT_SECRET", ""),
		ApprovalAgentID:       int64(envInt("NWBD_WS_APPROVAL_AGENT_ID", 0)),
		ApprovalProcessCode:   env("NWBD_WS_APPROVAL_PROCESS_CODE", "PROC-2E309DC0-76E4-47D4-94C4-F0A2780B4100"),
		ApprovalAPIBase:       strings.TrimRight(env("NWBD_WS_APPROVAL_API_BASE", env("NWBD_WS_DINGTALK_API_BASE", "https://api.dingtalk.com")), "/"),
		ContractProcessCode:   env("NWBD_WS_CONTRACT_PROCESS_CODE", "PROC-ACB82876-19CB-4B99-8FF1-8CAB8EB0223F"),
		ChangeProcessCode:     env("NWBD_WS_CHANGE_PROCESS_CODE", "PROC-CA89833F-7725-4098-811D-9F52F3FDBA4D"),
		ApprovalStreamEnabled: envBool("NWBD_WS_APPROVAL_STREAM_ENABLED", true),

		ProcurementProcessCode: env("NWBD_WS_PROCUREMENT_PROCESS_CODE", "PROC-RIYJB6OV-4J3MFJJ8O47C42WY07Q82-DMYF8F4J-2"),
		ProcurementType:        env("NWBD_WS_PROCUREMENT_TYPE", "项目采购"),
		ProcurementCompany:     env("NWBD_WS_PROCUREMENT_COMPANY", "诺维北斗"),
		ProcurementProjectNo:   env("NWBD_WS_PROCUREMENT_PROJECT_NO", "relate"),
		ProcurementFields:      env("NWBD_WS_PROCUREMENT_FIELDS", ""),
		ContractAssignNode:     env("NWBD_WS_CONTRACT_ASSIGN_NODE", "项目部经理指派项目经理"),

		PublicBaseURL:     strings.TrimRight(env("NWBD_WS_PUBLIC_BASE_URL", "http://127.0.0.1:8090"), "/"),
		PreviewBase:       strings.TrimRight(env("NWBD_WS_PREVIEW_BASE", ""), "/"),
		PreviewFileBase:   strings.TrimRight(env("NWBD_WS_PREVIEW_FILE_BASE", ""), "/"),
		PreviewSecret:     env("NWBD_WS_PREVIEW_SECRET", ""),
		PreviewTTLSeconds: envInt("NWBD_WS_PREVIEW_TTL_SECONDS", 600),
		LoginRedirect:     env("NWBD_WS_LOGIN_REDIRECT", ""),
		ActAsEnabled:      envBool("NWBD_WS_ACT_AS_ENABLED", false),
		TokenTTLDays:      envInt("NWBD_WS_TOKEN_TTL_DAYS", 30),
		NwaiEnabled:       envBool("NWBD_WS_NWAI_ENABLED", true),
		NwaiModelShare:    envBool("NWBD_WS_NWAI_MODEL_SHARE", false),
		NwaiVersion:       env("NWBD_WS_NWAI_VERSION", "0.1.0"),
		NwaiMinOpencode:   env("NWBD_WS_NWAI_MIN_OPENCODE", "2.0.30"),

		MaxUploadMB:   envInt("NWBD_WS_MAX_UPLOAD_MB", 100),
		ArchiveSource: env("NWBD_WS_QUALITY_NOTICE_SOURCE", "rd-workbench"),

		MQURL:                      env("NWBD_WS_MQ_URL", "amqp://47.95.249.44:5672/"),
		MQVHost:                    env("NWBD_WS_MQ_VHOST", "nw-workbench-dev"),
		MQUser:                     env("NWBD_WS_MQ_USER", "rabbitmq_admin"),
		MQPassword:                 env("NWBD_WS_MQ_PASSWORD", ""),
		MQQueueRD:                  env("NWBD_WS_MQ_QUEUE_RD", "nw-workbench-rd.events.queue"),
		MQQueueQuality:             env("NWBD_WS_MQ_QUEUE_QUALITY", "nw-workbench-quality.events.queue"),
		MQQueueGMO:                 env("NWBD_WS_MQ_QUEUE_GMO", "nw-workbench-gmo.events.queue"),
		MQQueueProduction:          env("NWBD_WS_MQ_QUEUE_PRODUCTION", "nw-workbench-production.events.queue"),
		MQQueueRDDLQ:               env("NWBD_WS_MQ_QUEUE_RD_DLQ", "nw-workbench-rd.events.dlq"),
		MQPrefetch:                 envInt("NWBD_WS_MQ_PREFETCH", 3),
		MQOutboxMaxAttempts:        envInt("NWBD_WS_MQ_OUTBOX_MAX_ATTEMPTS", 10),
		MQConsumerMaxAttempts:      envInt("NWBD_WS_MQ_CONSUMER_MAX_ATTEMPTS", 5),
		MQOutboxIntervalSeconds:    envInt("NWBD_WS_MQ_OUTBOX_INTERVAL_SECONDS", 2),
		MQConsumerRetryBaseSeconds: envInt("NWBD_WS_MQ_CONSUMER_RETRY_BASE_SECONDS", 2),

		NextcloudBase:      strings.TrimRight(env("NWBD_WS_NEXTCLOUD_BASE", "https://files.workbench.nwbd.net"), "/"),
		NextcloudUser:      env("NWBD_WS_NEXTCLOUD_USER", ""),
		NextcloudPassword:  env("NWBD_WS_NEXTCLOUD_PASSWORD", ""),
		NextcloudRoot:      env("NWBD_WS_NEXTCLOUD_ROOT", "项目"),
		NextcloudTimeout:   time.Duration(envInt("NWBD_WS_NEXTCLOUD_TIMEOUT_SECONDS", 30)) * time.Second,
		FileCommentEnabled: envBool("NWBD_WS_FILE_COMMENT_ENABLED", true),
		FileCommentUser:    env("NWBD_WS_FILE_COMMENT_USER", ""),
		DevToken:           env("NWBD_WS_DEV_TOKEN", ""),
		MockContractDocx:   env("NWBD_WS_MOCK_CONTRACT_DOCX", ""),
		MockContractName:   env("NWBD_WS_MOCK_CONTRACT_NAME", ""),

		SkillsBase:    strings.TrimRight(env("NWBD_WS_SKILLS_BASE", "http://8.160.178.247:18138"), "/"),
		SkillsToken:   env("NWBD_WS_SKILLS_TOKEN", ""),
		SkillsTimeout: time.Duration(envInt("NWBD_WS_SKILLS_TIMEOUT_SECONDS", 25)) * time.Second,

		OAEnabled:                 envBool("NWBD_WS_OA_ENABLED", false),
		OABaseURL:                 strings.TrimRight(env("NWBD_WS_OA_BASE_URL", "https://workbench.nwbd.net"), "/"),
		OAAppID:                   env("NWBD_WS_OA_APP_ID", ""),
		OAAppSecret:               env("NWBD_WS_OA_APP_SECRET", ""),
		OAWorkspace:               env("NWBD_WS_OA_WORKSPACE", "rd"),
		OATimeoutConnect:          time.Duration(envInt("NWBD_WS_OA_TIMEOUT_CONNECT_SECONDS", 5)) * time.Second,
		OATimeoutRead:             time.Duration(envInt("NWBD_WS_OA_TIMEOUT_READ_SECONDS", 10)) * time.Second,
		OATaskSyncEnabled:         envBool("NWBD_WS_OA_TASK_SYNC_ENABLED", false),
		OAReconcileEnabled:        envBool("NWBD_WS_OA_RECONCILE_ENABLED", false),
		OAReconcileIntervalHours:  envInt("NWBD_WS_OA_RECONCILE_INTERVAL_HOURS", 24),
		OASSOSessionHours:         envInt("NWBD_WS_OA_SSO_SESSION_HOURS", 2),
		OADingTalkSessionDays:     envInt("NWBD_WS_OA_DINGTALK_SESSION_DAYS", 30),
		OACapabilityReportEnabled: envBool("NWBD_WS_OA_CAPABILITY_REPORT_ENABLED", false),

		AgentEnabled:            envBool("NWBD_WS_AGENT_ENABLED", false),
		AgentIntervalSeconds:    envInt("NWBD_WS_AGENT_INTERVAL_SECONDS", 5),
		AutonomyIntervalSeconds: envInt("NWBD_WS_AUTONOMY_INTERVAL_SECONDS", 300),
		NotifyIntervalSeconds:   envInt("NWBD_WS_NOTIFY_INTERVAL_SECONDS", 60),

		ModelBaseURL:    strings.TrimRight(env("NWBD_WS_MODEL_BASE", "https://opencode.ai/inference/go"), "/"),
		ModelAPIKey:     env("NWBD_WS_MODEL_API_KEY", ""),
		ModelAPIKeyFile: env("NWBD_WS_MODEL_API_KEY_FILE", ""),
		ModelName:       env("NWBD_WS_MODEL_NAME", "deepseek-v4.1-flash"),
		ModelTimeout:    time.Duration(envInt("NWBD_WS_MODEL_TIMEOUT_SECONDS", 120)) * time.Second,
		ModelTLS12:      envBool("NWBD_WS_MODEL_TLS12", false),

		RunnerEnabled:         envBool("NWBD_WS_RUNNER_ENABLED", false),
		RunnerIntervalSeconds: envInt("NWBD_WS_RUNNER_INTERVAL_SECONDS", 5),

		SkillCacheDir:    env("NWBD_WS_SKILL_CACHE_DIR", "/var/lib/nwbd/skills"),
		SandboxEnabled:   envBool("NWBD_WS_SANDBOX_ENABLED", false),
		SandboxImage:     env("NWBD_WS_SANDBOX_IMAGE", "nwbd-sandbox:latest"),
		SandboxWorkDir:   env("NWBD_WS_SANDBOX_WORKDIR", "/var/lib/nwbd/workspaces"),
		SandboxNetwork:   env("NWBD_WS_SANDBOX_NETWORK", "host"),
		SandboxMemory:    env("NWBD_WS_SANDBOX_MEMORY", "4g"),
		SandboxCPUs:      env("NWBD_WS_SANDBOX_CPUS", "2"),
		SandboxTimeout:   time.Duration(envInt("NWBD_WS_SANDBOX_TIMEOUT_SECONDS", 3600)) * time.Second,
		SandboxReapAt:    env("NWBD_WS_SANDBOX_REAP_AT", "03:00"),
		SandboxExtraHost: env("NWBD_WS_SANDBOX_EXTRA_HOST", ""),
		ChatTimeout:      time.Duration(envInt("NWBD_WS_CHAT_TIMEOUT_SECONDS", 1200)) * time.Second,
		ChatConcurrency:  envInt("NWBD_WS_CHAT_CONCURRENCY", 2),
	}

	for _, origin := range strings.Split(env("NWBD_WS_CORS_ORIGINS", ""), ",") {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			cfg.CORSOrigins = append(cfg.CORSOrigins, trimmed)
		}
	}

	if cfg.DatabaseURL == "" {
		return cfg, fmt.Errorf("NWBD_WS_DATABASE_URL 不能为空")
	}
	return cfg, nil
}

// MQEnabled 判断 RabbitMQ 连接配置是否完整（密码为空视为未启用）。
func (c Config) MQEnabled() bool {
	return strings.TrimSpace(c.MQURL) != "" &&
		strings.TrimSpace(c.MQUser) != "" &&
		strings.TrimSpace(c.MQPassword) != ""
}

// MQQueues 返回需要幂等声明的全部队列（含研发死信队列）。
func (c Config) MQQueues() []string {
	return []string{
		strings.TrimSpace(c.MQQueueRD),
		strings.TrimSpace(c.MQQueueQuality),
		strings.TrimSpace(c.MQQueueGMO),
		strings.TrimSpace(c.MQQueueProduction),
		strings.TrimSpace(c.MQQueueRDDLQ),
	}
}

// HasDingTalkCredentials 判断是否具备调用钉钉接口的最小条件。
func (c Config) HasDingTalkCredentials() bool {
	return c.DingTalkClientID != "" && c.DingTalkClientSecret != ""
}

// OACredentialsReady 判断是否配置了总体应用凭据（appId + appSecret）。
func (c Config) OACredentialsReady() bool {
	return strings.TrimSpace(c.OAAppID) != "" && strings.TrimSpace(c.OAAppSecret) != ""
}

// OASSOSessionTTL 返回 SSO 会话有效期（默认 2 小时）。
func (c Config) OASSOSessionTTL() time.Duration {
	hours := c.OASSOSessionHours
	if hours <= 0 {
		hours = 2
	}
	return time.Duration(hours) * time.Hour
}

// OADingTalkSessionTTL 返回开启总体对接后钉钉扫码会话有效期（默认 30 天）。
func (c Config) OADingTalkSessionTTL() time.Duration {
	days := c.OADingTalkSessionDays
	if days <= 0 {
		days = 30
	}
	return time.Duration(days) * 24 * time.Hour
}

// HasApprovalCredentials 判断审批专用应用是否可用。
func (c Config) HasApprovalCredentials() bool {
	return c.ApprovalClientID != "" && c.ApprovalClientSecret != ""
}

// HasNextcloudCredentials 判断 Nextcloud 服务账号是否配置完整。
func (c Config) HasNextcloudCredentials() bool {
	return c.NextcloudBase != "" && c.NextcloudUser != "" && c.NextcloudPassword != ""
}

// ModelKey 返回模型 API Key：优先环境变量，其次密钥文件。
// 密钥文件支持单行原始 Key，或 dotenv 形式的 NWBD_WS_MODEL_API_KEY=... / OPENCODE_GO_API_KEY=...
func (c Config) ModelKey() string {
	if key := strings.TrimSpace(c.ModelAPIKey); key != "" {
		return key
	}
	if strings.TrimSpace(c.ModelAPIKeyFile) == "" {
		return ""
	}
	raw, err := os.ReadFile(c.ModelAPIKeyFile)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if idx := strings.Index(line, "="); idx >= 0 {
			name := strings.TrimSpace(line[:idx])
			if name != "NWBD_WS_MODEL_API_KEY" && name != "OPENCODE_GO_API_KEY" {
				continue
			}
			return strings.Trim(strings.TrimSpace(line[idx+1:]), `"'`)
		}
		return strings.Trim(line, `"'`)
	}
	return ""
}

func env(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return fallback
	}
	return parsed
}

func envBool(key string, fallback bool) bool {
	value, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(value))
	if err != nil {
		return fallback
	}
	return parsed
}

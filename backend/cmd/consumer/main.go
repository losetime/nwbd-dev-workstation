// Command consumer 订阅钉钉审批事件（Stream 模式），把审批状态回写到任务。
//
// 使用审批专用应用（04 项目策划流程），与 file-manage 的旧应用互不影响。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	dingstream "github.com/open-dingtalk/dingtalk-stream-sdk-go/client"
	dingevent "github.com/open-dingtalk/dingtalk-stream-sdk-go/event"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/handler"
	dinglogger "github.com/open-dingtalk/dingtalk-stream-sdk-go/logger"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/payload"

	"nwbd-dev-workstation/internal/approvalcache"
	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := newLogger(cfg.LogLevel)

	if !cfg.ApprovalStreamEnabled || !cfg.HasApprovalCredentials() {
		log.Info("审批 Stream 未启用或缺少审批应用凭据，消费者退出")
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("连接数据库失败", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	st := store.New(pool)
	approval := dingtalk.NewApprovalClient(cfg)
	if approval == nil {
		log.Error("审批客户端不可用")
		os.Exit(1)
	}

	cache := approvalcache.New(st, approval, cfg, log)
	dav := nextcloud.New(nextcloud.Config{
		BaseURL:  cfg.NextcloudBase,
		User:     cfg.NextcloudUser,
		Password: cfg.NextcloudPassword,
		Root:     cfg.NextcloudRoot,
		Timeout:  cfg.NextcloudTimeout,
	})
	if dav.Enabled() {
		contractsync.ConfigureFiles(&contractsync.FileSync{
			Store: st, DAV: dav, Commenter: cache, Cfg: cfg, Log: log,
		})
		log.Info("项目目录同步已启用", "nextcloud", cfg.NextcloudBase, "root", cfg.NextcloudRoot)
	} else {
		log.Warn("未配置 Nextcloud 服务账号，项目目录不会自动创建")
	}

	// Stream 连接成功/重连成功后触发一次补账；不做定时轮询。
	catchupCh := make(chan struct{}, 1)
	triggerCatchUp := func() {
		select {
		case catchupCh <- struct{}{}:
		default:
		}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-catchupCh:
				if err := cache.CatchUp(ctx); err != nil {
					log.Warn("审批缓存补账失败", "error", err)
				}
			}
		}
	}()
	dinglogger.SetLogger(&streamSDKLogger{log: log, onReconnect: triggerCatchUp})

	streamClient := dingstream.NewStreamClient(
		dingstream.WithAppCredential(dingstream.NewAppCredentialConfig(cfg.ApprovalClientID, cfg.ApprovalClientSecret)),
		dingstream.WithAutoReconnect(true),
	)
	streamClient.RegisterAllEventRouter(handlerFor(ctx, cfg, st, cache, log))

	log.Info("审批消费者启动", "process_code", cfg.ApprovalProcessCode)
	for {
		if ctx.Err() != nil {
			break
		}
		if err := streamClient.Start(ctx); err != nil {
			log.Error("连接钉钉 Stream 失败", "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
			continue
		}
		log.Info("钉钉 Stream 长连接已建立")
		triggerCatchUp()
		// Start 建立连接后即返回，保持进程存活直到收到退出信号
		<-ctx.Done()
	}
	streamClient.Close()
	log.Info("审批消费者已停止")
}

// streamSDKLogger 把 SDK 日志接入 slog，并在 SDK 内部重连成功时触发一次补账。
type streamSDKLogger struct {
	log         *slog.Logger
	onReconnect func()
}

func (l *streamSDKLogger) Debugf(format string, args ...interface{}) {
	l.log.Debug(fmt.Sprintf(format, args...))
}

func (l *streamSDKLogger) Infof(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	if l.onReconnect != nil && strings.Contains(msg, "StreamClient reconnect success") {
		l.onReconnect()
	}
	l.log.Info(msg)
}

func (l *streamSDKLogger) Warningf(format string, args ...interface{}) {
	l.log.Warn(fmt.Sprintf(format, args...))
}

func (l *streamSDKLogger) Errorf(format string, args ...interface{}) {
	l.log.Error(fmt.Sprintf(format, args...))
}

func (l *streamSDKLogger) Fatalf(format string, args ...interface{}) {
	l.log.Error(fmt.Sprintf(format, args...))
}

func handlerFor(
	parent context.Context, cfg config.Config, st *store.Store, cache *approvalcache.Service, log *slog.Logger,
) handler.IFrameHandler {
	return func(ctx context.Context, df *payload.DataFrame) (*payload.DataFrameResponse, error) {
		header := dingevent.NewEventHeaderFromDataFrame(df)
		if header.EventId == "" {
			return dingevent.NewSuccessResponse()
		}
		if header.EventType != "bpms_instance_change" && header.EventType != "bpms_task_change" {
			return dingevent.NewSuccessResponse()
		}
		data := map[string]any{}
		if df.Data != "" {
			if err := json.Unmarshal([]byte(df.Data), &data); err != nil {
				log.Warn("审批事件体不是合法 JSON", "event", header.EventId, "error", err)
				return dingevent.NewSuccessResponse()
			}
		}
		processCode, _ := data["processCode"].(string)
		processCode = strings.TrimSpace(processCode)
		instanceID, _ := data["processInstanceId"].(string)
		if instanceID == "" {
			return dingevent.NewSuccessResponse()
		}

		// 审批任务事件：合同审批走到「项目部经理指派项目经理」节点时提前建项目。
		if header.EventType == "bpms_task_change" {
			if processCode != cfg.ContractProcessCode {
				return dingevent.NewSuccessResponse()
			}
			activityID, _ := data["activityId"].(string)
			changeType, _ := data["type"].(string)
			log.Info("收到合同审批任务事件", "instance", instanceID, "activity", activityID, "type", changeType)
			if err := recordApprovalEvent(ctx, cache, processCode, header.EventId, header.EventType, instanceID); err != nil {
				log.Error("记录合同审批事件失败", "instance", instanceID, "error", err)
				return dingevent.NewLaterResponse()
			}
			return handleContractTaskChange(ctx, st, cache, log, instanceID, cfg)
		}

		switch processCode {
		case cfg.ApprovalProcessCode:
			return handleTaskApproval(ctx, st, cache, log, processCode, header.EventId, header.EventType, instanceID)
		case cfg.ContractProcessCode:
			return handleContractApproval(ctx, st, cache, log, processCode, header.EventId, header.EventType, instanceID)
		case cfg.ChangeProcessCode:
			return handleChangeApproval(ctx, st, cache, log, processCode, header.EventId, header.EventType, instanceID)
		case cfg.ProcurementProcessCode:
			// 采购审批回写任务状态，与 04 项目策划审批共用同一套逻辑。
			return handleTaskApproval(ctx, st, cache, log, processCode, header.EventId, header.EventType, instanceID)
		default:
			return dingevent.NewSuccessResponse()
		}
	}
}

func recordApprovalEvent(
	ctx context.Context, cache *approvalcache.Service, processCode, eventID, eventType, instanceID string,
) error {
	_, err := cache.RecordEvent(ctx, store.ApprovalEventInput{
		InstanceID:  instanceID,
		ProcessCode: processCode,
		EventID:     eventID,
		EventType:   eventType,
		EventAt:     time.Now(),
	})
	return err
}

// syncCachedApproval 使用已有缓存或按需刷新一次快照，再应用到业务表。
func syncCachedApproval(
	ctx context.Context, st *store.Store, cache *approvalcache.Service, log *slog.Logger,
	instanceID, processCode string,
) (*payload.DataFrameResponse, error) {
	cached, err := st.GetApprovalCache(ctx, instanceID)
	if err != nil {
		log.Error("读取审批缓存失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	if cached != nil && approvalcache.IsTerminalStatus(cached.Status) && cached.DetailsFetchedAt != nil {
		if cache.Applied(cached) {
			return dingevent.NewSuccessResponse()
		}
		if err := cache.Apply(ctx, cached, false); err != nil {
			log.Error("应用审批缓存失败", "instance", instanceID, "error", err)
			return dingevent.NewLaterResponse()
		}
		return dingevent.NewSuccessResponse()
	}
	row, err := cache.Refresh(ctx, instanceID, processCode, store.ApprovalFetchStream)
	if err != nil {
		log.Error("刷新审批快照失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	if err := cache.Apply(ctx, row, false); err != nil {
		log.Error("应用审批缓存失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	return dingevent.NewSuccessResponse()
}

// handleTaskApproval 处理 04 项目策划 / 采购审批的事件，回写任务状态。
func handleTaskApproval(
	ctx context.Context, st *store.Store, cache *approvalcache.Service, log *slog.Logger,
	processCode, eventID, eventType, instanceID string,
) (*payload.DataFrameResponse, error) {
	task, err := st.TaskByApprovalInstance(ctx, instanceID)
	if err != nil {
		log.Error("查询审批对应任务失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	if task == nil {
		return dingevent.NewSuccessResponse()
	}
	if err := recordApprovalEvent(ctx, cache, processCode, eventID, eventType, instanceID); err != nil {
		log.Error("记录任务审批事件失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	return syncCachedApproval(ctx, st, cache, log, instanceID, processCode)
}

// handleContractApproval 处理 03 销售合同签订的事件：通过后自动建项目，撤销/拒绝时打标。
func handleContractApproval(
	ctx context.Context, st *store.Store, cache *approvalcache.Service, log *slog.Logger,
	processCode, eventID, eventType, instanceID string,
) (*payload.DataFrameResponse, error) {
	if err := recordApprovalEvent(ctx, cache, processCode, eventID, eventType, instanceID); err != nil {
		log.Error("记录合同审批事件失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	return syncCachedApproval(ctx, st, cache, log, instanceID, processCode)
}

func handleContractTaskChange(
	ctx context.Context, st *store.Store, cache *approvalcache.Service, log *slog.Logger,
	instanceID string, cfg config.Config,
) (*payload.DataFrameResponse, error) {
	cached, err := st.GetApprovalCache(ctx, instanceID)
	if err != nil {
		log.Error("读取合同审批缓存失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	if cached != nil && approvalcache.IsTerminalStatus(cached.Status) && cached.DetailsFetchedAt != nil {
		if cache.Applied(cached) {
			return dingevent.NewSuccessResponse()
		}
		if err := cache.Apply(ctx, cached, false); err != nil {
			log.Error("应用合同审批缓存失败", "instance", instanceID, "error", err)
			return dingevent.NewLaterResponse()
		}
		return dingevent.NewSuccessResponse()
	}
	row, err := cache.Refresh(ctx, instanceID, cfg.ContractProcessCode, store.ApprovalFetchStream)
	if err != nil {
		log.Error("刷新合同审批快照失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	if err := cache.ApplyContractAssigned(ctx, row, cfg.ContractAssignNode); err != nil {
		log.Error("节点完成建项目失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	return dingevent.NewSuccessResponse()
}

// handleChangeApproval 处理 05 项目变更审批：回写状态，通过后把变更应用到项目。
func handleChangeApproval(
	ctx context.Context, st *store.Store, cache *approvalcache.Service, log *slog.Logger,
	processCode, eventID, eventType, instanceID string,
) (*payload.DataFrameResponse, error) {
	c, err := st.ChangeByInstance(ctx, instanceID)
	if err != nil {
		log.Error("查询审批对应变更失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	if c == nil {
		return dingevent.NewSuccessResponse()
	}
	if err := recordApprovalEvent(ctx, cache, processCode, eventID, eventType, instanceID); err != nil {
		log.Error("记录变更审批事件失败", "instance", instanceID, "error", err)
		return dingevent.NewLaterResponse()
	}
	return syncCachedApproval(ctx, st, cache, log, instanceID, processCode)
}

// newLogger 用标准库文本 handler，容器里直接看。
func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch strings.ToUpper(level) {
	case "DEBUG":
		lv = slog.LevelDebug
	case "WARN":
		lv = slog.LevelWarn
	case "ERROR":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}

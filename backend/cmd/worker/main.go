// Command worker 消费领域事件，运行平台内置智能体的提议与执行循环。
//
// M1：流程管家按 playbook 生成提议；人批准后，worker 开启阶段并按模板生成任务。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/approvalcache"
	"nwbd-dev-workstation/internal/assistprep"
	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/oasync"
	"nwbd-dev-workstation/internal/oatask"
	"nwbd-dev-workstation/internal/planapproval"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/procurement"
	"nwbd-dev-workstation/internal/store"
	"nwbd-dev-workstation/internal/taskpackage"
	"nwbd-dev-workstation/internal/wbmq"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := newLogger(cfg.LogLevel)

	mqEnabled := cfg.MQEnabled()
	oaBackgroundEnabled := cfg.OATaskSyncEnabled || cfg.OAReconcileEnabled
	if !cfg.AgentEnabled && !mqEnabled && !oaBackgroundEnabled {
		log.Info("智能体 worker 未启用（NWBD_WS_AGENT_ENABLED=false、未配置 RabbitMQ 且未开启总体任务同步/对账），退出")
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
	st.SetOATaskSyncEnabled(cfg.OATaskSyncEnabled)

	// 轮询模式（未开 Stream）下由 worker 负责补建项目目录。
	dav := nextcloud.New(nextcloud.Config{
		BaseURL: cfg.NextcloudBase, User: cfg.NextcloudUser, Password: cfg.NextcloudPassword,
		Root: cfg.NextcloudRoot, Timeout: cfg.NextcloudTimeout,
	})

	// 跨工作台 RabbitMQ：发件箱中继 + 研发队列消费者 + 智能核对准备作业，均在 worker 中运行。
	var mqWG sync.WaitGroup
	preparer := assistprep.New(st, dav, log)
	var broker *wbmq.Broker
	startBackground := func() {
		mqWG.Add(1)
		go func() {
			defer mqWG.Done()
			preparer.RunJobs(ctx, 2*time.Second)
		}()
		if oaBackgroundEnabled {
			if !cfg.OACredentialsReady() {
				log.Warn("已开启总体任务同步/对账，但未配置 NWBD_WS_OA_APP_ID / NWBD_WS_OA_APP_SECRET，任务未启动")
			} else {
				oaClient := oa.NewClient(oa.Options{
					BaseURL:        cfg.OABaseURL,
					AppID:          cfg.OAAppID,
					AppSecret:      cfg.OAAppSecret,
					Workspace:      cfg.OAWorkspace,
					ConnectTimeout: cfg.OATimeoutConnect,
					ReadTimeout:    cfg.OATimeoutRead,
					Log:            log,
				})
				if cfg.OATaskSyncEnabled {
					syncer := &oatask.Syncer{Store: st, Client: oaClient, Log: log}
					mqWG.Add(1)
					go func() {
						defer mqWG.Done()
						syncer.Run(ctx)
					}()
				}
				if cfg.OAReconcileEnabled {
					hours := cfg.OAReconcileIntervalHours
					if hours <= 0 {
						hours = 24
					}
					reconciler := &oasync.Reconciler{
						Store: st, Client: oaClient, Log: log,
						Interval: time.Duration(hours) * time.Hour, RunOnBoot: true,
					}
					mqWG.Add(1)
					go func() {
						defer mqWG.Done()
						reconciler.Run(ctx)
					}()
				}
			}
		}
		if !mqEnabled {
			log.Warn("未配置 RabbitMQ 密码，跨工作台消息中继与消费者未启动（仅写入发件箱）")
			return
		}
		broker = wbmq.NewBroker(wbmq.BrokerConfig{
			URL: cfg.MQURL, VHost: cfg.MQVHost, User: cfg.MQUser, Password: cfg.MQPassword,
			Queues: cfg.MQQueues(),
		})
		declareCtx, cancelDeclare := context.WithTimeout(ctx, 10*time.Second)
		if err := broker.DeclareQueues(declareCtx); err != nil {
			log.Warn("RabbitMQ 队列声明失败，将在重连时重试", "error", err)
		} else {
			log.Info("RabbitMQ 队列已就绪", "vhost", cfg.MQVHost)
		}
		cancelDeclare()

		relay := &wbmq.Relay{
			Repo: st, Publisher: broker, Log: log,
			MaxAttempts: cfg.MQOutboxMaxAttempts,
		}
		relayInterval := time.Duration(cfg.MQOutboxIntervalSeconds) * time.Second
		if relayInterval < time.Second {
			relayInterval = 2 * time.Second
		}
		handler := wbmq.NewInboundHandler(st, log)
		genericHandler := wbmq.NewGenericHandler(st, log)
		consumer := &wbmq.Consumer{
			Broker:         broker,
			Queue:          wbmq.QueueOrDefault(cfg.MQQueueRD, wbmq.DefaultQueueRD),
			DLQQueue:       wbmq.QueueOrDefault(cfg.MQQueueRDDLQ, wbmq.DefaultQueueRDDLQ),
			Handler:        handler.Handle,
			GenericHandler: genericHandler.Handle,
			Prefetch:       cfg.MQPrefetch,
			MaxAttempts: cfg.MQConsumerMaxAttempts,
			RetryBase:   time.Duration(cfg.MQConsumerRetryBaseSeconds) * time.Second,
			Log:         log,
		}
		mqWG.Add(2)
		go func() {
			defer mqWG.Done()
			runOutboxRelay(ctx, relay, relayInterval, log)
		}()
		go func() {
			defer mqWG.Done()
			consumer.Run(ctx)
		}()
	}
	startBackground()
	defer func() {
		done := make(chan struct{})
		go func() { mqWG.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			log.Warn("等待跨工作台消息任务退出超时")
		}
		if broker != nil {
			_ = broker.Close()
		}
	}()

	modelName := cfg.ModelName
	if agent, err := st.AgentByRole(ctx, "orchestrator"); err == nil && agent != nil && strings.TrimSpace(agent.ModelName) != "" {
		modelName = agent.ModelName
	}
	modelClient := model.New(cfg.ModelBaseURL, cfg.ModelKey(), modelName, cfg.ModelTimeout, cfg.ModelTLS12)
	approval := approvalcache.New(st, dingtalk.NewApprovalClient(cfg), cfg, log)
	if approval.Enabled() {
		log.Info("审批缓存服务已就绪", "process_code", cfg.ApprovalProcessCode)
	}

	if dav.Enabled() {
		contractsync.ConfigureFiles(&contractsync.FileSync{
			Store: st, DAV: dav, Commenter: approval, Cfg: cfg, Log: log,
		})
	}

	if !cfg.AgentEnabled {
		log.Info("智能体 worker 未启用（NWBD_WS_AGENT_ENABLED=false），仅运行跨工作台消息任务")
		<-ctx.Done()
		log.Info("worker 已停止")
		return
	}

	interval := time.Duration(cfg.AgentIntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	autonomyInterval := time.Duration(cfg.AutonomyIntervalSeconds) * time.Second
	if autonomyInterval < 30*time.Second {
		autonomyInterval = 5 * time.Minute
	}
	notifyInterval := time.Duration(cfg.NotifyIntervalSeconds) * time.Second
	if notifyInterval < 10*time.Second {
		notifyInterval = time.Minute
	}
	// 审批状态由 consumer 的 Stream 事件回写；Stream 建连/重连时由 approvalcache 自动补账，不再在 worker 里轮询。
	log.Info("智能体 worker 已启动", "interval", interval,
		"autonomy_interval", autonomyInterval, "notify_interval", notifyInterval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastAutonomy := time.Time{}
	lastNotify := time.Time{}

	for {
		if n, err := processBatch(ctx, st, log, modelClient, approval, cfg); err != nil {
			log.Error("处理领域事件失败", "error", err)
		} else if n > 0 {
			log.Info("已处理领域事件", "count", n)
		}
		if time.Since(lastAutonomy) >= autonomyInterval {
			lastAutonomy = time.Now()
			runAutonomySweep(ctx, st, log)
		}
		if time.Since(lastNotify) >= notifyInterval {
			lastNotify = time.Now()
			runNotificationScan(ctx, st, log)
		}
		select {
		case <-ctx.Done():
			log.Info("智能体 worker 已停止")
			return
		case <-ticker.C:
		}
	}
}

func processBatch(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	approval *approvalcache.Service, cfg config.Config,
) (int, error) {
	return st.ProcessEvents(ctx, "orchestrator.v1", 20, func(ctx context.Context, e store.Event) error {
		switch e.Type {
		case "project.created":
			return handleProjectCreated(ctx, st, log, e)
		case "task.completed":
			return handleTaskCompleted(ctx, st, log, client, approval, cfg, e)
		case "task.created":
			return handleCodingTaskCreated(ctx, st, log, client, e)
		case "task.plan_approved":
			return handleTaskCompleted(ctx, st, log, client, approval, cfg, e)
		case "task.procurement_ready":
			return handleProcurementReady(ctx, st, log, approval, cfg, e)
		case "project.personnel_updated":
			return issueReadyTasks(ctx, st, log, e.ProjectID)
		case "decision.approved":
			return handleDecisionApproved(ctx, st, log, client, approval, cfg, e)
		default:
			return nil
		}
	})
}

// handleCodingTaskCreated 编码/自测试任务创建后自动拆出模块任务包。
// 任务本身仍按人机协同执行；这里只准备任务包，失败不阻塞任务创建。
func handleCodingTaskCreated(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client, e store.Event,
) error {
	task, err := st.GetBoardTask(ctx, e.AggregateID)
	if err != nil || task == nil || !store.IsCodingTaskType(task.TaskTypeCode) {
		return err
	}
	existing, err := st.ListTaskPackages(ctx, task.ID)
	if err != nil {
		log.Warn("读取任务包失败，跳过自动拆包", "task", task.ID, "error", err)
		return nil
	}
	if len(existing) > 0 {
		return nil
	}
	if client == nil || !client.Enabled() {
		_ = st.AddTaskEvent(ctx, task.ID, "package", "模型未配置，任务包未自动生成", "", "system", "warn", task.AttemptCount)
		return nil
	}
	modules, err := taskpackage.GenerateForTask(ctx, st, client, task.ProjectID, task.ID)
	if err != nil {
		log.Warn("自动拆任务包失败", "task", task.ID, "error", err)
		_ = st.AddTaskEvent(ctx, task.ID, "package", "任务包自动生成失败："+err.Error(), "", "system", "warn", task.AttemptCount)
		return nil
	}
	if len(modules) == 0 {
		_ = st.AddTaskEvent(ctx, task.ID, "package", "任务包自动生成失败：模型没有拆出模块", "", "system", "warn", task.AttemptCount)
		return nil
	}
	created, err := taskpackage.SaveModules(ctx, st, task, modules)
	if err != nil {
		log.Warn("保存自动任务包失败", "task", task.ID, "error", err)
		_ = st.AddTaskEvent(ctx, task.ID, "package", "任务包自动保存失败："+err.Error(), "", "system", "warn", task.AttemptCount)
		return nil
	}
	_ = st.AddTaskEvent(ctx, task.ID, "package",
		fmt.Sprintf("任务包已自动生成：%d 个模块", len(created)), "", "system", "success", task.AttemptCount)
	emit(ctx, st, log, "system", "", "task.packages_generated", "task", task.ID, task.ProjectID, map[string]any{
		"packages": len(created), "task_type_code": task.TaskTypeCode,
	})
	return nil
}

// handleTaskCompleted 任务完成 → 评估所属阶段门禁；通过则提议开启下一阶段。
//
// 项目策划阶段特殊：TT01 创建时自动发起 04 项目策划审批；任务完成后等待审批通过，
// 再按执行配置生成 TT02–TT06，避免一建项目就把 6 个任务全压给项目经理。
func handleTaskCompleted(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	approval *approvalcache.Service, cfg config.Config, e store.Event) error {
	var payload struct {
		Stage        string `json:"stage"`
		TaskTypeCode string `json:"task_type_code"`
	}
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return nil
	}
	projectID := strings.TrimSpace(e.ProjectID)
	if projectID == "" {
		return nil
	}
	stage := strings.TrimSpace(payload.Stage)
	taskType := strings.TrimSpace(payload.TaskTypeCode)
	// 产出类完成事件没有 stage/task_type，按任务 ID 回查。
	if stage == "" || taskType == "" {
		if task, err := st.GetBoardTask(ctx, e.AggregateID); err == nil && task != nil {
			if stage == "" {
				stage = task.Stage
			}
			if taskType == "" {
				taskType = task.TaskTypeCode
			}
		}
	}
	if stage == "" {
		return nil
	}

	project, err := st.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	if project == nil {
		return nil
	}
	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil {
		return err
	}

	// 采购生产：硬件采购清单完成后先提「发起采购审批」，审批发起前不评估门禁。
	// 审批发起后会再发一次 task.completed，那时任务已带审批实例，正常走门禁。
	if taskType == store.TaskTypeProcurementListCode {
		handled, err := handleProcurementListCompleted(ctx, st, log, approval, cfg, project, e.AggregateID)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
	}

	// 不论是不是当前阶段，都先按前置依赖检查有没有可以下发的任务。
	if err := issueReadyTasks(ctx, st, log, projectID); err != nil {
		log.Warn("按依赖处理任务失败", "project", projectID, "error", err)
	}

	// 并行支线阶段：不评估阶段门禁、不推进下一阶段；任务全部完成时只更新自己的里程碑。
	if isParallelStage(book, stage) {
		return finishParallelStage(ctx, st, log, cfg, projectID, stage)
	}

	// 跨阶段下发的任务或补做的历史任务，不属于当前阶段，不评估该阶段门禁。
	if !stageGateEligible(book, stage, project.CurrentStage) {
		log.Info("任务不属于当前阶段，暂不评估阶段门禁",
			"project", projectID, "task", e.AggregateID, "stage", stage,
			"current_stage", project.CurrentStage)
		return nil
	}

	if taskType == store.TaskTypeProjectPlanCode {
		contractProject := strings.TrimSpace(project.ContractInstanceID) != ""
		if t, err := st.GetBoardTask(ctx, e.AggregateID); err == nil && t != nil {
			if contractProject && t.ApprovalStatus != "已通过" {
				// 创建时自动发起失败（例如钉钉暂时不可用）时，任务完成这里再补一次。
				if strings.TrimSpace(t.ApprovalInstanceID) == "" {
					autoStartPlanApproval(ctx, st, log, approval, cfg, project, t.ID, t.OwnerID, "")
				}
				log.Info("项目策划任务已完成，但 04 尚未通过，暂不推进阶段", "task", e.AggregateID)
				return nil
			}
		} else if contractProject {
			return nil
		}
		missing, err := missingStageTaskCodes(ctx, st, projectID, stage)
		if err != nil {
			return err
		}
		if len(missing) > 0 {
			if err := proposeStageTasks(ctx, st, log, projectID, stage, missing); err != nil {
				return err
			}
			log.Info("项目策划书已归档，等待部门经理确认生成其余任务",
				"project", projectID, "stage", stage, "missing", len(missing))
			return nil
		}
	}
	return evaluateStageGate(ctx, st, log, client, approval, cfg, projectID, stage, e.ID)
}

// stageHasPlanTask 判断阶段模板里是否有「项目策划」任务。
func stageHasPlanTask(ctx context.Context, st *store.Store, project *store.Project, stage string) bool {
	if project == nil {
		return false
	}
	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil || book == nil {
		return false
	}
	templates, err := st.ListTaskTemplates(ctx, book.ID, stage)
	if err != nil {
		return false
	}
	for _, tpl := range templates {
		if tpl.TaskTypeCode == store.TaskTypeProjectPlanCode {
			return true
		}
	}
	return false
}

// missingStageTaskCodes 返回阶段里还没生成、且没有被执行配置跳过的非 TT01 任务类型。
func missingStageTaskCodes(ctx context.Context, st *store.Store, projectID, stage string) ([]string, error) {
	project, err := st.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, nil
	}
	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil {
		return nil, err
	}
	if book == nil {
		return nil, nil
	}
	templates, err := st.ListTaskTemplates(ctx, book.ID, stage)
	if err != nil {
		return nil, err
	}
	missing := make([]string, 0, len(templates))
	for _, tpl := range templates {
		if tpl.TaskTypeCode == store.TaskTypeProjectPlanCode {
			continue
		}
		if st.TaskRuleSkipped(ctx, projectID, stage, tpl.TaskTypeCode) {
			continue
		}
		// 按项目全局查重：同类型任务无论挂在哪个阶段、是否人工下发，只要未废弃就不再生成。
		exists, err := st.TaskTypeExistsInProject(ctx, projectID, tpl.TaskTypeCode)
		if err != nil {
			return nil, err
		}
		if !exists {
			missing = append(missing, tpl.TaskTypeCode)
		}
	}
	return missing, nil
}

// proposeStageTasks 给部门经理生成「确认并生成本阶段其余任务」的 L3 提议。
func proposeStageTasks(ctx context.Context, st *store.Store, log *slog.Logger, projectID, stage string, missing []string) error {
	agent, err := st.AgentByRole(ctx, "orchestrator")
	if err != nil {
		return err
	}
	if agent == nil {
		log.Warn("没有启用的流程管家，跳过阶段任务提议", "project", projectID, "stage", stage)
		return nil
	}
	payload, _ := json.Marshal(map[string]any{"stage": stage, "codes": missing})
	_, inserted, err := st.CreateDecision(ctx, store.DecisionInput{
		AgentID: agent.ID, ProjectID: projectID,
		Action: "stage.tasks_generate", TargetType: "stage", TargetID: stage,
		Title:   "生成「" + stage + "」阶段其余任务",
		Reason:  "项目策划书已归档；批准后按项目配置生成其余任务（" + strings.Join(missing, "、") + "），负责人和执行方式可在项目详情里调整。",
		Payload: payload, RiskLevel: "L3",
		IdempotencyKey: "proposal:stage_tasks:" + projectID + ":" + stage,
	})
	if err != nil {
		return err
	}
	if inserted {
		emit(ctx, st, log, "agent", agent.ID, "stage.tasks_proposed", "stage", stage, projectID, map[string]any{
			"codes": missing,
		})
	}
	return nil
}

// executeStageTasks 部门经理批准后，按执行配置生成阶段里还缺的任务。
func executeStageTasks(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	approval *approvalcache.Service, cfg config.Config, d *store.Decision,
) error {
	stage := strings.TrimSpace(d.TargetID)
	if stage == "" {
		return decisionError{"提议没有目标阶段"}
	}
	missing, err := missingStageTaskCodes(ctx, st, d.ProjectID, stage)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		_ = st.MarkDecisionExecuted(ctx, d.ID)
		return nil
	}
	return executeStageStart(ctx, st, log, client, approval, cfg, d, missing...)
}

// evaluateStageGate 按 playbook 模板评估阶段出口条件：
// 必需任务完成 + 交付物存在 + 复核通过；通过后为下一阶段生成提议。
func evaluateStageGate(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	approval *approvalcache.Service, cfg config.Config,
	projectID, stage, eventID string,
) error {
	project, err := st.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	if project == nil {
		return nil
	}
	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil {
		return err
	}
	if book == nil {
		return nil
	}

	// 下一阶段 = 下一个「阻塞」阶段；并行支线阶段不参与阶段推进。
	// 最后一个阶段 nextStage 为空，仍必须评估门禁并完成当前里程碑、结项项目。
	nextStage := nextBlockingStage(book, stage)

	// 下一阶段已经开始/完成，不再重复评估（最后一个阶段没有下一阶段，不做此跳过）。
	milestones, err := st.ListMilestones(ctx, projectID)
	if err != nil {
		return err
	}
	if nextStage != "" {
		for _, m := range milestones {
			if m.Stage == nextStage && m.Status != "未开始" {
				return nil
			}
		}
	}

	templates, err := st.ListTaskTemplates(ctx, book.ID, stage)
	if err != nil {
		return err
	}
	if len(templates) == 0 {
		return nil
	}
	tasks, err := st.StageTaskStatus(ctx, projectID, stage)
	if err != nil {
		return err
	}
	allTypes, err := st.ListTaskTypes(ctx, true)
	if err != nil {
		return err
	}
	typeByCode := make(map[string]*store.TaskType, len(allTypes))
	for i := range allTypes {
		typeByCode[allTypes[i].Code] = &allTypes[i]
	}

	missing := make([]string, 0, 4)
	waiting := make([]string, 0, 4)
	pending := make([]string, 0, 4)
	noDelivery := make([]string, 0, 4)
	pendingReview := make([]string, 0, 4)
	required := make([]map[string]any, 0, len(templates))
	for _, tpl := range templates {
		if st.TaskRuleSkipped(ctx, project.ID, stage, tpl.TaskTypeCode) {
			continue
		}
		required = append(required, map[string]any{
			"name": tpl.Name, "task_type_code": tpl.TaskTypeCode, "capability": tpl.Capability,
		})
		var found *store.StageTask
		for i := range tasks {
			if tasks[i].TaskTypeCode == tpl.TaskTypeCode && tasks[i].Name == tpl.Name {
				found = &tasks[i]
				break
			}
		}
		if found == nil {
			for i := range tasks {
				if tasks[i].TaskTypeCode == tpl.TaskTypeCode {
					found = &tasks[i]
					break
				}
			}
		}
		if found == nil {
			if tt := typeByCode[tpl.TaskTypeCode]; tt != nil && len(tt.DependsOn) > 0 {
				satisfied, err := dependenciesSatisfied(ctx, st, project.ID, book, tt.DependsOn, typeByCode)
				if err != nil {
					return err
				}
				if !satisfied {
					waiting = append(waiting, tpl.Name+"（等待 "+strings.Join(tt.DependsOn, "、")+"）")
					continue
				}
			}
			missing = append(missing, tpl.Name)
			continue
		}
		if found.Status != "已完成" {
			pending = append(pending, found.Name+"（"+found.Status+"）")
			continue
		}
		if found.ReviewStatus != "" && found.ReviewStatus != "通过" {
			pendingReview = append(pendingReview, found.Name+"（"+found.ReviewStatus+"）")
			continue
		}
		if found.Artifacts == 0 && strings.TrimSpace(found.ResultSummary) == "" {
			noDelivery = append(noDelivery, found.Name)
		}
	}

	passed := len(missing) == 0 && len(waiting) == 0 && len(pending) == 0 &&
		len(noDelivery) == 0 && len(pendingReview) == 0
	risk := gateRiskLevel(project, book, nextStage)

	// 回归用例未全绿时，L1 自动推进降级为项目经理确认；评测结果直接约束策略。
	evalFailures := []string{}
	if passed && risk == "L1" {
		healthy, failures, err := st.EvalHealth(ctx)
		if err != nil {
			log.Warn("读取回归用例状态失败，按未通过处理", "error", err)
			risk = "L2"
			evalFailures = []string{"回归用例状态读取失败"}
		} else if !healthy {
			risk = "L2"
			evalFailures = failures
			log.Warn("回归用例未全绿，L1 降级为人工确认", "project", projectID, "failed", failures)
		}
	}

	status := "驳回"
	if passed {
		status = "通过"
	}

	criteria, _ := json.Marshal(map[string]any{
		"stage": stage, "next_stage": nextStage, "required_tasks": required,
		"eval_failures": evalFailures,
	})
	result, _ := json.Marshal(map[string]any{
		"passed": passed, "missing_tasks": missing, "waiting_tasks": waiting,
		"pending_tasks": pending, "pending_reviews": pendingReview,
		"missing_deliverables": noDelivery,
	})
	gateID, err := st.UpsertGate(ctx, projectID, stage, status, risk, criteria, result)
	if err != nil {
		return err
	}
	emit(ctx, st, log, "agent", "", "stage.gate_evaluated", "project", projectID, projectID, map[string]any{
		"gate_id": gateID, "stage": stage, "status": status, "risk_level": risk,
		"next_stage": nextStage, "result": json.RawMessage(result),
	})

	if !passed {
		log.Info("阶段门禁未通过", "project", projectID, "stage", stage,
			"missing", len(missing), "waiting", len(waiting), "pending", len(pending),
			"no_delivery", len(noDelivery), "pending_review", len(pendingReview))
		deriveAndEmit(ctx, st, log, cfg, projectID)
		return nil
	}

	// 注意：resolveNextStage 内部会再取一次「下一个阻塞阶段」，这里必须传当前阶段，
	// 传 nextStage 会再跳一个阶段（例如从项目策划直接跳到系统设计）。
	// 门禁通过即视为本阶段完成：立即写入实际完成时间，不等待下一阶段提议审批。
	for _, m := range milestones {
		if m.Stage == stage && m.Status != "已完成" && m.Status != "不适用" {
			done := "已完成"
			actual := time.Now()
			if err := st.UpdateMilestone(ctx, projectID, m.ID,
				store.MilestoneUpdate{Status: &done, ActualDone: &actual}); err != nil {
				return err
			}
		}
	}

	resolved, err := resolveNextStage(ctx, st, log, client, project, book, stage)
	if err != nil {
		return err
	}
	nextStage = resolved
	if nextStage != "" {
		risk = gateRiskLevel(project, book, nextStage)
		if criteria, err = json.Marshal(map[string]any{
			"stage": stage, "next_stage": nextStage, "required_tasks": required,
			"eval_failures": evalFailures,
		}); err == nil {
			_, _ = st.UpsertGate(ctx, projectID, stage, status, risk, criteria, result)
		}
	}

	// 最后一个阶段：门禁通过即完成当前里程碑，项目状态派生为已结束
	if nextStage == "" {
		for _, m := range milestones {
			if m.Stage == stage && m.Status != "已完成" {
				done := "已完成"
				actual := time.Now()
				if err := st.UpdateMilestone(ctx, projectID, m.ID,
					store.MilestoneUpdate{Status: &done, ActualDone: &actual}); err != nil {
					return err
				}
			}
		}
		emit(ctx, st, log, "agent", "", "stage.completed", "project", projectID, projectID, map[string]any{
			"stage": stage, "gate_id": gateID,
		})
		deriveAndEmit(ctx, st, log, cfg, projectID)
		return nil
	}

	agent, err := st.AgentByRole(ctx, "orchestrator")
	if err != nil {
		return err
	}
	if agent == nil {
		log.Warn("没有启用的流程管家，跳过阶段推进提议", "project", projectID)
		return nil
	}
	nextTemplates, err := st.ListTaskTemplates(ctx, book.ID, nextStage)
	if err != nil {
		return err
	}
	drafts := make([]map[string]any, 0, len(nextTemplates))
	for _, tpl := range nextTemplates {
		// 和执行配置保持一致：跳过的任务不进入提议清单。
		if st.TaskRuleSkipped(ctx, project.ID, nextStage, tpl.TaskTypeCode) {
			continue
		}
		drafts = append(drafts, map[string]any{
			"template_id": tpl.ID, "name": tpl.Name, "task_type_code": tpl.TaskTypeCode,
			"estimate_hours": tpl.EstimateHours, "capability": tpl.Capability,
		})
	}

	evidence, _ := json.Marshal(map[string]any{
		"gate_id": gateID, "stage": stage, "next_stage": nextStage,
		"project_code": project.Code, "trigger_event": eventID,
		"eval_failures": evalFailures,
	})
	reason := "阶段「" + stage + "」门禁通过：必需任务全部完成、交付物齐全、复核通过；批准后开启「" + nextStage + "」并生成 " + strconv.Itoa(len(drafts)) + " 个任务。"
	if len(evalFailures) > 0 {
		reason += " 回归用例未全绿（" + strings.Join(evalFailures, "、") + "），L1 自动推进已降级为项目经理确认。"
		emit(ctx, st, log, "system", "", "eval.health_blocked", "project", projectID, projectID, map[string]any{
			"stage": stage, "next_stage": nextStage, "failed_cases": evalFailures,
		})
	}
	proposal, _ := json.Marshal(map[string]any{
		"stage": nextStage, "project_id": project.ID, "project_name": project.Name, "tasks": drafts,
	})
	decisionID, inserted, err := st.CreateDecision(ctx, store.DecisionInput{
		AgentID:        agent.ID,
		EventID:        eventID,
		ProjectID:      project.ID,
		Action:         "stage.start",
		TargetType:     "stage",
		TargetID:       nextStage,
		Title:          "开启「" + nextStage + "」阶段并生成任务",
		Reason:         reason,
		Evidence:       evidence,
		Payload:        proposal,
		RiskLevel:      risk,
		IdempotencyKey: "proposal:stage_start:" + project.ID + ":" + stage,
	})
	if err != nil {
		return err
	}
	if !inserted {
		deriveAndEmit(ctx, st, log, cfg, projectID)
		return nil
	}
	log.Info("阶段门禁通过，已生成提议", "project", project.ID, "stage", stage, "next", nextStage, "risk", risk)

	if risk != "L1" {
		deriveAndEmit(ctx, st, log, cfg, projectID)
		return nil
	}

	// L1：策略自动批准并执行，不等人工
	if err := st.AutoApproveDecision(ctx, decisionID, "system"); err != nil {
		return err
	}
	d, err := st.GetDecision(ctx, decisionID)
	if err != nil {
		return err
	}
	if d == nil {
		return nil
	}
	if err := executeStageStart(ctx, st, log, client, approval, cfg, d); err != nil {
		var ve decisionError
		if errors.As(err, &ve) {
			return failDecision(ctx, st, log, d, ve.msg)
		}
		return err
	}
	emit(ctx, st, log, "agent", d.AgentID, "decision.auto_approved", "decision", decisionID, projectID, map[string]any{
		"decision_id": decisionID, "risk_level": risk, "action": d.Action, "target_id": d.TargetID,
	})
	log.Info("L1 门禁自动推进", "project", project.ID, "stage", stage, "next", nextStage, "decision", decisionID)
	return nil
}

// deriveAndEmit 派生项目状态；变化时写事件，并在同一事务内为自动结项写入 RabbitMQ 发件箱。
func deriveAndEmit(ctx context.Context, st *store.Store, log *slog.Logger, cfg config.Config, projectID string) {
	status, changed, err := st.DeriveProjectStatusWithOutbox(ctx, projectID,
		func(info store.ProjectStatusInfo, changedAt time.Time) ([]store.OutboxInsert, error) {
			if info.Status != "已结束" {
				return nil, nil
			}
			source := strings.TrimSpace(cfg.ArchiveSource)
			if source == "" {
				source = wbmq.DefaultArchiveSource
			}
			return wbmq.BuildProjectEndedOutbox(wbmq.ProjectEndedOutboxInput{
				ProjectID:     info.ID,
				ProjectCode:   info.Code,
				ProjectName:   info.Name,
				DirName:       info.DirName,
				Source:        source,
				SenderStaffID: "",
				NextcloudBase: cfg.NextcloudBase,
				NextcloudRoot: cfg.NextcloudRoot,
				QualityQueue:  cfg.MQQueueQuality,
				GMOQueue:      cfg.MQQueueGMO,
				Now:           changedAt,
			})
		})
	if err != nil {
		log.Warn("派生项目状态失败", "project", projectID, "error", err)
		return
	}
	if !changed {
		return
	}
	emit(ctx, st, log, "agent", "", "project.status_changed", "project", projectID, projectID, map[string]any{
		"to": status, "automatic": true,
	})
	log.Info("项目状态自动更新", "project", projectID, "status", status)
}

// runOutboxRelay 周期中继发件箱消息到 RabbitMQ。
func runOutboxRelay(ctx context.Context, relay *wbmq.Relay, interval time.Duration, log *slog.Logger) {
	log.Info("RabbitMQ 发件箱中继已启动", "interval", interval)
	for {
		if ctx.Err() != nil {
			return
		}
		if _, err := relay.ProcessOnce(ctx); err != nil && ctx.Err() == nil {
			log.Error("处理发件箱消息失败", "error", err)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// gateRiskLevel 按 playbook 门禁策略给「开启下一阶段」定级。
func gateRiskLevel(project *store.Project, book *store.Playbook, nextStage string) string {
	policy := struct {
		L1MaxAmount    float64  `json:"l1_max_amount"`
		L2MaxAmount    float64  `json:"l2_max_amount"`
		HighRiskFlags  []string `json:"high_risk_flags"`
		CriticalStages []string `json:"critical_stages"`
		MediumStages   []string `json:"medium_stages"`
	}{L1MaxAmount: 50, L2MaxAmount: 200}
	if book != nil {
		_ = json.Unmarshal(book.GatePolicy, &policy)
	}
	for _, flag := range policy.HighRiskFlags {
		if flag == project.RiskFlag {
			return "L3"
		}
	}
	for _, s := range policy.CriticalStages {
		if s == nextStage {
			return "L3"
		}
	}
	amount := 0.0
	if project.ContractAmount != nil {
		amount = *project.ContractAmount
	}
	if policy.L2MaxAmount > 0 && amount > policy.L2MaxAmount {
		return "L3"
	}
	for _, s := range policy.MediumStages {
		if s == nextStage {
			return "L2"
		}
	}
	if policy.L1MaxAmount > 0 && amount > policy.L1MaxAmount {
		return "L2"
	}
	return "L1"
}

// handleDecisionApproved 人批准提议后，由 worker 执行动作。
func handleDecisionApproved(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	approval *approvalcache.Service, cfg config.Config, e store.Event,
) error {
	var payload struct {
		DecisionID string `json:"decision_id"`
	}
	if err := json.Unmarshal(e.Payload, &payload); err != nil || payload.DecisionID == "" {
		return nil
	}
	d, err := st.GetDecision(ctx, payload.DecisionID)
	if err != nil {
		return err
	}
	if d == nil || d.Status != "已批准" {
		return nil
	}

	switch d.Action {
	case "stage.start":
		if err := executeStageStart(ctx, st, log, client, approval, cfg, d); err != nil {
			var ve decisionError
			if errors.As(err, &ve) {
				return failDecision(ctx, st, log, d, ve.msg)
			}
			return err
		}
		return nil
	case "project.start":
		// 部门经理确认启动：开启首个阶段；策划阶段只下发 TT01，其余任务等策划书归档后再确认。
		only := []string(nil)
		if project, err := st.GetProject(ctx, d.ProjectID); err == nil && project != nil &&
			stageHasPlanTask(ctx, st, project, strings.TrimSpace(d.TargetID)) {
			only = []string{store.TaskTypeProjectPlanCode}
		}
		if err := executeStageStart(ctx, st, log, client, approval, cfg, d, only...); err != nil {
			var ve decisionError
			if errors.As(err, &ve) {
				if project, perr := st.GetProject(ctx, d.ProjectID); perr == nil && project != nil {
					notifyStageBlocked(ctx, st, log, project, ve.msg)
				}
				return failDecision(ctx, st, log, d, ve.msg)
			}
			return err
		}
		emit(ctx, st, log, "agent", d.AgentID, "project.started", "project", d.ProjectID, d.ProjectID, map[string]any{
			"decision_id": d.ID, "stage": d.TargetID,
		})
		log.Info("项目已按审批意见启动", "project", d.ProjectID, "stage", d.TargetID, "decision", d.ID)
		return nil
	case "plan.approval_start":
		if err := executePlanApprovalStart(ctx, st, log, approval, cfg, d); err != nil {
			var ve decisionError
			if errors.As(err, &ve) {
				return failDecision(ctx, st, log, d, ve.msg)
			}
			return err
		}
		return nil
	case "stage.tasks_generate":
		if err := executeStageTasks(ctx, st, log, client, approval, cfg, d); err != nil {
			var ve decisionError
			if errors.As(err, &ve) {
				return failDecision(ctx, st, log, d, ve.msg)
			}
			return err
		}
		return nil
	case "task.early_start", "task.cross_stage_issue":
		if err := executeCrossStageIssueDecision(ctx, st, log, d); err != nil {
			var ve decisionError
			if errors.As(err, &ve) {
				return failDecision(ctx, st, log, d, ve.msg)
			}
			return err
		}
		return nil
	case "procurement.approval_start":
		if err := executeProcurementApprovalStart(ctx, st, log, approval, cfg, d); err != nil {
			var ve decisionError
			if errors.As(err, &ve) {
				return failDecision(ctx, st, log, d, ve.msg)
			}
			return err
		}
		return nil
	default:
		return failDecision(ctx, st, log, d, "不支持的动作："+d.Action)
	}
}

// handleProjectCreated 项目建好后由流程管家开启首个阶段并生成任务。
//
// 首个阶段没有门禁事件，必须在这里补上；没有在任项目经理时不派单，给部门经理待办。
func handleProjectCreated(ctx context.Context, st *store.Store, log *slog.Logger, e store.Event) error {
	if strings.TrimSpace(e.ProjectID) == "" {
		return nil
	}
	project, err := st.GetProject(ctx, e.ProjectID)
	if err != nil || project == nil {
		return err
	}
	if project.Status == "已取消" {
		return nil
	}
	// 创建后通知部门经理完善执行配置/补人员，单独通知项目经理关注即可（只发通知，不占待办）。
	notifyProjectSetup(ctx, st, log, project)
	tasks, err := st.ListTasks(ctx, project.ID)
	if err != nil {
		return err
	}
	if len(tasks) > 0 {
		return nil
	}
	stage := strings.TrimSpace(project.CurrentStage)
	if stage == "" {
		return nil
	}
	if !hasActiveManager(ctx, st, project.ID) {
		notifyMissingManager(ctx, st, log, project)
		return nil
	}
	agent, err := st.AgentByRole(ctx, "orchestrator")
	if err != nil || agent == nil {
		log.Warn("没有启用的流程管家，跳过首阶段任务生成", "project", project.ID)
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"stage": stage, "project_code": project.Code, "trigger": "project.created",
	})
	// 项目创建后不直接开始：先给部门经理一条 L3 提议，批准后由 handleDecisionApproved 开局。
	decisionID, inserted, err := st.CreateDecision(ctx, store.DecisionInput{
		AgentID: agent.ID, EventID: e.ID, ProjectID: project.ID,
		Action: "project.start", TargetType: "stage", TargetID: stage,
		Title:   "确认启动项目「" + project.Name + "」",
		Reason:  "项目创建后默认不自动开始；部门经理批准后开启「" + stage + "」并按流程生成任务。",
		Payload: payload, RiskLevel: "L3",
		IdempotencyKey: "proposal:project_start:" + project.ID,
	})
	if err != nil {
		return err
	}
	if !inserted {
		return nil
	}
	// 提议本身会出现在「我的待办」里，不再额外写站内通知，避免同一件事两处提醒。
	emit(ctx, st, log, "agent", agent.ID, "project.start_proposed", "project", project.ID, project.ID, map[string]any{
		"decision_id": decisionID, "stage": stage, "project_code": project.Code,
	})
	log.Info("已提交项目启动提议，等待部门经理确认", "project", project.ID, "stage", stage, "decision", decisionID)
	return nil
}

// hasActiveManager 判断项目是否有在任项目经理。
func hasActiveManager(ctx context.Context, st *store.Store, projectID string) bool {
	managers, err := st.ProjectManagerIDs(ctx, projectID)
	return err == nil && len(managers) > 0
}

// notifyProjectSetup 项目创建后分别通知：
//   - 部门经理：可以调整人员/执行配置，提醒去完善；
//   - 项目经理：不能改人员和执行配置，只提醒关注项目。
//
// 这条只是提醒，不是待办项；同一项目同一类提醒只发一次（dedupe key 带项目 ID）。
func notifyProjectSetup(ctx context.Context, st *store.Store, log *slog.Logger, project *store.Project) {
	managerIDs := map[string]bool{}
	if managers, err := st.ProjectManagerIDs(ctx, project.ID); err == nil {
		for _, uid := range managers {
			if uid != "" {
				managerIDs[uid] = true
			}
		}
	} else {
		log.Warn("读取项目经理失败", "project", project.ID, "error", err)
	}

	bossIDs := map[string]bool{}
	if bosses, err := st.DeptManagerIDs(ctx); err == nil {
		for _, uid := range bosses {
			if uid != "" {
				bossIDs[uid] = true
			}
		}
	} else {
		log.Warn("读取部门经理失败", "project", project.ID, "error", err)
	}

	title := "项目「" + project.Name + "」已创建"
	link := "/projects/" + project.ID

	// 部门经理：负责人员与执行配置，保留原来的操作提醒。
	for uid := range bossIDs {
		if _, err := st.CreateNotification(ctx, uid, "project_setup", title,
			"请检查项目配置，并添加项目人员。", link, "project_setup:"+project.ID); err != nil {
			log.Warn("项目创建提醒写入失败", "project", project.ID, "user", uid, "error", err)
		}
	}

	// 项目经理：只提醒关注；如果同时是部门经理，已经收到上面的操作提醒，不重复发。
	for uid := range managerIDs {
		if bossIDs[uid] {
			continue
		}
		if _, err := st.CreateNotification(ctx, uid, "project_created", title,
			"请关注项目进展。", link, "project_created:"+project.ID); err != nil {
			log.Warn("项目经理项目创建提醒写入失败", "project", project.ID, "user", uid, "error", err)
		}
	}
}

// notifyMissingManager 提醒部门经理补项目经理，避免任务没有负责人。
func notifyMissingManager(ctx context.Context, st *store.Store, log *slog.Logger, project *store.Project) {
	bosses, err := st.DeptManagerIDs(ctx)
	if err != nil {
		log.Warn("读取部门经理失败", "error", err)
		return
	}
	title := "项目「" + project.Name + "」缺少项目经理"
	body := "合同已建项目，但项目成员里没有在任项目经理，无法自动下发任务。请先在项目成员里指定项目经理。"
	for _, uid := range bosses {
		_, _ = st.CreateNotification(ctx, uid, "system_todo", title, body,
			"/projects/"+project.ID, "project_no_manager:"+project.ID)
	}
	emit(ctx, st, log, "system", "", "project.manager_missing", "project", project.ID, project.ID, map[string]any{
		"name": project.Name,
	})
}

// notifyStageBlocked 把首阶段无法自动开启的原因告诉部门经理。
func notifyStageBlocked(ctx context.Context, st *store.Store, log *slog.Logger, project *store.Project, reason string) {
	bosses, err := st.DeptManagerIDs(ctx)
	if err != nil {
		log.Warn("读取部门经理失败", "error", err)
		return
	}
	title := "项目「" + project.Name + "」无法自动下发任务"
	for _, uid := range bosses {
		_, _ = st.CreateNotification(ctx, uid, "system_todo", title, reason,
			"/projects/"+project.ID, "project_stage_blocked:"+project.ID)
	}
}

// autoStartPlanApproval 合同项目的项目策划任务创建后，直接发起 04 审批，不再等部门经理批提议。
//
// 发起人优先用任务负责人（项目经理）；如果他没有部门信息，则退到一位部门经理。
// 无论成功失败都给部门经理发通知，成功时是提醒去钉钉审批，失败时是告知原因。
func autoStartPlanApproval(
	ctx context.Context, st *store.Store, log *slog.Logger,
	approval *approvalcache.Service, cfg config.Config,
	project *store.Project, taskID, ownerID, agentID string,
) {
	owner, err := st.GetPerson(ctx, ownerID)
	if err != nil || owner == nil {
		log.Warn("自动发起 04 审批失败：任务负责人不存在", "task", taskID, "owner", ownerID, "error", err)
		return
	}
	if approval == nil || !approval.Enabled() {
		notifyPlanApprovalFailed(ctx, st, log, project, taskID, "未配置审批应用凭据，无法自动发起 04 项目策划审批。")
		return
	}
	if strings.TrimSpace(cfg.ApprovalProcessCode) == "" {
		notifyPlanApprovalFailed(ctx, st, log, project, taskID, "未配置 04 项目策划审批流程编码。")
		return
	}
	if strings.TrimSpace(owner.DingTalkUserID) == "" {
		notifyPlanApprovalFailed(ctx, st, log, project, taskID,
			"任务负责人 "+owner.Name+" 缺少钉钉账号，无法自动发起 04 项目策划审批。")
		return
	}

	// 优先由任务负责人发起；他缺少部门 ID 时，用一位有钉钉账号的部门经理兜底。
	originators := make([]*store.Person, 0, 2)
	if parseDeptID(owner.DeptID) != 0 {
		originators = append(originators, owner)
	}
	if boss := firstDeptManagerWithDingTalk(ctx, st); boss != nil && boss.ID != owner.ID && parseDeptID(boss.DeptID) != 0 {
		originators = append(originators, boss)
	}
	if len(originators) == 0 {
		notifyPlanApprovalFailed(ctx, st, log, project, taskID,
			"任务负责人缺少钉钉部门信息，且没有可用的部门经理，无法自动发起 04 项目策划审批。")
		return
	}

	var lastErr error
	for _, originator := range originators {
		instanceID, err := approval.StartProjectPlan(ctx, planapproval.StartInput{
			ProcessCode: cfg.ApprovalProcessCode, AgentID: cfg.ApprovalAgentID,
			User: originator, Project: project, Owner: owner,
			Source: "中标合同", DeptID: parseDeptID(originator.DeptID),
		})
		if err != nil {
			lastErr = err
			continue
		}
		if err := st.SetTaskApprovalInstance(ctx, taskID, instanceID, "审批中"); err != nil {
			log.Warn("写入 04 审批实例失败", "task", taskID, "instance", instanceID, "error", err)
			return
		}
		task, _ := st.GetBoardTask(ctx, taskID)
		if task != nil && task.ReviewStatus == "通过" {
			_ = st.SetTaskArchive(ctx, taskID, "待审批", "等待 04 项目策划审批通过")
		}
		_ = st.AddTaskEvent(ctx, taskID, "approval", "已自动发起 04 项目策划审批，发起人："+originator.Name,
			originator.ID, originator.Name, "info", 0)
		emit(ctx, st, log, "agent", agentID, "task.approval_started", "task", taskID, project.ID, map[string]any{
			"approval_instance": instanceID, "originator": originator.Name, "automatic": true,
		})
		notifyPlanApprovalStarted(ctx, st, log, project, taskID)
		log.Info("已自动发起项目策划审批", "task", taskID, "instance", instanceID, "by", originator.Name)
		return
	}

	reason := "发起 04 审批失败"
	if lastErr != nil {
		reason += "：" + lastErr.Error()
	}
	notifyPlanApprovalFailed(ctx, st, log, project, taskID, reason)
	log.Warn("自动发起 04 审批失败", "task", taskID, "error", lastErr)
}

func parseDeptID(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func firstDeptManagerWithDingTalk(ctx context.Context, st *store.Store) *store.Person {
	ids, err := st.DeptManagerIDs(ctx)
	if err != nil {
		return nil
	}
	for _, id := range ids {
		person, err := st.GetPerson(ctx, id)
		if err != nil || person == nil {
			continue
		}
		if strings.TrimSpace(person.DingTalkUserID) != "" && parseDeptID(person.DeptID) != 0 {
			return person
		}
	}
	return nil
}

func notifyPlanApprovalStarted(ctx context.Context, st *store.Store, log *slog.Logger, project *store.Project, taskID string) {
	bosses, err := st.DeptManagerIDs(ctx)
	if err != nil {
		log.Warn("读取部门经理失败", "project", project.ID, "error", err)
		return
	}
	title := "项目「" + project.Name + "」已自动发起 04 项目策划审批"
	body := "系统已自动发起，请在钉钉中审批。"
	for _, uid := range bosses {
		if _, err := st.CreateNotification(ctx, uid, "plan_approval", title, body,
			"/tasks/"+taskID, "plan_approval_auto:"+taskID); err != nil {
			log.Warn("04 审批发起通知写入失败", "project", project.ID, "user", uid, "error", err)
		}
	}
}

func notifyPlanApprovalFailed(ctx context.Context, st *store.Store, log *slog.Logger, project *store.Project, taskID, reason string) {
	bosses, err := st.DeptManagerIDs(ctx)
	if err != nil {
		log.Warn("读取部门经理失败", "project", project.ID, "error", err)
		return
	}
	title := "项目「" + project.Name + "」自动发起 04 审批失败"
	for _, uid := range bosses {
		if _, err := st.CreateNotification(ctx, uid, "plan_approval_failed", title, reason,
			"/tasks/"+taskID, "plan_approval_failed:"+taskID); err != nil {
			log.Warn("04 审批失败通知写入失败", "project", project.ID, "user", uid, "error", err)
		}
	}
}

// executePlanApprovalStart 部门经理批准后，以其钉钉身份发起 04 项目策划审批。
func executePlanApprovalStart(
	ctx context.Context, st *store.Store, log *slog.Logger,
	approval *approvalcache.Service, cfg config.Config, d *store.Decision,
) error {
	if d.TargetType != "task" || strings.TrimSpace(d.TargetID) == "" {
		return decisionError{"提议没有目标任务"}
	}
	task, err := st.GetBoardTask(ctx, d.TargetID)
	if err != nil {
		return err
	}
	if task == nil {
		return decisionError{"任务不存在"}
	}
	if strings.TrimSpace(task.ApprovalInstanceID) != "" {
		return nil
	}
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return decisionError{"项目不存在"}
	}
	user, err := st.GetPerson(ctx, d.DecidedBy)
	if err != nil || user == nil {
		return decisionError{"找不到批准人"}
	}
	if user.JobType != "部门经理" {
		return decisionError{"只有部门经理可以发起 04 项目策划审批"}
	}
	owner, err := st.GetPerson(ctx, task.OwnerID)
	if err != nil || owner == nil {
		return decisionError{"任务负责人不存在"}
	}
	deptID := int64(0)
	if raw := strings.TrimSpace(user.DeptID); raw != "" {
		if parsed, convErr := strconv.ParseInt(raw, 10, 64); convErr == nil {
			deptID = parsed
		}
	}
	instanceID, err := approval.StartProjectPlan(ctx, planapproval.StartInput{
		ProcessCode: cfg.ApprovalProcessCode, AgentID: cfg.ApprovalAgentID,
		User: user, Project: project, Owner: owner, Source: "中标合同", DeptID: deptID,
	})
	if err != nil {
		return decisionError{"发起 04 审批失败：" + err.Error()}
	}
	if err := st.SetTaskApprovalInstance(ctx, task.ID, instanceID, "审批中"); err != nil {
		return err
	}
	// 复核可能先于审批完成：把已经停在「待发起」的任务放入待审批队列。
	if task.ReviewStatus == "通过" {
		_ = st.SetTaskArchive(ctx, task.ID, "待审批", "等待 04 项目策划审批通过")
	}
	_ = st.AddTaskEvent(ctx, task.ID, "approval", "已发起 04 项目策划审批", user.ID, user.Name, "info", task.AttemptCount)
	emit(ctx, st, log, "system", user.ID, "task.approval_started", "task", task.ID, task.ProjectID, map[string]any{
		"approval_instance": instanceID, "originator": user.Name, "decision_id": d.ID,
	})
	log.Info("已发起项目策划审批", "task", task.ID, "instance", instanceID, "by", user.Name)
	return nil
}

// ---------- 采购生产：钉钉采购审批 ----------

// handleProcurementReady 处理采购清单产出已归档、但任务尚未完成的场景：
// 先生成采购审批提议，审批通过后才完成任务。
func handleProcurementReady(
	ctx context.Context, st *store.Store, log *slog.Logger,
	approval *approvalcache.Service, cfg config.Config, e store.Event,
) error {
	task, err := st.GetBoardTask(ctx, e.AggregateID)
	if err != nil || task == nil || task.TaskTypeCode != store.TaskTypeProcurementListCode {
		return err
	}
	if strings.TrimSpace(task.ApprovalInstanceID) != "" {
		return nil
	}
	if task.ArchiveStatus != "待审批" {
		return nil
	}
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return err
	}
	_, err = handleProcurementListCompleted(ctx, st, log, approval, cfg, project, task.ID)
	return err
}

// handleProcurementListCompleted 处理「项目硬件采购清单」任务完成：
//   - 还没发起采购审批：生成 L2 提议，本次不评估门禁；
//   - 已经发起过：返回 false，继续按正常任务完成流程评估门禁。
func handleProcurementListCompleted(
	ctx context.Context, st *store.Store, log *slog.Logger,
	approval *approvalcache.Service, cfg config.Config,
	project *store.Project, taskID string,
) (bool, error) {
	task, err := st.GetBoardTask(ctx, taskID)
	if err != nil {
		return false, err
	}
	if task == nil || (task.Status != "已完成" && task.ArchiveStatus != "待审批") {
		return false, nil
	}
	if strings.TrimSpace(task.ApprovalInstanceID) != "" {
		return false, nil
	}
	return true, proposeProcurementApproval(ctx, st, log, approval, cfg, project, task)
}

// proposeProcurementApproval 为已完成采购清单的项目生成「发起采购审批」L2 提议。
func proposeProcurementApproval(
	ctx context.Context, st *store.Store, log *slog.Logger,
	approval *approvalcache.Service, cfg config.Config,
	project *store.Project, task *store.BoardTask,
) error {
	if approval == nil || !approval.Enabled() {
		notifyStageBlocked(ctx, st, log, project, "未配置审批应用凭据，无法发起采购审批。")
		return nil
	}
	if strings.TrimSpace(cfg.ProcurementProcessCode) == "" {
		notifyStageBlocked(ctx, st, log, project, "未配置采购审批流程编码（NWBD_WS_PROCUREMENT_PROCESS_CODE）。")
		return nil
	}
	pmID, _, pmName, err := pickOwner(ctx, st, project.ID, "")
	if err != nil || pmID == "" {
		notifyStageBlocked(ctx, st, log, project, "项目没有在任项目经理，无法发起采购审批。")
		return nil
	}
	pm, err := st.GetPerson(ctx, pmID)
	if err != nil || pm == nil {
		return err
	}
	if strings.TrimSpace(pm.DingTalkUserID) == "" {
		notifyStageBlocked(ctx, st, log, project,
			"项目经理「"+pmName+"」缺少钉钉账号，无法发起采购审批。")
		return nil
	}

	doc, err := loadPlanDocument(ctx, st, project.ID)
	if err != nil {
		log.Warn("读取项目策划书失败，采购审批按空清单准备", "project", project.ID, "error", err)
	}
	items, amount := procurement.Summary(doc)
	link := procurementTaskLink(cfg, task.ID)
	payload, _ := json.Marshal(map[string]any{
		"task_id": task.ID, "project_id": project.ID, "manager_id": pm.ID,
		"items": items, "amount": amount, "link": link,
	})

	agentID := ""
	if agent, err := st.AgentByRole(ctx, "orchestrator"); err == nil && agent != nil {
		agentID = agent.ID
	}
	reason := "「" + task.Name + "」已完成：共 " + strconv.Itoa(items) + " 项，硬件费用 " +
		amount + " 元。批准后以你的钉钉身份发起采购审批。"
	_, inserted, err := st.CreateDecision(ctx, store.DecisionInput{
		AgentID: agentID, ProjectID: project.ID,
		Action: "procurement.approval_start", TargetType: "task", TargetID: task.ID,
		Title: "为「" + project.Name + "」发起采购审批", Reason: reason,
		Payload: payload, RiskLevel: "L2",
		IdempotencyKey: "proposal:procurement_approval:" + task.ID,
	})
	if err != nil {
		return err
	}
	if inserted {
		notifyUsers(ctx, st, log, []string{pm.ID}, "procurement_approval", "采购审批待发起",
			"「"+project.Name+"」的硬件采购清单已完成，批准后发起钉钉采购审批。",
			"/projects/"+project.ID, "procurement_approval:"+task.ID)
		emit(ctx, st, log, "agent", agentID, "procurement.approval_proposed", "task", task.ID, project.ID, map[string]any{
			"items": items, "amount": amount, "manager": pm.Name,
		})
		log.Info("已生成采购审批提议", "project", project.ID, "task", task.ID, "manager", pm.Name)
	}
	return nil
}

// executeProcurementApprovalStart 项目经理批准后，以其钉钉身份发起采购审批。
func executeProcurementApprovalStart(
	ctx context.Context, st *store.Store, log *slog.Logger,
	approval *approvalcache.Service, cfg config.Config, d *store.Decision,
) error {
	if d.TargetType != "task" || strings.TrimSpace(d.TargetID) == "" {
		return decisionError{"提议没有目标任务"}
	}
	task, err := st.GetBoardTask(ctx, d.TargetID)
	if err != nil {
		return err
	}
	if task == nil {
		return decisionError{"采购清单任务不存在"}
	}
	if strings.TrimSpace(task.ApprovalInstanceID) != "" {
		return st.MarkDecisionExecuted(ctx, d.ID)
	}
	if task.Status != "已完成" && task.ArchiveStatus != "待审批" {
		return decisionError{"采购清单任务还未归档完成，暂时不能发起审批"}
	}
	project, err := st.GetProject(ctx, task.ProjectID)
	if err != nil || project == nil {
		return decisionError{"项目不存在"}
	}
	user, err := st.GetPerson(ctx, d.DecidedBy)
	if err != nil || user == nil {
		return decisionError{"找不到批准人"}
	}
	if strings.TrimSpace(user.DingTalkUserID) == "" {
		return decisionError{"批准人缺少钉钉账号，无法发起审批"}
	}
	deptID := int64(0)
	if raw := strings.TrimSpace(user.DeptID); raw != "" {
		if parsed, convErr := strconv.ParseInt(raw, 10, 64); convErr == nil {
			deptID = parsed
		}
	}
	if deptID == 0 {
		return decisionError{"无法确定发起人的部门，无法发起审批"}
	}

	doc, err := loadPlanDocument(ctx, st, project.ID)
	if err != nil {
		log.Warn("读取项目策划书失败", "project", project.ID, "error", err)
	}
	instanceID, err := approval.StartProcurement(ctx, procurement.Input{
		ProcessCode:   cfg.ProcurementProcessCode,
		AgentID:       cfg.ApprovalAgentID,
		DeptID:        deptID,
		Manager:       user,
		Project:       project,
		Plan:          doc,
		Link:          procurementTaskLink(cfg, task.ID),
		Company:       cfg.ProcurementCompany,
		Type:          cfg.ProcurementType,
		ProjectNoMode: cfg.ProcurementProjectNo,
		Labels:        procurement.Labels(cfg.ProcurementFields),
	})
	if err != nil {
		return decisionError{err.Error()}
	}
	if err := st.SetTaskApprovalInstance(ctx, task.ID, instanceID, "审批中"); err != nil {
		return err
	}
	_ = st.AddTaskEvent(ctx, task.ID, "approval",
		"已发起采购审批（实例 "+instanceID+"）", user.ID, user.Name, "info", task.AttemptCount)
	if err := st.MarkDecisionExecuted(ctx, d.ID); err != nil {
		return err
	}
	emit(ctx, st, log, "system", user.ID, "task.approval_started", "task", task.ID, task.ProjectID, map[string]any{
		"approval_instance": instanceID, "originator": user.Name, "decision_id": d.ID,
	})
	log.Info("已发起采购审批", "task", task.ID, "instance", instanceID, "by", user.Name)
	return nil
}

// loadPlanDocument 读取项目已归档策划书的解析结果。
func loadPlanDocument(ctx context.Context, st *store.Store, projectID string) (*plandoc.Document, error) {
	plan, err := st.GetProjectPlan(ctx, projectID)
	if err != nil || plan == nil || len(plan.Parsed) == 0 {
		return nil, err
	}
	var doc plandoc.Document
	if err := json.Unmarshal(plan.Parsed, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// procurementTaskLink 是写进采购清单控件的地址：平台任务详情页。
func procurementTaskLink(cfg config.Config, taskID string) string {
	base := strings.TrimRight(cfg.PublicBaseURL, "/")
	if base == "" {
		return ""
	}
	return base + "/tasks/" + taskID
}

// mergeTaskSkills 合并任务类型技能（锁定）与 playbook 模板技能。
func mergeTaskSkills(typeSkills []store.TaskTypeSkill, templateSkills []store.TaskSkill) []store.TaskSkill {
	out := make([]store.TaskSkill, 0, len(typeSkills)+len(templateSkills))
	taken := map[string]bool{}
	for _, skill := range typeSkills {
		name := strings.TrimSpace(skill.Name)
		if name == "" || taken[name] {
			continue
		}
		out = append(out, store.TaskSkill{Name: skill.Name, Version: skill.Version, Source: "type"})
		taken[name] = true
	}
	for _, skill := range templateSkills {
		name := strings.TrimSpace(skill.Name)
		if name == "" || taken[name] {
			continue
		}
		skill.Source = "task"
		out = append(out, skill)
		taken[name] = true
	}
	return out
}

// decisionError 是业务校验失败：标记提议失败，不再重试。
type decisionError struct{ msg string }

func (e decisionError) Error() string { return e.msg }

// executeStageStart 开启阶段、补上前一阶段完成，并按 playbook 模板生成任务。
func executeStageStart(ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	approval *approvalcache.Service, cfg config.Config, d *store.Decision, only ...string,
) error {
	project, err := st.GetProject(ctx, d.ProjectID)
	if err != nil {
		return err
	}
	if project == nil {
		return decisionError{"项目不存在"}
	}
	stage := strings.TrimSpace(d.TargetID)
	if stage == "" {
		return decisionError{"提议没有目标阶段"}
	}

	milestones, err := st.ListMilestones(ctx, project.ID)
	if err != nil {
		return err
	}
	targetIdx := -1
	for i := range milestones {
		if milestones[i].Stage == stage {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return decisionError{"项目没有阶段：" + stage}
	}
	target := milestones[targetIdx]
	if target.Status == "已完成" {
		return decisionError{"阶段「" + stage + "」已完成，无需再开启"}
	}
	if target.Status == "不适用" {
		return decisionError{"阶段「" + stage + "」已被跳过，需先走变更重新启用"}
	}

	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil {
		return err
	}
	if book == nil {
		return decisionError{"项目类型没有已发布的流程定义"}
	}
	templates, err := st.ListTaskTemplates(ctx, book.ID, stage)
	if err != nil {
		return err
	}
	wanted := make(map[string]bool, len(only))
	for _, code := range only {
		wanted[code] = true
	}
	allTypes, err := st.ListTaskTypes(ctx, true)
	if err != nil {
		return err
	}
	typeByCode := make(map[string]*store.TaskType, len(allTypes))
	for i := range allTypes {
		typeByCode[allTypes[i].Code] = &allTypes[i]
	}

	ownerID, ownerJobType, _, err := pickOwner(ctx, st, project.ID, d.DecidedBy)
	if err != nil {
		var ve decisionError
		if errors.As(err, &ve) {
			return ve
		}
		return err
	}

	autoAssign := autonomyActionEnabled(ctx, st, project.ID, autonomyTaskAutoAssign)
	autoSplit := autonomyActionEnabled(ctx, st, project.ID, autonomyTaskAutoSplit)
	var members []store.AssignableMember
	if autoAssign {
		var listErr error
		members, listErr = st.ListAssignableMembers(ctx, project.ID)
		if listErr != nil {
			log.Warn("读取项目成员负载失败，本轮不自动派单", "project", project.ID, "error", listErr)
			autoAssign = false
		}
	}

	today := time.Now()
	// 前一阶段未完成时，先补成已完成；
	// 并行支线不补：它的启动时机是 start_after，自身或前一阶段可能仍在进行中。
	if targetIdx > 0 && milestones[targetIdx-1].Status != "已完成" && milestones[targetIdx-1].Status != "不适用" &&
		!isParallelStage(book, milestones[targetIdx-1].Stage) && !isParallelStage(book, stage) {
		done := "已完成"
		actual := today
		if err := st.UpdateMilestone(ctx, project.ID, milestones[targetIdx-1].ID,
			store.MilestoneUpdate{Status: &done, ActualDone: &actual}); err != nil {
			return err
		}
	}
	if target.Status == "未开始" {
		doing := "进行中"
		if err := st.UpdateMilestone(ctx, project.ID, target.ID, store.MilestoneUpdate{Status: &doing}); err != nil {
			return err
		}
	}

	due := today.AddDate(0, 0, 7)
	if target.PlanDue != nil {
		due = *target.PlanDue
	}
	created := 0
	blocked := make([]blockedTaskOwner, 0, 4)
	createdBy := d.DecidedBy
	if createdBy == "" || createdBy == "system" {
		createdBy = ownerID // L1 自动批准没有人类批准人，记在项目经理名下
	}
	for _, tpl := range templates {
		if st.TaskRuleSkipped(ctx, project.ID, stage, tpl.TaskTypeCode) {
			continue
		}
		tt, err := st.GetTaskType(ctx, tpl.TaskTypeCode)
		if err != nil {
			return err
		}
		if tt == nil {
			return decisionError{"任务类型不存在：" + tpl.TaskTypeCode}
		}
		if len(wanted) > 0 && !wanted[tt.Code] {
			continue
		}
		// 跨阶段下发等路径可能已经建过该类型任务（那些任务不带 decision_id，不在
		// ux_task_decision_name 唯一索引范围内），只靠 23505 兜不住，先按类型查重。
		exists, err := st.TaskTypeExistsInProject(ctx, project.ID, tt.Code)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if len(tt.DependsOn) > 0 {
			satisfied, err := dependenciesSatisfied(ctx, st, project.ID, book, tt.DependsOn, typeByCode)
			if err != nil {
				return err
			}
			if !satisfied {
				continue
			}
		}
		assignID, assignJob, assignName, assignRole, missing, err := resolveTaskAssignment(
			ctx, st, project.ID, stage, tt, tpl.Capability,
			ownerID, ownerJobType, "", autoAssign, members)
		if err != nil {
			return err
		}
		if missing || assignID == "" {
			// 缺人的任务先跳过，汇总成一条「任务缺少负责人」待办；补人后自动重试。
			blocked = append(blocked, blockedTaskOwner{Name: tpl.Name, Role: assignRole})
			continue
		}
		start := today
		execMode, _ := st.ResolveTaskRule(ctx, project.ID, stage, tt.Code)
		id, err := st.CreateTask(ctx, project.ID, store.TaskInput{
			Name: tpl.Name, Stage: stage, OwnerID: assignID, JobType: assignJob,
			PlanStart: &start, PlanDue: &due, EstimateHours: tpl.EstimateHours,
			CreatedBy: createdBy, TaskType: tt.Name, TaskTypeCode: tt.Code,
			ArchiveFolder: tt.ArchiveFolder, ArchiveTarget: tt.ArchiveTarget,
			RecommendedPlatform: tt.RecommendedPlatform, RecommendedModel: tt.RecommendedModel,
			DecisionID:    d.ID,
			Skills:        mergeTaskSkills(tt.Skills, parseSkills(tpl.Skills)),
			ExecutionMode: execMode,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				continue // 同一提议已生成过同名任务
			}
			return err
		}
		created++
		emit(ctx, st, log, "agent", d.AgentID, "task.created", "task", id, project.ID, map[string]any{
			"name": tpl.Name, "stage": stage, "task_type_code": tt.Code,
			"owner_id": assignID, "decision_id": d.ID, "on_behalf_of": d.DecidedBy,
		})
		remindTaskTemplate(ctx, st, log, project.ID, id, assignID, tpl.Name, tt)
		if tt.TemplatePath != "" {
			_ = st.AddTaskEvent(ctx, id, "template",
				"已提醒负责人下载模板："+path.Base(tt.TemplatePath), "", "system", "info", 0)
		}

		// 合同项目的项目策划任务：不再生成 L3 提议，创建后直接自动发起 04 审批，
		// 并发通知给部门经理去钉钉审批。
		if tt.Code == store.TaskTypeProjectPlanCode &&
			strings.TrimSpace(project.ContractInstanceID) != "" {
			autoStartPlanApproval(ctx, st, log, approval, cfg, project, id, assignID, d.AgentID)
		}

		if assignRole != "" {
			_ = st.AddTaskEvent(ctx, id, "assign",
				"按岗位「"+assignRole+"」自动派给 "+assignName,
				"", "system", "info", 0)
		}

		if autoSplit {
			subtaskTitles := parseStringList(tpl.Subtasks)
			subtaskIDs := make([]string, 0, len(subtaskTitles))
			for _, title := range subtaskTitles {
				sub, err := st.CreateSubtask(ctx, id, title, assignID)
				if err != nil {
					log.Warn("自动拆子任务失败", "task", id, "error", err)
					continue
				}
				subtaskIDs = append(subtaskIDs, sub.ID)
			}
			if len(subtaskIDs) > 0 {
				after, _ := json.Marshal(map[string]any{
					"task_id": id, "subtask_ids": subtaskIDs, "titles": subtaskTitles,
				})
				_, inserted, err := st.RecordAutonomyAction(ctx, store.AutonomyActionInput{
					ProjectID: project.ID, Action: autonomyTaskAutoSplit,
					TargetType: "task", TargetID: id,
					Summary: "任务「" + tpl.Name + "」按模板拆成 " + strconv.Itoa(len(subtaskIDs)) + " 个子任务",
					Before:  []byte("{}"), After: after, Reversible: true,
				})
				if err != nil {
					log.Warn("记录自动拆任务失败", "task", id, "error", err)
				} else if inserted {
					_ = st.AddTaskEvent(ctx, id, "autonomy",
						"按任务模板自动拆出 "+strconv.Itoa(len(subtaskIDs))+" 个子任务",
						d.AgentID, "流程管家", "info", 0)
					emit(ctx, st, log, "agent", d.AgentID, "autonomy.task_split", "task", id, project.ID, map[string]any{
						"name": tpl.Name, "subtasks": len(subtaskIDs),
					})
				}
			}
		}
	}

	emit(ctx, st, log, "agent", d.AgentID, "stage.started", "project", project.ID, project.ID, map[string]any{
		"stage": stage, "tasks": created, "decision_id": d.ID, "on_behalf_of": d.DecidedBy,
	})
	// 本阶段因缺人被跳过的任务直接进待办：项目策划阶段的任务由部门经理确认后生成，
	// issueReadyTasks 不会补这一批，必须在这里汇总，避免任务静默丢失。
	if len(blocked) > 0 {
		syncMissingOwnerTodo(ctx, st, log, project, blocked)
	}
	if err := issueReadyTasks(ctx, st, log, project.ID); err != nil {
		log.Warn("阶段启动后按依赖处理任务失败", "project", project.ID, "stage", stage, "error", err)
	}
	if err := st.MarkDecisionExecuted(ctx, d.ID); err != nil {
		return err
	}
	emit(ctx, st, log, "agent", d.AgentID, "decision.executed", "decision", d.ID, project.ID, map[string]any{
		"action": d.Action, "stage": stage, "tasks": created,
	})
	log.Info("已执行提议", "project", project.ID, "stage", stage, "tasks", created, "decision", d.ID)
	deriveAndEmit(ctx, st, log, cfg, project.ID)
	// 一个任务都没建起来（如必需任务全部被执行配置跳过）时，不会有任务完成事件来触发
	// 门禁评估，推进链会卡死：这里直接评估门禁，把没有可执行任务的阶段放行到下一阶段。
	if created == 0 && len(blocked) == 0 {
		eventID := d.EventID
		if eventID == "" {
			eventID = d.ID
		}
		return evaluateStageGate(ctx, st, log, client, approval, cfg, project.ID, stage, eventID)
	}
	return nil
}

// proposalRiskLevel 按 playbook 门禁策略给阶段推进定级：高风险或超 L2 金额 → L3，否则 L2。
func proposalRiskLevel(project *store.Project, book *store.Playbook) string {
	if project == nil {
		return "L2"
	}
	if project.RiskFlag == "高风险" {
		return "L3"
	}
	if book != nil {
		var policy struct {
			L2MaxAmount float64 `json:"l2_max_amount"`
		}
		if json.Unmarshal(book.GatePolicy, &policy) == nil && policy.L2MaxAmount > 0 &&
			project.ContractAmount != nil && *project.ContractAmount > policy.L2MaxAmount {
			return "L3"
		}
	}
	return "L2"
}

// pickOwner 选项目在任项目经理：优先主项目经理，其次任意项目经理，最后回退批准人。
func pickOwner(ctx context.Context, st *store.Store, projectID, fallback string) (id, jobType, name string, err error) {
	members, err := st.ListMembers(ctx, projectID)
	if err != nil {
		return "", "", "", err
	}
	for _, m := range members {
		if m.ProjectRole == "项目经理" && m.Status == "参与中" && m.IsPrimary {
			return m.UserID, m.JobType, m.Name, nil
		}
	}
	for _, m := range members {
		if m.ProjectRole == "项目经理" && m.Status == "参与中" {
			return m.UserID, m.JobType, m.Name, nil
		}
	}
	if fallback != "" {
		person, err := st.GetPerson(ctx, fallback)
		if err != nil {
			return "", "", "", err
		}
		if person != nil {
			return person.ID, person.JobType, person.Name, nil
		}
	}
	return "", "", "", decisionError{"项目没有在任项目经理，无法自动派单"}
}

// resolveTaskAssignment 解析新建任务的负责人：
// 1. 执行配置手动指定的人；2. 任务类型默认岗位的第一个成员；3. 旧逻辑（能力/项目经理）。
// 岗位存在但没有成员时返回 missing=true，由调用方阻止生成。
func resolveTaskAssignment(
	ctx context.Context, st *store.Store, projectID, stage string,
	tt *store.TaskType, capability, fallbackID, fallbackJob, fallbackName string,
	autoAssign bool, members []store.AssignableMember,
) (ownerID, jobType, ownerName, role string, missing bool, err error) {
	if tt == nil {
		return fallbackID, fallbackJob, fallbackName, "", false, nil
	}
	// 前两级（执行配置 → 默认岗位）与提议展示共用 store.ResolveTaskOwner，
	// 保证“提议上显示的负责人”和“实际下发的负责人”是同一套规则。
	owner, err := st.ResolveTaskOwner(ctx, projectID, stage, tt.Code)
	if err != nil {
		return "", "", "", tt.DefaultProjectRole, false, err
	}
	if owner.Resolved {
		return owner.ID, owner.JobType, owner.Name, owner.Role, false, nil
	}
	if owner.Missing {
		return "", "", "", owner.Role, true, nil
	}
	if autoAssign {
		if candidate, ok := chooseAssignee(members, capability); ok {
			return candidate.UserID, candidate.JobType, candidate.Name, "", false, nil
		}
	}
	return fallbackID, fallbackJob, fallbackName, "", false, nil
}

func failDecision(ctx context.Context, st *store.Store, log *slog.Logger, d *store.Decision, message string) error {
	if err := st.MarkDecisionFailed(ctx, d.ID, message); err != nil {
		return err
	}
	emit(ctx, st, log, "agent", d.AgentID, "decision.failed", "decision", d.ID, d.ProjectID, map[string]any{
		"action": d.Action, "error": message,
	})
	log.Warn("提议执行失败", "decision", d.ID, "error", message)
	return nil
}

func emit(
	ctx context.Context, st *store.Store, log *slog.Logger,
	actorType, actorID, typ, aggregateType, aggregateID, projectID string, payload map[string]any,
) {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	if err := st.EmitEvent(ctx, store.EventInput{
		Type: typ, AggregateType: aggregateType, AggregateID: aggregateID,
		ProjectID: projectID, ActorType: actorType, ActorID: actorID, Payload: raw,
	}); err != nil {
		log.Warn("写入领域事件失败", "type", typ, "aggregate", aggregateID, "error", err)
	}
}

func parseStringList(raw []byte) []string {
	out := make([]string, 0, 4)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func parseSkills(raw []byte) []store.TaskSkill {
	out := make([]store.TaskSkill, 0, 4)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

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

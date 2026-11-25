// Command worker 消费领域事件，运行平台内置智能体的提议循环。
//
// M0 只生成「提议」（decision），不改任何项目状态；执行能力在后续里程碑接入。
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := newLogger(cfg.LogLevel)

	if !cfg.AgentEnabled {
		log.Info("智能体 worker 未启用（NWBD_WS_AGENT_ENABLED=false），退出")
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

	interval := time.Duration(cfg.AgentIntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	log.Info("智能体 worker 已启动", "interval", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if n, err := processBatch(ctx, st, log); err != nil {
			log.Error("处理领域事件失败", "error", err)
		} else if n > 0 {
			log.Info("已处理领域事件", "count", n)
		}
		select {
		case <-ctx.Done():
			log.Info("智能体 worker 已停止")
			return
		case <-ticker.C:
		}
	}
}

func processBatch(ctx context.Context, st *store.Store, log *slog.Logger) (int, error) {
	return st.ProcessEvents(ctx, "orchestrator.v1", 20, func(ctx context.Context, e store.Event) error {
		switch e.Type {
		case "task.completed":
			return handleTaskCompleted(ctx, st, log, e)
		default:
			return nil
		}
	})
}

// handleTaskCompleted 项目策划任务完成 → 提议开启需求分析阶段（只提议，不执行）。
func handleTaskCompleted(ctx context.Context, st *store.Store, log *slog.Logger, e store.Event) error {
	var payload struct {
		Name         string `json:"name"`
		Stage        string `json:"stage"`
		TaskType     string `json:"task_type"`
		TaskTypeCode string `json:"task_type_code"`
	}
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return nil
	}
	if payload.TaskTypeCode != store.TaskTypeProjectPlanCode && payload.TaskType != "项目策划" {
		return nil
	}
	if strings.TrimSpace(e.ProjectID) == "" {
		return nil
	}

	project, err := st.GetProject(ctx, e.ProjectID)
	if err != nil {
		return err
	}
	if project == nil {
		return nil
	}

	// 需求分析已经开始或完成，就不再提议
	milestones, err := st.ListMilestones(ctx, e.ProjectID)
	if err != nil {
		return err
	}
	for _, m := range milestones {
		if m.Stage == "需求分析" && m.Status != "未开始" {
			return nil
		}
	}

	agent, err := st.AgentByRole(ctx, "orchestrator")
	if err != nil {
		return err
	}
	if agent == nil {
		log.Warn("没有启用的流程管家，跳过提议", "project", project.ID)
		return nil
	}

	evidence, _ := json.Marshal(map[string]any{
		"task_id": e.AggregateID, "task_name": payload.Name, "task_type": payload.TaskType,
		"project_code": project.Code, "trigger_event": e.ID,
	})
	proposal, _ := json.Marshal(map[string]any{
		"stage": "需求分析", "project_id": project.ID, "project_name": project.Name,
	})
	inserted, err := st.CreateDecision(ctx, store.DecisionInput{
		AgentID:        agent.ID,
		EventID:        e.ID,
		ProjectID:      project.ID,
		Action:         "stage.start",
		TargetType:     "stage",
		TargetID:       "需求分析",
		Title:          "开启「需求分析」阶段并生成需求任务",
		Reason:         "项目策划任务已完成，策划书已上传并回填了阶段计划与预算，可以进入需求分析。",
		Evidence:       evidence,
		Payload:        proposal,
		RiskLevel:      "L2",
		IdempotencyKey: "proposal:start_requirements:" + project.ID + ":" + e.ID,
	})
	if err != nil {
		return err
	}
	if inserted {
		log.Info("已生成提议", "project", project.ID, "title", "开启需求分析阶段", "agent", agent.Name)
	}
	return nil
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

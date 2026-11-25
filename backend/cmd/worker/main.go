// Command worker 消费领域事件，运行平台内置智能体的提议与执行循环。
//
// M1：流程管家按 playbook 生成提议；人批准后，worker 开启阶段并按模板生成任务。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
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
		case "decision.approved":
			return handleDecisionApproved(ctx, st, log, e)
		default:
			return nil
		}
	})
}

// handleTaskCompleted 项目策划任务完成 → 提议开启需求分析阶段（附任务草案）。
func handleTaskCompleted(ctx context.Context, st *store.Store, log *slog.Logger, e store.Event) error {
	var payload struct {
		Name         string `json:"name"`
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

	// 任务草案：按 playbook 里需求分析阶段的模板生成
	drafts := make([]map[string]any, 0, 8)
	book, err := st.PlaybookForProjectType(ctx, project.Type)
	if err != nil {
		return err
	}
	if book != nil {
		templates, err := st.ListTaskTemplates(ctx, book.ID, "需求分析")
		if err != nil {
			return err
		}
		for _, tpl := range templates {
			drafts = append(drafts, map[string]any{
				"template_id": tpl.ID, "name": tpl.Name, "task_type_code": tpl.TaskTypeCode,
				"estimate_hours": tpl.EstimateHours, "capability": tpl.Capability,
			})
		}
	}

	evidence, _ := json.Marshal(map[string]any{
		"task_id": e.AggregateID, "task_name": payload.Name, "task_type": payload.TaskType,
		"project_code": project.Code, "trigger_event": e.ID, "playbook": project.Type,
	})
	proposal, _ := json.Marshal(map[string]any{
		"stage": "需求分析", "project_id": project.ID, "project_name": project.Name, "tasks": drafts,
	})
	inserted, err := st.CreateDecision(ctx, store.DecisionInput{
		AgentID:        agent.ID,
		EventID:        e.ID,
		ProjectID:      project.ID,
		Action:         "stage.start",
		TargetType:     "stage",
		TargetID:       "需求分析",
		Title:          "开启「需求分析」阶段并生成需求任务",
		Reason:         "项目策划任务已完成，策划书已上传并回填了阶段计划与预算；批准后将开启需求分析并生成 " + strconv.Itoa(len(drafts)) + " 个任务。",
		Evidence:       evidence,
		Payload:        proposal,
		RiskLevel:      proposalRiskLevel(project, book),
		IdempotencyKey: "proposal:start_requirements:" + project.ID + ":" + e.ID,
	})
	if err != nil {
		return err
	}
	if inserted {
		log.Info("已生成提议", "project", project.ID, "title", "开启需求分析阶段", "tasks", len(drafts))
	}
	return nil
}

// handleDecisionApproved 人批准提议后，由 worker 执行动作。
func handleDecisionApproved(ctx context.Context, st *store.Store, log *slog.Logger, e store.Event) error {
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
		if err := executeStageStart(ctx, st, log, d); err != nil {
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

// decisionError 是业务校验失败：标记提议失败，不再重试。
type decisionError struct{ msg string }

func (e decisionError) Error() string { return e.msg }

// executeStageStart 开启阶段、补上前一阶段完成，并按 playbook 模板生成任务。
func executeStageStart(ctx context.Context, st *store.Store, log *slog.Logger, d *store.Decision) error {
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

	ownerID, ownerJobType, _, err := pickOwner(ctx, st, project.ID, d.DecidedBy)
	if err != nil {
		var ve decisionError
		if errors.As(err, &ve) {
			return ve
		}
		return err
	}

	today := time.Now()
	// 前一阶段未完成时，先补成已完成
	if targetIdx > 0 && milestones[targetIdx-1].Status != "已完成" {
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
	for _, tpl := range templates {
		tt, err := st.GetTaskType(ctx, tpl.TaskTypeCode)
		if err != nil {
			return err
		}
		if tt == nil {
			return decisionError{"任务类型不存在：" + tpl.TaskTypeCode}
		}
		start := today
		id, err := st.CreateTask(ctx, project.ID, store.TaskInput{
			Name: tpl.Name, Stage: stage, OwnerID: ownerID, JobType: ownerJobType,
			PlanStart: &start, PlanDue: &due, EstimateHours: tpl.EstimateHours,
			CreatedBy: d.DecidedBy, TaskType: tt.Name, TaskTypeCode: tt.Code,
			ArchiveFolder: tt.ArchiveFolder, ArchiveTarget: tt.ArchiveTarget,
			RecommendedPlatform: tt.RecommendedPlatform, RecommendedModel: tt.RecommendedModel,
			DecisionID: d.ID,
			Acceptance: parseStringList(tpl.Acceptance),
			Skills:     parseSkills(tpl.Skills),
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
			"owner_id": ownerID, "decision_id": d.ID, "on_behalf_of": d.DecidedBy,
		})
	}

	emit(ctx, st, log, "agent", d.AgentID, "stage.started", "project", project.ID, project.ID, map[string]any{
		"stage": stage, "tasks": created, "decision_id": d.ID, "on_behalf_of": d.DecidedBy,
	})
	if err := st.MarkDecisionExecuted(ctx, d.ID); err != nil {
		return err
	}
	emit(ctx, st, log, "agent", d.AgentID, "decision.executed", "decision", d.ID, project.ID, map[string]any{
		"action": d.Action, "stage": stage, "tasks": created,
	})
	log.Info("已执行提议", "project", project.ID, "stage", stage, "tasks", created, "decision", d.ID)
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

// pickOwner 选项目在任项目经理；没有则回退到批准人。
func pickOwner(ctx context.Context, st *store.Store, projectID, fallback string) (id, jobType, name string, err error) {
	members, err := st.ListMembers(ctx, projectID)
	if err != nil {
		return "", "", "", err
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

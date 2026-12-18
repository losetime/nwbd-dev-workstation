package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/model"
	"nwbd-dev-workstation/internal/store"
)

// judgeOptionalStage 让模型判断可选阶段是否适用于当前项目。
// confident=false 表示证据不足或模型不可用，应转人工。
func judgeOptionalStage(
	ctx context.Context, st *store.Store, client *model.Client,
	project *store.Project, stage string,
) (applicable bool, confident bool, reason string) {
	if client == nil || !client.Enabled() {
		return true, false, "模型未配置"
	}
	tasks, _ := st.ListTasks(ctx, project.ID)
	var b strings.Builder
	fmt.Fprintf(&b, "项目名称：%s\n项目代号：%s\n项目类型：%s\n客户：%s\n当前阶段：%s\n",
		project.Name, project.Code, project.Type, project.Customer, project.CurrentStage)
	if project.ContractAmount != nil {
		fmt.Fprintf(&b, "合同额：%.2f 万元\n", *project.ContractAmount)
	}
	b.WriteString("任务：\n")
	for _, t := range tasks {
		fmt.Fprintf(&b, "- %s｜%s\n", t.Name, t.Stage)
	}
	prompt := "你是研发项目流程管家。判断「" + stage + "」阶段是否适用于这个合同实施项目。\n" +
		"只输出 JSON，不要解释：{\"applicable\": true|false|\"unknown\", \"reason\": \"一句话依据\"}\n" +
		"规则：明确是纯软件、没有硬件设计/采购/现场实施内容 → false；明确有硬件、采购或现场调试 → true；证据不足 → \"unknown\"。\n\n" +
		b.String()
	result, err := client.Chat(ctx, store.NewID(), []model.Message{
		{Role: "system", Content: "你只输出严格的 JSON 判断，不要臆测。"},
		{Role: "user", Content: prompt},
	}, 2048)
	if err != nil {
		return true, false, "模型判断失败：" + err.Error()
	}
	return parseApplicability(result.Content)
}

func parseApplicability(raw string) (bool, bool, string) {
	text := strings.TrimSpace(raw)
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return true, false, "模型没有返回 JSON"
	}
	var out struct {
		Applicable any    `json:"applicable"`
		Reason     string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &out); err != nil {
		return true, false, "模型判断 JSON 解析失败"
	}
	switch value := out.Applicable.(type) {
	case bool:
		return value, true, out.Reason
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true":
			return true, true, out.Reason
		case "false":
			return false, true, out.Reason
		default:
			return true, false, out.Reason
		}
	default:
		return true, false, out.Reason
	}
}

// resolveNextStage 处理可选阶段：模型明确不适用就跳过，其余情况交给后面的提议/人工。
// stageWithoutRunnableTasks 判断阶段是否没有可执行任务：
// 没有任务模板，或模板全部被执行配置跳过（含项目类型默认跳过）。
func stageWithoutRunnableTasks(
	ctx context.Context, st *store.Store, project *store.Project, book *store.Playbook, stage string,
) (bool, error) {
	templates, err := st.ListTaskTemplates(ctx, book.ID, stage)
	if err != nil {
		return false, err
	}
	if len(templates) == 0 {
		return true, nil
	}
	for _, tpl := range templates {
		if !st.TaskRuleSkipped(ctx, project.ID, stage, tpl.TaskTypeCode) {
			return false, nil
		}
	}
	return true, nil
}

func resolveNextStage(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	project *store.Project, book *store.Playbook, current string,
) (string, error) {
	next := nextBlockingStage(book, current)
	for next != "" {
		cfg := stageByKey(book, next)
		if cfg == nil {
			return next, nil
		}
		// 没有可执行任务的阶段（没配任务模板，或任务全部被执行配置跳过）视同不存在：
		// 开出来也是 0 任务，而门禁只能由任务完成事件触发，推进链会卡死。
		// 与执行配置、里程碑显示同一口径：置为不适用后继续向后找。
		empty, err := stageWithoutRunnableTasks(ctx, st, project, book, next)
		if err != nil {
			return "", err
		}
		if empty {
			if err := skipStage(ctx, st, log, project, next, "该阶段没有可执行任务（未配置任务模板或任务已全部跳过）"); err != nil {
				return "", err
			}
			next = nextBlockingStage(book, next)
			continue
		}
		if !cfg.Optional {
			return next, nil
		}
		applicable, confident, reason := judgeOptionalStage(ctx, st, client, project, next)
		if confident && !applicable {
			if err := skipStage(ctx, st, log, project, next, reason); err != nil {
				return "", err
			}
			next = nextBlockingStage(book, next)
			continue
		}
		if cfg.SkipOnly {
			// 还没有任务模板：暂时不能真正启动，跳过并提醒补模板。
			note := reason
			if note == "" {
				note = "证据不足"
			}
			if err := skipStage(ctx, st, log, project, next, "该阶段暂未配置任务模板，先跳过；模型判断："+note); err != nil {
				return "", err
			}
			next = nextBlockingStage(book, next)
			continue
		}
		log.Info("可选阶段需要人工确认", "project", project.ID, "stage", next, "applicable", applicable, "confident", confident, "reason", reason)
		emit(ctx, st, log, "system", "", "stage.optional_review", "project", project.ID, project.ID, map[string]any{
			"stage": next, "applicable": applicable, "confident": confident, "reason": reason,
		})
		return next, nil
	}
	return "", nil
}

func skipStage(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, stage, reason string,
) error {
	milestones, err := st.ListMilestones(ctx, project.ID)
	if err != nil {
		return err
	}
	var target *store.Milestone
	for i := range milestones {
		if milestones[i].Stage == stage {
			target = &milestones[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("项目没有阶段：%s", stage)
	}
	if target.Status == "已完成" || target.Status == "不适用" {
		return nil
	}
	status := "不适用"
	if err := st.UpdateMilestone(ctx, project.ID, target.ID, store.MilestoneUpdate{Status: &status}); err != nil {
		return err
	}
	criteria, _ := json.Marshal(map[string]any{"optional": true, "reason": reason})
	result, _ := json.Marshal(map[string]any{"skipped": true, "reason": reason})
	gateID, err := st.UpsertGate(ctx, project.ID, stage, "不适用", "L1", criteria, result)
	if err != nil {
		return err
	}
	before, _ := json.Marshal(map[string]any{"status": target.Status})
	after, _ := json.Marshal(map[string]any{"status": "不适用", "reason": reason})
	_, _, _ = st.RecordAutonomyAction(ctx, store.AutonomyActionInput{
		ProjectID: project.ID, Action: "stage.skip", TargetType: "stage", TargetID: stage,
		Summary: "阶段「" + stage + "」不适用，已跳过：" + reason,
		Before:  before, After: after, Reversible: false,
	})
	emit(ctx, st, log, "system", "", "stage.skipped", "project", project.ID, project.ID, map[string]any{
		"stage": stage, "reason": reason, "gate_id": gateID,
	})
	managers, _ := st.ProjectManagerIDs(ctx, project.ID)
	notifyUsers(ctx, st, log, managers, "stage_skipped",
		"阶段已跳过："+stage, reason, "/projects/"+project.ID, "stage_skipped:"+project.ID+":"+stage)
	log.Info("可选阶段已跳过", "project", project.ID, "stage", stage, "reason", reason)
	return nil
}

// nextBlockingStage 返回 current 之后的下一个「阻塞」阶段。
// 并行支线阶段（blocking=false）不参与阶段推进，直接跳过——
// 它由自己的 start_after 触发启动，不作为 current_stage。
func nextBlockingStage(book *store.Playbook, current string) string {
	if book == nil {
		return ""
	}
	found := false
	for _, s := range book.Stages {
		if !found {
			if s.Key == current {
				found = true
			}
			continue
		}
		if s.Blocking {
			return s.Key
		}
	}
	return ""
}

// isParallelStage 阶段是否为并行支线（blocking=false）。
func isParallelStage(book *store.Playbook, stage string) bool {
	cfg := stageByKey(book, stage)
	return cfg != nil && !cfg.Blocking
}

// markStageInProgress 把并行阶段的里程碑从「未开始」置为「进行中」（幂等，只动未开始的）。
// 返回是否真的改了；并行阶段启动不改 project.current_stage，current_stage 只在阻塞阶段间推进。
func markStageInProgress(
	ctx context.Context, st *store.Store, log *slog.Logger,
	projectID, stageKey string, milestones []store.Milestone,
) bool {
	for i := range milestones {
		m := &milestones[i]
		if m.Stage != stageKey || m.Status != "未开始" {
			continue
		}
		doing := "进行中"
		if err := st.UpdateMilestone(ctx, projectID, m.ID, store.MilestoneUpdate{Status: &doing}); err != nil {
			log.Warn("并行阶段置进行中失败", "project", projectID, "stage", stageKey, "error", err)
			return false
		}
		m.Status = doing
		return true
	}
	return false
}

// stageBefore 返回阶段的前一个阶段（按流程顺序）。
func stageBefore(book *store.Playbook, key string) string {
	if book == nil {
		return ""
	}
	for i, s := range book.Stages {
		if s.Key == key && i > 0 {
			return book.Stages[i-1].Key
		}
	}
	return ""
}

// parallelStageReady 并行支线的启动时机：start_after 指定阶段已完成（或已跳过）后自动启动；
// start_after 为空时默认取该阶段的前一个阶段。
func parallelStageReady(book *store.Playbook, milestoneStatus map[string]string, stageKey string) bool {
	cfg := stageByKey(book, stageKey)
	if cfg == nil {
		return false
	}
	after := strings.TrimSpace(cfg.StartAfter)
	if after == "" {
		after = stageBefore(book, stageKey)
	}
	if after == "" {
		return true // 流程第一个阶段，没有前置
	}
	status, ok := milestoneStatus[after]
	if !ok {
		return false // 前置阶段还没有里程碑，等它建出来再说
	}
	return status == "已完成" || status == "不适用"
}

// stageGateEligible 判断某阶段任务完成后是否需要评估阶段门禁：
// 并行支线阶段不评估（完成只更新自己的里程碑）；非当前阶段（历史 / 跨阶段下发的任务）也不评估。
func stageGateEligible(book *store.Playbook, stage, currentStage string) bool {
	if isParallelStage(book, stage) {
		return false
	}
	if book == nil {
		return true
	}
	currentOrder, currentOK := stageOrderOf(book, currentStage)
	taskOrder, taskOK := stageOrderOf(book, stage)
	if currentOK && taskOK && taskOrder != currentOrder {
		return false
	}
	return true
}

// parallelStageAllDone 并行阶段是否已全部完成（含复核通过）。
// 任务为空不算完成：没有任务模板的并行阶段不能被误标为已完成。
func parallelStageAllDone(tasks []store.StageTask) bool {
	if len(tasks) == 0 {
		return false
	}
	for _, t := range tasks {
		if t.Status != "已完成" {
			return false
		}
		if t.ReviewStatus != "" && t.ReviewStatus != "通过" {
			return false
		}
	}
	return true
}

// finishParallelStage 并行阶段的任务全部完成时，只更新自己的里程碑：
// 不评估阶段门禁、不提议下一阶段、不改 current_stage。
func finishParallelStage(
	ctx context.Context, st *store.Store, log *slog.Logger, cfg config.Config, projectID, stage string,
) error {
	tasks, err := st.StageTaskStatus(ctx, projectID, stage)
	if err != nil {
		return err
	}
	if !parallelStageAllDone(tasks) {
		return nil
	}
	milestones, err := st.ListMilestones(ctx, projectID)
	if err != nil {
		return err
	}
	for i := range milestones {
		m := &milestones[i]
		if m.Stage != stage || m.Status == "已完成" || m.Status == "不适用" {
			continue
		}
		done := "已完成"
		actual := time.Now()
		if err := st.UpdateMilestone(ctx, projectID, m.ID,
			store.MilestoneUpdate{Status: &done, ActualDone: &actual}); err != nil {
			return err
		}
		log.Info("并行阶段已完成", "project", projectID, "stage", stage)
		emit(ctx, st, log, "agent", "", "stage.parallel_completed", "project", projectID, projectID, map[string]any{
			"stage": stage, "tasks": len(tasks),
		})
	}
	deriveAndEmit(ctx, st, log, cfg, projectID)
	return nil
}

func stageByKey(book *store.Playbook, key string) *store.PlaybookStage {
	if book == nil {
		return nil
	}
	for i := range book.Stages {
		if book.Stages[i].Key == key {
			return &book.Stages[i]
		}
	}
	return nil
}

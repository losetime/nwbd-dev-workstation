package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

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
func resolveNextStage(
	ctx context.Context, st *store.Store, log *slog.Logger, client *model.Client,
	project *store.Project, book *store.Playbook, current string,
) (string, error) {
	next := stageAfter(book, current)
	for next != "" {
		cfg := stageByKey(book, next)
		if cfg == nil || !cfg.Optional {
			return next, nil
		}
		applicable, confident, reason := judgeOptionalStage(ctx, st, client, project, next)
		if confident && !applicable {
			if err := skipStage(ctx, st, log, project, next, reason); err != nil {
				return "", err
			}
			next = stageAfter(book, next)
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
			next = stageAfter(book, next)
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

func stageAfter(book *store.Playbook, current string) string {
	if book == nil {
		return ""
	}
	for i, s := range book.Stages {
		if s.Key == current && i+1 < len(book.Stages) {
			return book.Stages[i+1].Key
		}
	}
	return ""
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

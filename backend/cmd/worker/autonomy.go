package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"strconv"

	"nwbd-dev-workstation/internal/store"
)

const (
	autonomyTaskMarkDelayed   = "task.mark_delayed"
	autonomyTaskAutoAssign    = "task.auto_assign"
	autonomyTaskAutoSplit     = "task.auto_split"
	autonomyTemplateCalibrate = "template.calibrate_estimate"
)

// autonomyActionEnabled 三级开关都开启时返回 true。
func autonomyActionEnabled(ctx context.Context, st *store.Store, projectID, action string) bool {
	global, err := st.GetGlobalAutonomy(ctx)
	if err != nil || !global.Enabled || !global.Actions[action] {
		return false
	}
	enabled, err := st.ProjectAutonomyEnabled(ctx, projectID)
	return err == nil && enabled
}

// chooseAssignee 按能力和负载选一个项目成员；doc.write 不自动派单。
func chooseAssignee(members []store.AssignableMember, capability string) (*store.AssignableMember, bool) {
	var roles []string
	switch capability {
	case "impl":
		roles = []string{"软件开发", "硬件开发"}
	case "review":
		roles = []string{"测试"}
	default:
		return nil, false
	}
	var best *store.AssignableMember
	for i := range members {
		member := &members[i]
		matched := false
		for _, role := range roles {
			if member.ProjectRole == role {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if best == nil || member.OpenTasks < best.OpenTasks ||
			(member.OpenTasks == best.OpenTasks && member.UserID < best.UserID) {
			best = member
		}
	}
	return best, best != nil
}

// calibrateEstimates 用最近 90 天有实际工时的完成记录校准模板估算。
// 样本少于 5 个或偏差在 ±30% 以内不动；动作可回滚。
func calibrateEstimates(ctx context.Context, st *store.Store, log *slog.Logger) int {
	stats, err := st.ListTaskTypeStats(ctx, 90)
	if err != nil {
		log.Warn("读取任务类型统计失败", "error", err)
		return 0
	}
	changed := 0
	for _, stat := range stats {
		if stat.Samples < 5 || stat.AvgEstimate <= 0 || stat.AvgActual <= 0 {
			continue
		}
		if stat.Ratio >= 0.7 && stat.Ratio <= 1.3 {
			continue
		}
		target := math.Round(stat.AvgActual*2) / 2
		if target < 1 {
			target = 1
		}
		if target > 80 {
			target = 80
		}
		templates, err := st.ListTemplatesByTaskType(ctx, stat.Code)
		if err != nil {
			log.Warn("读取任务模板失败", "task_type", stat.Code, "error", err)
			continue
		}
		for _, tpl := range templates {
			if math.Abs(tpl.EstimateHours-target) < 0.51 {
				continue
			}
			before, _ := json.Marshal(map[string]any{"estimate_hours": tpl.EstimateHours})
			after, _ := json.Marshal(map[string]any{
				"estimate_hours": target, "samples": stat.Samples,
				"avg_estimate": round2(stat.AvgEstimate), "avg_actual": round2(stat.AvgActual),
				"ratio": round2(stat.Ratio),
			})
			id, inserted, err := st.RecordAutonomyAction(ctx, store.AutonomyActionInput{
				ProjectID: "", Action: autonomyTemplateCalibrate,
				TargetType: "playbook_task_template", TargetID: tpl.ID,
				Summary: "模板「" + tpl.Name + "」估算 " + fmtHours(tpl.EstimateHours) +
					" → " + fmtHours(target) + "（" + strconv.Itoa(stat.Samples) + " 个样本）",
				Before: before, After: after, Reversible: true,
			})
			if err != nil || !inserted {
				continue
			}
			if err := st.UpdateTemplateEstimate(ctx, tpl.ID, target); err != nil {
				_ = st.MarkAutonomyRolledBack(ctx, id, "回滚失败", "", "更新模板失败："+err.Error())
				log.Warn("更新模板估算失败", "template", tpl.ID, "error", err)
				continue
			}
			emit(ctx, st, log, "system", "", "autonomy.estimate_calibrated", "playbook_task_template", tpl.ID, "", map[string]any{
				"task_type": stat.Code, "from": tpl.EstimateHours, "to": target, "samples": stat.Samples,
			})
			changed++
		}
	}
	if changed > 0 {
		log.Info("模板估算已校准", "templates", changed)
	}
	return changed
}

func fmtHours(hours float64) string {
	return strconv.FormatFloat(hours, 'f', 1, 64) + "h"
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}

// runAutonomySweep 对已开启自治的项目执行低风险自动动作。
// 全局开关、项目开关、动作开关三级都开启才生效；单轮最多 40 个动作。
func runAutonomySweep(ctx context.Context, st *store.Store, log *slog.Logger) {
	global, err := st.GetGlobalAutonomy(ctx)
	if err != nil {
		log.Error("读取自治设置失败", "error", err)
		return
	}
	if !global.Enabled {
		return
	}
	if !global.Actions[autonomyTaskMarkDelayed] &&
		!global.Actions[autonomyTemplateCalibrate] {
		return
	}
	if global.Actions[autonomyTemplateCalibrate] {
		calibrateEstimates(ctx, st, log)
	}
	projectIDs, err := st.EnabledAutonomyProjectIDs(ctx)
	if err != nil {
		log.Error("读取自治项目失败", "error", err)
		return
	}
	if len(projectIDs) == 0 {
		return
	}

	actorID, actorName := "", "流程管家"
	if orch, err := st.AgentByRole(ctx, "orchestrator"); err == nil && orch != nil {
		actorID, actorName = orch.ID, orch.Name
	}

	total := 0
	for _, projectID := range projectIDs {
		project, err := st.GetProject(ctx, projectID)
		if err != nil || project == nil {
			continue
		}
		if global.Actions[autonomyTaskMarkDelayed] {
			total += markOverdueTasks(ctx, st, log, project, actorID, actorName)
		}
		if total >= 40 {
			break
		}
	}
	if total > 0 {
		log.Info("自治扫描完成", "projects", len(projectIDs), "actions", total)
	}
}

// markOverdueTasks 把已过计划完成日的开放任务标记为已延期，可回滚。
func markOverdueTasks(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, actorID, actorName string,
) int {
	tasks, err := st.ListOverdueTasks(ctx, project.ID, 30)
	if err != nil {
		log.Warn("读取逾期任务失败", "project", project.ID, "error", err)
		return 0
	}
	count := 0
	for _, task := range tasks {
		if task.Status == "已延期" {
			continue
		}
		if done, err := st.HasAutonomyAction(ctx, autonomyTaskMarkDelayed, task.ID); err != nil {
			log.Warn("检查自治动作失败", "task", task.ID, "error", err)
			continue
		} else if done {
			continue
		}
		changed, before, err := st.MarkTaskDelayed(ctx, task.ID)
		if err != nil {
			log.Warn("标记逾期任务失败", "task", task.ID, "error", err)
			continue
		}
		if !changed {
			continue
		}
		beforeJSON, _ := json.Marshal(map[string]any{"status": before})
		afterJSON, _ := json.Marshal(map[string]any{
			"status": "已延期", "plan_due": task.PlanDue.Format("2006-01-02"),
		})
		_, inserted, err := st.RecordAutonomyAction(ctx, store.AutonomyActionInput{
			ProjectID: project.ID, Action: autonomyTaskMarkDelayed,
			TargetType: "task", TargetID: task.ID,
			Summary: "任务「" + task.Name + "」已过计划完成日，系统标记为已延期",
			Before:  beforeJSON, After: afterJSON, Reversible: true,
		})
		if err != nil {
			log.Warn("记录自治动作失败", "task", task.ID, "error", err)
			continue
		}
		if !inserted {
			continue
		}
		_ = st.AddTaskEvent(ctx, task.ID, "autonomy",
			"超过计划完成日 "+task.PlanDue.Format("2006-01-02")+"，系统自动标记为已延期",
			actorID, actorName, "warn", 0)
		emit(ctx, st, log, "system", actorID, "autonomy.task_delayed", "task", task.ID, project.ID, map[string]any{
			"from": before, "to": "已延期", "plan_due": task.PlanDue.Format("2006-01-02"),
		})
		count++
	}
	return count
}

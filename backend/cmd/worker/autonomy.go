package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"nwbd-dev-workstation/internal/store"
)

const (
	autonomyWeeklyReportCreate = "weekly_report.create"
	autonomyTaskMarkDelayed    = "task.mark_delayed"
	weeklyReportTypeCode       = "TT34"
)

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
	if !global.Actions[autonomyWeeklyReportCreate] && !global.Actions[autonomyTaskMarkDelayed] {
		return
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
		if global.Actions[autonomyWeeklyReportCreate] {
			total += createWeeklyReportTask(ctx, st, log, project, actorID, actorName)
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

// createWeeklyReportTask 为项目补建本周周报任务；已有同名任务则跳过。
func createWeeklyReportTask(
	ctx context.Context, st *store.Store, log *slog.Logger,
	project *store.Project, actorID, actorName string,
) int {
	start, end := currentWeek()
	name := fmt.Sprintf("项目周报（%s ~ %s）",
		start.Format("2006-01-02"), end.AddDate(0, 0, -1).Format("2006-01-02"))

	// 本周已经自动创建过（哪怕回滚了）就不再重建。
	if done, err := st.HasRecentAutonomyAction(ctx, project.ID, autonomyWeeklyReportCreate, start); err != nil {
		log.Warn("检查本周周报动作失败", "project", project.ID, "error", err)
		return 0
	} else if done {
		return 0
	}

	existing, err := st.FindTaskByTypeName(ctx, project.ID, weeklyReportTypeCode, name)
	if err != nil {
		log.Warn("检查周报任务失败", "project", project.ID, "error", err)
		return 0
	}
	if existing != "" {
		return 0
	}
	executor, err := st.AgentByRole(ctx, "executor")
	if err != nil || executor == nil {
		return 0
	}
	taskType, err := st.GetTaskType(ctx, weeklyReportTypeCode)
	if err != nil || taskType == nil {
		return 0
	}
	ownerID, ownerJobType, ownerName, err := pickOwner(ctx, st, project.ID, "")
	if err != nil {
		log.Debug("项目没有在任项目经理，跳过自动周报", "project", project.ID)
		return 0
	}

	due := end.AddDate(0, 0, -1)
	id, err := st.CreateTask(ctx, project.ID, store.TaskInput{
		Name: name, Stage: project.CurrentStage, OwnerID: ownerID, JobType: ownerJobType,
		PlanStart: &start, PlanDue: &due, EstimateHours: 2, CreatedBy: ownerID,
		TaskType: taskType.Name, TaskTypeCode: taskType.Code,
		ArchiveFolder: taskType.ArchiveFolder, ArchiveTarget: taskType.ArchiveTarget,
		RecommendedPlatform: taskType.RecommendedPlatform, RecommendedModel: taskType.RecommendedModel,
		ExecutorActorID: executor.ID,
		Acceptance: []string{
			"包含七个规定章节", "日期、里程碑和任务状态与项目数据一致", "引用项目资料时使用 [K] 编号",
		},
	})
	if err != nil {
		log.Warn("自动创建周报任务失败", "project", project.ID, "error", err)
		return 0
	}

	afterJSON, _ := json.Marshal(map[string]any{
		"task_id": id, "name": name, "owner_id": ownerID, "owner_name": ownerName,
		"week_start": start.Format("2006-01-02"), "week_end": due.Format("2006-01-02"),
	})
	_, inserted, err := st.RecordAutonomyAction(ctx, store.AutonomyActionInput{
		ProjectID: project.ID, Action: autonomyWeeklyReportCreate,
		TargetType: "task", TargetID: id,
		Summary: "自动创建本周周报任务（" + ownerName + "，" +
			start.Format("01-02") + " ~ " + due.Format("01-02") + "）",
		Before: []byte("{}"), After: afterJSON, Reversible: true,
	})
	if err != nil || !inserted {
		log.Warn("记录自动周报动作失败", "task", id, "error", err)
	}
	_ = st.AddTaskEvent(ctx, id, "autonomy",
		"由平台按自治策略自动创建并派给平台执行者", actorID, actorName, "info", 0)
	emit(ctx, st, log, "system", actorID, "task.created", "task", id, project.ID, map[string]any{
		"name": name, "stage": project.CurrentStage, "task_type_code": taskType.Code,
		"owner_id": ownerID, "automatic": true,
	})
	emit(ctx, st, log, "system", actorID, "autonomy.weekly_report_created", "task", id, project.ID, map[string]any{
		"name": name, "owner": ownerName, "executor": executor.Name,
		"week_start": start.Format("2006-01-02"), "week_end": due.Format("2006-01-02"),
	})
	log.Info("已自动创建周报任务", "project", project.ID, "task", id, "owner", ownerName)
	return 1
}

// currentWeek 返回本周周一与下周一。
func currentWeek() (time.Time, time.Time) {
	now := time.Now()
	offset := (int(now.Weekday()) + 6) % 7
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -offset)
	return start, start.AddDate(0, 0, 7)
}

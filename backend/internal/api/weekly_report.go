package api

import (
	"fmt"
	"net/http"
	"time"

	"nwbd-dev-workstation/internal/store"
)

const weeklyReportTypeCode = "TT34"

// POST /api/projects/{id}/weekly-report 为项目生成本周周报任务，交给平台执行者。
func (a *API) createWeeklyReport(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	projectID := r.PathValue("id")
	allowed, err := a.canManageProject(r, user, projectID)
	if err != nil {
		a.fail(w, "校验项目权限失败", err)
		return
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有部门经理或本项目的项目经理可以生成周报", nil)
		return
	}
	project, err := a.store.GetProject(r.Context(), projectID)
	if err != nil || project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}

	// 本周（周一 ~ 周日）
	now := time.Now()
	offset := (int(now.Weekday()) + 6) % 7
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -offset)
	end := start.AddDate(0, 0, 7)
	name := fmt.Sprintf("项目周报（%s ~ %s）", start.Format("2006-01-02"), end.AddDate(0, 0, -1).Format("2006-01-02"))

	if existing, err := a.store.FindTaskByTypeName(r.Context(), project.ID, weeklyReportTypeCode, name); err != nil {
		a.fail(w, "检查周报任务失败", err)
		return
	} else if existing != "" {
		writeOK(w, map[string]any{"id": existing, "existed": true})
		return
	}

	agent, err := a.store.AgentByRole(r.Context(), "executor")
	if err != nil {
		a.fail(w, "读取执行者失败", err)
		return
	}
	if agent == nil {
		writeError(w, http.StatusServiceUnavailable, "NO_EXECUTOR", "没有启用的执行者智能体", nil)
		return
	}
	tt, err := a.store.GetTaskType(r.Context(), weeklyReportTypeCode)
	if err != nil || tt == nil {
		writeError(w, http.StatusServiceUnavailable, "TASK_TYPE_MISSING", "缺少「项目周报」任务类型", nil)
		return
	}

	ownerID, ownerJobType := user.ID, user.JobType
	if members, err := a.store.ListMembers(r.Context(), project.ID); err == nil {
		for _, m := range members {
			if m.ProjectRole == "项目经理" && m.Status == "参与中" {
				ownerID, ownerJobType = m.UserID, m.JobType
				break
			}
		}
	}

	due := end.AddDate(0, 0, -1)
	id, err := a.store.CreateTask(r.Context(), project.ID, store.TaskInput{
		Name: name, Stage: project.CurrentStage, OwnerID: ownerID, JobType: ownerJobType,
		PlanStart: &start, PlanDue: &due, EstimateHours: 2,
		CreatedBy: user.ID, TaskType: tt.Name, TaskTypeCode: tt.Code,
		ArchiveFolder: tt.ArchiveFolder, ArchiveTarget: tt.ArchiveTarget,
		RecommendedPlatform: tt.RecommendedPlatform, RecommendedModel: tt.RecommendedModel,
		ExecutorActorID: agent.ID,
	})
	if err != nil {
		a.fail(w, "创建周报任务失败", err)
		return
	}
	a.writeAudit(r, "weekly_report.create", "task", id, map[string]any{
		"project": projectID, "name": name, "executor": agent.Name,
	})
	a.emitEvent(r, "task.created", "task", id, projectID, map[string]any{
		"name": name, "task_type": tt.Name, "task_type_code": tt.Code,
		"owner_id": ownerID, "executor_actor_id": agent.ID, "executor": agent.Name,
	})
	writeOK(w, map[string]any{"id": id})
}

package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/store"
)

// POST /api/projects/{id}/start-proposal
//
// 项目因启动提议被拒绝而停留在「未开始」时，部门经理或项目经理可以重新提交启动确认。
func (a *API) proposeProjectStart(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	project, err := a.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil || project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	if strings.TrimSpace(project.Status) != "未开始" {
		writeError(w, http.StatusConflict, "PROJECT_STARTED", "项目已经开始，无需重新启动", nil)
		return
	}
	if !isBoss(user) {
		isManager, err := a.store.IsProjectManager(r.Context(), project.ID, user.ID)
		if err != nil {
			a.fail(w, "校验项目权限失败", err)
			return
		}
		if !isManager {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只有部门经理或项目经理可以重新发起启动", nil)
			return
		}
	}
	tasks, err := a.store.ListTasks(r.Context(), project.ID)
	if err != nil {
		a.fail(w, "读取项目任务失败", err)
		return
	}
	if len(tasks) > 0 {
		writeError(w, http.StatusConflict, "PROJECT_STARTED", "项目已经生成任务，无需重新启动", nil)
		return
	}
	pending, err := a.store.ListProjectDecisions(r.Context(), project.ID, "提议", 20)
	if err != nil {
		a.fail(w, "读取待确认提议失败", err)
		return
	}
	for _, d := range pending {
		if d.Action == "project.start" {
			writeError(w, http.StatusConflict, "START_ALREADY_PENDING", "已有待确认的启动提议，请等待部门经理处理", nil)
			return
		}
	}
	stage := strings.TrimSpace(project.CurrentStage)
	if stage == "" {
		writeError(w, http.StatusUnprocessableEntity, "NO_STAGE", "项目还没有配置阶段，无法启动", nil)
		return
	}
	agent, err := a.store.AgentByRole(r.Context(), "orchestrator")
	if err != nil || agent == nil {
		writeError(w, http.StatusServiceUnavailable, "NO_ORCHESTRATOR", "没有启用的流程管家，暂时无法发起启动确认", nil)
		return
	}

	decisionID, _, err := a.store.CreateDecision(r.Context(), store.DecisionInput{
		AgentID: agent.ID, ProjectID: project.ID,
		Action: "project.start", TargetType: "stage", TargetID: stage,
		Title:          "确认启动项目「" + project.Name + "」",
		Reason:         "项目处于未开始状态，重新提交启动确认；部门经理批准后开启「" + stage + "」并生成任务。",
		RiskLevel:      "L3",
		IdempotencyKey: fmt.Sprintf("proposal:project_start:%s:%d", project.ID, time.Now().UnixNano()),
	})
	if err != nil {
		a.fail(w, "创建启动提议失败", err)
		return
	}
	if bosses, err := a.store.DeptManagerIDs(r.Context()); err == nil {
		for _, uid := range bosses {
			_, _ = a.store.CreateNotification(r.Context(), uid, "system_todo",
				"项目「"+project.Name+"」待确认启动",
				"项目已重新提交启动确认，批准后开启「"+stage+"」并生成任务。",
				"/projects/"+project.ID, "project_start:"+project.ID+":"+decisionID)
		}
	}
	a.emitEvent(r, "project.start_proposed", "project", project.ID, project.ID, map[string]any{
		"decision_id": decisionID, "stage": stage, "project_code": project.Code, "trigger": "manual_restart",
	})
	writeOK(w, map[string]any{"decision_id": decisionID})
}

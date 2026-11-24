package api

import (
	"net/http"
	"strconv"
	"time"

	"nwbd-dev-workstation/internal/metrics"
	"nwbd-dev-workstation/internal/store"
)

// resourceAccess 资源视图只给部门经理看。
func (a *API) resourceAccess(w http.ResponseWriter, r *http.Request) (*store.Person, bool) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return nil, false
	}
	if !isBoss(user) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有部门经理可以查看资源视图", nil)
		return nil, false
	}
	return user, true
}

// resourcePersonView 输出一行人员。
func resourcePersonView(p store.ResourcePerson) map[string]any {
	release := any(nil)
	if p.ReleaseDate != nil {
		release = p.ReleaseDate.Format("2006-01-02")
	}
	return map[string]any{
		"id": p.ID, "name": p.Name, "dept": p.Dept, "job_type": p.JobType,
		"title": p.Title, "level": p.Level,
		"project_open": p.ProjectOpen, "daily_open": p.DailyOpen,
		"open_total": p.ProjectOpen + p.DailyOpen, "overdue": p.Overdue,
		"release_date": release,
	}
}

// resourceTaskView 输出一条在办任务。
func resourceTaskView(t store.ResourceTask, now time.Time) map[string]any {
	return map[string]any{
		"id": t.ID, "title": t.Title, "status": t.Status, "priority": t.Priority,
		"plan_start": t.PlanStart, "plan_due": t.PlanDue,
		"project_id": t.ProjectID, "project_name": t.ProjectName,
		"task_type": t.TaskType, "daily": t.Daily,
		"overdue": metrics.IsTaskOverdue(t.Status, t.PlanDue, now),
	}
}

// GET /api/resources 资源视图：研发部人员负荷概览。
func (a *API) listResources(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.resourceAccess(w, r); !ok {
		return
	}
	people, err := a.store.ListResourcePeople(r.Context())
	if err != nil {
		a.fail(w, "读取研发部人员失败", err)
		return
	}
	if err := a.store.FillResourceStats(r.Context(), people); err != nil {
		a.fail(w, "统计任务负荷失败", err)
		return
	}
	assignments, err := a.store.CountResourceAssignments(r.Context(), people)
	if err != nil {
		a.fail(w, "统计项目投入失败", err)
		return
	}

	items := make([]map[string]any, 0, len(people))
	openTasks, overdue := 0, 0
	for _, p := range people {
		items = append(items, resourcePersonView(p))
		openTasks += p.ProjectOpen + p.DailyOpen
		overdue += p.Overdue
	}
	writeOK(w, map[string]any{
		"summary": map[string]any{
			"people":      len(people),
			"assignments": assignments,
			"open_tasks":  openTasks,
			"overdue":     overdue,
		},
		"items": items,
	})
}

// resourcePerson 校验目标人员属于研发部且在职。
func (a *API) resourcePerson(r *http.Request) (*store.Person, bool) {
	person, err := a.store.GetPerson(r.Context(), r.PathValue("id"))
	if err != nil || person == nil || person.Dept != "研发部" || person.Status != "在职" {
		return nil, false
	}
	return person, true
}

// GET /api/resources/{id}/tasks 某人的在办任务明细。
func (a *API) listResourcePersonTasks(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.resourceAccess(w, r); !ok {
		return
	}
	person, ok := a.resourcePerson(r)
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "人员不存在或不在研发部", nil)
		return
	}
	tasks, err := a.store.ListPersonOpenTasks(r.Context(), person.ID)
	if err != nil {
		a.fail(w, "读取人员任务失败", err)
		return
	}
	now := time.Now()
	items := make([]map[string]any, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, resourceTaskView(t, now))
	}
	writeOK(w, map[string]any{
		"person": map[string]any{"id": person.ID, "name": person.Name},
		"items":  items,
	})
}

// GET /api/resources/{id}/calendar 某人未来 N 天的任务（日历组件数据）。
func (a *API) resourceCalendar(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.resourceAccess(w, r); !ok {
		return
	}
	person, ok := a.resourcePerson(r)
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "人员不存在或不在研发部", nil)
		return
	}
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 7 || days > 31 {
		days = 14
	}
	tasks, err := a.store.ListPersonOpenTasks(r.Context(), person.ID)
	if err != nil {
		a.fail(w, "读取人员任务失败", err)
		return
	}
	now := time.Now()
	items := make([]map[string]any, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, resourceTaskView(t, now))
	}
	writeOK(w, map[string]any{
		"person": map[string]any{"id": person.ID, "name": person.Name},
		"start":  now.Format("2006-01-02"),
		"days":   days,
		"items":  items,
	})
}

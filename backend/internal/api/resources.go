package api

import (
	"net/http"
	"time"

	"nwbd-dev-workstation/internal/metrics"
	"nwbd-dev-workstation/internal/store"
)

// resourceScope 资源视图的数据范围。
//
// 部门经理：研发部全体 + 全部项目经理，统计全部项目；
// 项目经理：自己项目里参与中的研发部成员（排除自己），只统计自己项目。
type resourceScope struct {
	people     []store.ResourcePerson
	projectIDs []string // nil = 不限项目
	month      string
	monthStart time.Time
	monthEnd   time.Time
	workdays   int
}

func (a *API) buildResourceScope(w http.ResponseWriter, r *http.Request) (*resourceScope, bool) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return nil, false
	}

	start, end, label, workdays := parseResourceMonth(r.URL.Query().Get("month"))
	scope := &resourceScope{month: label, monthStart: start, monthEnd: end, workdays: workdays}

	switch user.JobType {
	case "部门经理":
		people, err := a.store.ListResourcePeople(r.Context())
		if err != nil {
			a.fail(w, "读取人员失败", err)
			return nil, false
		}
		scope.people = people
		scope.projectIDs = nil
	case "项目经理":
		projects, err := a.store.PMProjectIDs(r.Context(), user.ID)
		if err != nil {
			a.fail(w, "读取项目经理项目失败", err)
			return nil, false
		}
		people, err := a.store.ListPMResourcePeople(r.Context(), user.ID)
		if err != nil {
			a.fail(w, "读取项目成员失败", err)
			return nil, false
		}
		scope.people = people
		if projects == nil {
			projects = []string{}
		}
		scope.projectIDs = projects
	default:
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有部门经理或项目经理可以查看资源视图", nil)
		return nil, false
	}
	return scope, true
}

// parseResourceMonth 解析 YYYY-MM；默认当前月。工作日按周一到周五计算。
func parseResourceMonth(raw string) (start, end time.Time, label string, workdays int) {
	now := time.Now()
	year, month := now.Year(), now.Month()
	if len(raw) == 7 && raw[4] == '-' {
		if parsed, err := time.ParseInLocation("2006-01", raw, time.Local); err == nil {
			year, month = parsed.Year(), parsed.Month()
		}
	}
	start = time.Date(year, month, 1, 0, 0, 0, 0, time.Local)
	end = start.AddDate(0, 1, 0)
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			workdays++
		}
	}
	return start, end, start.Format("2006-01"), workdays
}

func resourcePersonView(p store.ResourcePerson) map[string]any {
	release := any(nil)
	if p.ReleaseDate != nil {
		release = p.ReleaseDate.Format("2006-01-02")
	}
	var completion any
	if p.CompletionRate != nil {
		completion = *p.CompletionRate
	}
	return map[string]any{
		"id": p.ID, "name": p.Name, "dept": p.Dept, "job_type": p.JobType,
		"title": p.Title, "level": p.Level,
		"project_open": p.ProjectOpen, "daily_open": p.DailyOpen,
		"open_total": p.ProjectOpen + p.DailyOpen, "overdue": p.Overdue,
		"release_date":    release,
		"completed_tasks": p.CompletedTasks, "on_time_tasks": p.OnTimeTasks,
		"completion_rate": completion, "saturation": p.Saturation,
	}
}

func resourceTaskView(t store.ResourceTask, now time.Time) map[string]any {
	return map[string]any{
		"id": t.ID, "title": t.Title, "status": t.Status, "priority": t.Priority,
		"plan_start": t.PlanStart, "plan_due": t.PlanDue,
		"project_id": t.ProjectID, "project_name": t.ProjectName,
		"task_type": t.TaskType, "daily": t.Daily,
		"overdue": metrics.IsTaskOverdue(t.Status, t.PlanDue, now),
	}
}

// GET /api/resources 资源视图：负荷 + 所选月份完成率/饱和度。
func (a *API) listResources(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.buildResourceScope(w, r)
	if !ok {
		return
	}
	if err := a.store.FillResourceOpenStats(r.Context(), scope.people, scope.projectIDs); err != nil {
		a.fail(w, "统计任务负荷失败", err)
		return
	}
	standardHours := scope.workdays * 8
	if err := a.store.FillResourceMonthStats(r.Context(), scope.people, scope.monthStart, scope.monthEnd, standardHours, scope.projectIDs); err != nil {
		a.fail(w, "统计考核指标失败", err)
		return
	}
	assignments, err := a.store.CountResourceAssignments(r.Context(), scope.people)
	if err != nil {
		a.fail(w, "统计项目投入失败", err)
		return
	}

	items := make([]map[string]any, 0, len(scope.people))
	openTasks, overdue := 0, 0
	completionSum, completionPeople := 0, 0
	saturationSum, zeroHours, overload, lowLoad := 0, 0, 0, 0
	for _, p := range scope.people {
		items = append(items, resourcePersonView(p))
		openTasks += p.ProjectOpen + p.DailyOpen
		overdue += p.Overdue
		if p.CompletionRate != nil {
			completionSum += *p.CompletionRate
			completionPeople++
		}
		saturationSum += p.Saturation
		if p.Hours == 0 {
			zeroHours++
		}
		if p.Saturation > 100 {
			overload++
		}
		if p.Saturation < 50 {
			lowLoad++
		}
	}
	avgCompletion := any(nil)
	if completionPeople > 0 {
		avgCompletion = int(float64(completionSum)/float64(completionPeople) + 0.5)
	}
	avgSaturation := 0
	if len(scope.people) > 0 {
		avgSaturation = int(float64(saturationSum)/float64(len(scope.people)) + 0.5)
	}

	writeOK(w, map[string]any{
		"summary": map[string]any{
			"people":            len(scope.people),
			"assignments":       assignments,
			"open_tasks":        openTasks,
			"overdue":           overdue,
			"month":             scope.month,
			"workdays":          scope.workdays,
			"standard_hours":    standardHours,
			"avg_completion":    avgCompletion,
			"completion_people": completionPeople,
			"avg_saturation":    avgSaturation,
			"zero_hours":        zeroHours,
			"overload":          overload,
			"low_load":          lowLoad,
		},
		"items": items,
	})
}

// scopedPerson 在可见范围内找目标人员。
func (a *API) scopedPerson(w http.ResponseWriter, r *http.Request, scope *resourceScope) (*store.ResourcePerson, bool) {
	id := r.PathValue("id")
	for i := range scope.people {
		if scope.people[i].ID == id {
			return &scope.people[i], true
		}
	}
	writeError(w, http.StatusNotFound, "NOT_FOUND", "人员不在你可查看的范围内", nil)
	return nil, false
}

// GET /api/resources/{id}/tasks 某人的在办任务明细。
func (a *API) listResourcePersonTasks(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.buildResourceScope(w, r)
	if !ok {
		return
	}
	person, ok := a.scopedPerson(w, r, scope)
	if !ok {
		return
	}
	tasks, err := a.store.ListPersonOpenTasks(r.Context(), person.ID, scope.projectIDs)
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

// GET /api/resources/{id}/calendar 某人全部在办任务（月历组件数据）。
func (a *API) resourceCalendar(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.buildResourceScope(w, r)
	if !ok {
		return
	}
	person, ok := a.scopedPerson(w, r, scope)
	if !ok {
		return
	}
	tasks, err := a.store.ListPersonOpenTasks(r.Context(), person.ID, scope.projectIDs)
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
		"items":  items,
	})
}

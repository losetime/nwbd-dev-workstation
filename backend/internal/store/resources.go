package store

import (
	"context"
	"time"
)

// ResourcePerson 是资源视图里的一行研发部人员。
type ResourcePerson struct {
	ID      string
	Name    string
	Dept    string
	JobType string
	Title   string
	Level   string
	// 统计值
	ProjectOpen int
	DailyOpen   int
	Overdue     int
	ReleaseDate *time.Time
}

// ResourceTask 是资源视图明细/日历里的一条在办任务。
type ResourceTask struct {
	ID          string
	Title       string
	Status      string
	Priority    string
	PlanStart   *time.Time
	PlanDue     *time.Time
	ProjectID   string
	ProjectName string
	TaskType    string
	Daily       bool
	Overdue     bool
}

// ListResourcePeople 研发部在职人员（含岗位与头衔）。
func (s *Store) ListResourcePeople(ctx context.Context) ([]ResourcePerson, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, dept, job_type, COALESCE(title, ''), COALESCE(level, '')
		FROM app_user
		WHERE status = '在职' AND dept = '研发部'
		ORDER BY CASE job_type WHEN '部门经理' THEN 0 WHEN '开发' THEN 1 WHEN '测试' THEN 2 ELSE 3 END, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ResourcePerson, 0, 32)
	for rows.Next() {
		var p ResourcePerson
		if err := rows.Scan(&p.ID, &p.Name, &p.Dept, &p.JobType, &p.Title, &p.Level); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// FillResourceStats 汇总每个人的在办任务、逾期与截止释放日。
func (s *Store) FillResourceStats(ctx context.Context, people []ResourcePerson) error {
	ids := make([]string, 0, len(people))
	for i := range people {
		ids = append(ids, people[i].ID)
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.owner_id,
			count(*) FILTER (WHERE COALESCE(tt.group_name, '') <> '日常任务') AS project_open,
			count(*) FILTER (WHERE COALESCE(tt.group_name, '') = '日常任务') AS daily_open,
			count(*) FILTER (WHERE t.plan_due IS NOT NULL AND t.plan_due::date < CURRENT_DATE) AS overdue,
			max(t.plan_due)::date AS release_date
		FROM task t
		LEFT JOIN task_type tt ON tt.code = t.task_type_code
		WHERE t.owner_id = ANY($1)
			AND t.status IN ('未开始', '进行中', '已延期')
		GROUP BY t.owner_id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()

	byID := make(map[string]*ResourcePerson, len(people))
	for i := range people {
		byID[people[i].ID] = &people[i]
	}
	for rows.Next() {
		var ownerID string
		var projectOpen, dailyOpen, overdue int
		var release *time.Time
		if err := rows.Scan(&ownerID, &projectOpen, &dailyOpen, &overdue, &release); err != nil {
			return err
		}
		if p, ok := byID[ownerID]; ok {
			p.ProjectOpen = projectOpen
			p.DailyOpen = dailyOpen
			p.Overdue = overdue
			p.ReleaseDate = release
		}
	}
	return rows.Err()
}

// CountResourceAssignments 研发部人员当前参与中的项目关系数。
func (s *Store) CountResourceAssignments(ctx context.Context, people []ResourcePerson) (int, error) {
	ids := make([]string, 0, len(people))
	for i := range people {
		ids = append(ids, people[i].ID)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM project_member
		WHERE status = '参与中' AND user_id = ANY($1)`, ids).Scan(&n)
	return n, err
}

// ListPersonOpenTasks 某人所有在办任务（按计划完成日升序，无日期在后）。
func (s *Store) ListPersonOpenTasks(ctx context.Context, userID string) ([]ResourceTask, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.name, t.status, t.priority, t.plan_start, t.plan_due,
			t.project_id, p.name, COALESCE(tt.name, ''), COALESCE(tt.group_name, '')
		FROM task t
		JOIN project p ON p.id = t.project_id
		LEFT JOIN task_type tt ON tt.code = t.task_type_code
		WHERE t.owner_id = $1 AND t.status IN ('未开始', '进行中', '已延期')
		ORDER BY (t.plan_due IS NULL), t.plan_due, t.created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ResourceTask, 0, 8)
	for rows.Next() {
		var t ResourceTask
		var group string
		if err := rows.Scan(&t.ID, &t.Title, &t.Status, &t.Priority, &t.PlanStart, &t.PlanDue,
			&t.ProjectID, &t.ProjectName, &t.TaskType, &group); err != nil {
			return nil, err
		}
		t.Daily = group == "日常任务"
		out = append(out, t)
	}
	return out, rows.Err()
}

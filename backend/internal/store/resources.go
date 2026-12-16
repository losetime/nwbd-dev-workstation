package store

import (
	"context"
	"time"
)

// ResourcePerson 是资源视图里的一行人员。
type ResourcePerson struct {
	ID      string
	Name    string
	Dept    string
	JobType string
	Title   string
	Level   string
	// 当前负荷
	ProjectOpen int
	DailyOpen   int
	Overdue     int
	ReleaseDate *time.Time
	// 考核（所选月份）
	CompletedTasks int
	OnTimeTasks    int
	CompletionRate *int
	Saturation     int
	Hours          float64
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

const resourcePersonColumns = `id, name, dept, job_type, COALESCE(title, ''), COALESCE(level, '')`

func scanResourcePeople(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]ResourcePerson, error) {
	out := make([]ResourcePerson, 0, 40)
	for rows.Next() {
		var p ResourcePerson
		if err := rows.Scan(&p.ID, &p.Name, &p.Dept, &p.JobType, &p.Title, &p.Level); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListResourcePeople 部门经理可见的人：研发部全体 + 全部在职项目经理。
func (s *Store) ListResourcePeople(ctx context.Context) ([]ResourcePerson, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+resourcePersonColumns+`
		FROM app_user
		WHERE status = '在职' AND (dept = '研发部' OR job_type = '项目经理')
		ORDER BY CASE job_type WHEN '部门经理' THEN 0 WHEN '项目经理' THEN 1 WHEN '开发' THEN 2 WHEN '测试' THEN 3 ELSE 4 END, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanResourcePeople(rows)
}

// PMProjectIDs 项目经理自己在做项目经理的项目。
func (s *Store) PMProjectIDs(ctx context.Context, pmID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.project_id FROM project_member m
		JOIN project p ON p.id = m.project_id AND p.deleted_at IS NULL
		WHERE m.user_id = $1 AND m.project_role = '项目经理' AND m.status = '参与中'`, pmID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 8)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListPMResourcePeople 项目经理可见的人：自己项目里参与中的研发部成员（排除自己）。
func (s *Store) ListPMResourcePeople(ctx context.Context, pmID string) ([]ResourcePerson, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+`u.id, u.name, u.dept, u.job_type, COALESCE(u.title, ''), COALESCE(u.level, '')`+`
		FROM app_user u
		WHERE u.status = '在职' AND u.dept = '研发部' AND u.id <> $1
			AND EXISTS (
				SELECT 1
				FROM project_member m
				JOIN project_member pm ON pm.project_id = m.project_id
				WHERE m.user_id = u.id AND m.status = '参与中'
					AND pm.user_id = $1 AND pm.project_role = '项目经理' AND pm.status = '参与中'
			)
		ORDER BY CASE u.job_type WHEN '开发' THEN 1 WHEN '测试' THEN 2 ELSE 3 END, u.name`, pmID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanResourcePeople(rows)
}

// FillResourceOpenStats 汇总当前在办任务、逾期与截止释放日。
func (s *Store) FillResourceOpenStats(ctx context.Context, people []ResourcePerson, projectIDs []string) error {
	ids := personIDs(people)
	if len(ids) == 0 {
		return nil
	}
	sql := `
		SELECT t.owner_id,
			count(*) FILTER (WHERE COALESCE(tt.group_name, '') <> '日常任务') AS project_open,
			count(*) FILTER (WHERE COALESCE(tt.group_name, '') = '日常任务') AS daily_open,
			count(*) FILTER (WHERE t.plan_due IS NOT NULL AND t.plan_due::date < CURRENT_DATE) AS overdue,
			max(t.plan_due)::date AS release_date
		FROM task t
		LEFT JOIN task_type tt ON tt.code = t.task_type_code
		WHERE t.owner_id = ANY($1) AND t.status IN ('未开始', '进行中', '已延期')
		  AND EXISTS (SELECT 1 FROM project p WHERE p.id = t.project_id AND p.deleted_at IS NULL)`
	args := []any{ids}
	if projectIDs != nil {
		if len(projectIDs) == 0 {
			return nil
		}
		args = append(args, projectIDs)
		sql += " AND t.project_id = ANY($2)"
	}
	sql += " GROUP BY t.owner_id"

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	byID := personMap(people)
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

// FillResourceMonthStats 计算所选月份的按时完成率与饱和度。
func (s *Store) FillResourceMonthStats(ctx context.Context, people []ResourcePerson, monthStart, monthEnd time.Time, standardHours int, projectIDs []string) error {
	ids := personIDs(people)
	if len(ids) == 0 {
		return nil
	}

	// 1) 当月完成的任务数与按时数
	taskSQL := `
		SELECT t.owner_id, count(*), count(*) FILTER (WHERE t.actual_done::date <= t.plan_due::date)
		FROM task t
		WHERE t.owner_id = ANY($1) AND t.status = '已完成'
			AND t.actual_done >= $2 AND t.actual_done < $3 AND t.plan_due IS NOT NULL
			AND EXISTS (SELECT 1 FROM project p WHERE p.id = t.project_id AND p.deleted_at IS NULL)`
	taskArgs := []any{ids, monthStart, monthEnd}
	if projectIDs != nil {
		if len(projectIDs) == 0 {
			return nil
		}
		taskArgs = append(taskArgs, projectIDs)
		taskSQL += " AND t.project_id = ANY($4)"
	}
	taskSQL += " GROUP BY t.owner_id"

	rows, err := s.pool.Query(ctx, taskSQL, taskArgs...)
	if err != nil {
		return err
	}
	byID := personMap(people)
	for rows.Next() {
		var ownerID string
		var completed, onTime int
		if err := rows.Scan(&ownerID, &completed, &onTime); err != nil {
			rows.Close()
			return err
		}
		if p, ok := byID[ownerID]; ok {
			p.CompletedTasks = completed
			p.OnTimeTasks = onTime
			if completed > 0 {
				rate := int(float64(onTime)/float64(completed)*100 + 0.5)
				p.CompletionRate = &rate
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// 2) 当月工时 → 饱和度
	hoursSQL := `
		SELECT user_id, COALESCE(sum(hours), 0)
		FROM timesheet
		WHERE user_id = ANY($1) AND work_date >= $2 AND work_date < $3`
	hoursArgs := []any{ids, monthStart, monthEnd}
	if projectIDs != nil {
		hoursArgs = append(hoursArgs, projectIDs)
		hoursSQL += " AND project_id = ANY($4)"
	}
	hoursSQL += " GROUP BY user_id"

	hrows, err := s.pool.Query(ctx, hoursSQL, hoursArgs...)
	if err != nil {
		return err
	}
	defer hrows.Close()
	for hrows.Next() {
		var userID string
		var hours float64
		if err := hrows.Scan(&userID, &hours); err != nil {
			return err
		}
		if p, ok := byID[userID]; ok {
			p.Hours = hours
			if standardHours > 0 {
				p.Saturation = int(hours/float64(standardHours)*100 + 0.5)
			}
		}
	}
	return hrows.Err()
}

// CountResourceAssignments 可见人员当前参与中的项目关系数。
func (s *Store) CountResourceAssignments(ctx context.Context, people []ResourcePerson) (int, error) {
	ids := personIDs(people)
	if len(ids) == 0 {
		return 0, nil
	}
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM project_member
		WHERE status = '参与中' AND user_id = ANY($1)`, ids).Scan(&n)
	return n, err
}

// ListPersonOpenTasks 某人所有在办任务；projectIDs 非 nil 时只取这些项目。
func (s *Store) ListPersonOpenTasks(ctx context.Context, userID string, projectIDs []string) ([]ResourceTask, error) {
	sql := `
		SELECT t.id, t.name, t.status, t.priority, t.plan_start, t.plan_due,
			t.project_id, p.name, COALESCE(tt.name, ''), COALESCE(tt.group_name, '')
		FROM task t
		JOIN project p ON p.id = t.project_id AND p.deleted_at IS NULL
		LEFT JOIN task_type tt ON tt.code = t.task_type_code
		WHERE t.owner_id = $1 AND t.status IN ('未开始', '进行中', '已延期')`
	args := []any{userID}
	if projectIDs != nil {
		if len(projectIDs) == 0 {
			return []ResourceTask{}, nil
		}
		args = append(args, projectIDs)
		sql += " AND t.project_id = ANY($2)"
	}
	sql += " ORDER BY (t.plan_due IS NULL), t.plan_due, t.created_at"

	rows, err := s.pool.Query(ctx, sql, args...)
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

func personIDs(people []ResourcePerson) []string {
	ids := make([]string, 0, len(people))
	for i := range people {
		ids = append(ids, people[i].ID)
	}
	return ids
}

func personMap(people []ResourcePerson) map[string]*ResourcePerson {
	byID := make(map[string]*ResourcePerson, len(people))
	for i := range people {
		byID[people[i].ID] = &people[i]
	}
	return byID
}

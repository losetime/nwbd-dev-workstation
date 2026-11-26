package store

import (
	"context"
)

// TaskTypeStat 是按任务类型汇总的完成情况与估算偏差。
type TaskTypeStat struct {
	Code        string
	Name        string
	Done        int
	Samples     int
	Rework      int
	OnTime      int
	AvgEstimate float64
	AvgActual   float64
	Ratio       float64
}

// ListTaskTypeStats 汇总最近 N 天完成的任务；Samples 只统计有实际工时的任务。
func (s *Store) ListTaskTypeStats(ctx context.Context, days int) ([]TaskTypeStat, error) {
	if days <= 0 || days > 365 {
		days = 90
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.task_type_code, COALESCE(tt.name, t.task_type_code),
			count(*),
			count(*) FILTER (WHERE t.actual_hours > 0),
			count(*) FILTER (WHERE t.review_rounds > 0),
			count(*) FILTER (WHERE t.actual_done IS NOT NULL AND t.plan_due IS NOT NULL AND t.actual_done <= t.plan_due),
			COALESCE(avg(t.estimate_hours) FILTER (WHERE t.actual_hours > 0), 0),
			COALESCE(avg(t.actual_hours) FILTER (WHERE t.actual_hours > 0), 0)
		FROM task t LEFT JOIN task_type tt ON tt.code = t.task_type_code
		WHERE t.status = '已完成' AND t.finished_at >= now() - make_interval(days => $1)
		  AND COALESCE(t.task_type_code, '') <> ''
		GROUP BY 1, 2
		ORDER BY 3 DESC`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TaskTypeStat, 0, 16)
	for rows.Next() {
		var item TaskTypeStat
		if err := rows.Scan(&item.Code, &item.Name, &item.Done, &item.Samples, &item.Rework,
			&item.OnTime, &item.AvgEstimate, &item.AvgActual); err != nil {
			return nil, err
		}
		if item.AvgEstimate > 0 {
			item.Ratio = item.AvgActual / item.AvgEstimate
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// MemberLoad 是成员当前负载。
type MemberLoad struct {
	UserID    string
	Name      string
	JobType   string
	OpenTasks int
	Overdue   int
	Projects  int
}

// ListMemberLoads 未完成任务最多的成员。
func (s *Store) ListMemberLoads(ctx context.Context, limit int) ([]MemberLoad, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.owner_id, u.name, u.job_type, count(*),
			count(*) FILTER (WHERE t.plan_due IS NOT NULL AND t.plan_due < CURRENT_DATE),
			count(DISTINCT t.project_id)
		FROM task t JOIN app_user u ON u.id = t.owner_id
		WHERE t.status IN ('未开始', '进行中', '已延期')
		GROUP BY 1, 2, 3
		ORDER BY 4 DESC, 2
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MemberLoad, 0, limit)
	for rows.Next() {
		var m MemberLoad
		if err := rows.Scan(&m.UserID, &m.Name, &m.JobType, &m.OpenTasks, &m.Overdue, &m.Projects); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

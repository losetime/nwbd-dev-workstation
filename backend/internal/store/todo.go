package store

import (
	"context"
	"path"
	"strings"
	"time"
)

// SystemTodo 是系统生成的待办（kind 表示具体事项，待办页统一归到「通知」）。
type SystemTodo struct {
	ID          string
	UserID      string
	ProjectID   string
	ProjectName string
	TaskID      string
	Kind        string
	Title       string
	Status      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// DeptManagerIDs 返回研发部在职部门经理的 ID。
func (s *Store) DeptManagerIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM app_user
		WHERE dept = '研发部' AND job_type = '部门经理' AND status = '在职'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 2)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CreateTaskTemplateTodo 给任务负责人生成「下载任务模板」待办；同项目同类型只留一条。
func (s *Store) CreateTaskTemplateTodo(ctx context.Context, userID, projectID, taskID, title string) error {
	if userID == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO todo (id, user_id, project_id, task_id, kind, title)
		VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), 'task_template', $5)
		ON CONFLICT (user_id, kind, project_id) DO NOTHING`,
		NewID(), userID, projectID, taskID, truncateText(title, 255))
	return err
}

// CreateTaskTemplateReminder 在任务下发时提醒负责人先下载模板：站内通知 + 待办。
func (s *Store) CreateTaskTemplateReminder(
	ctx context.Context, userID, projectID, taskID, taskName, templatePath string,
) error {
	if userID == "" || strings.TrimSpace(templatePath) == "" {
		return nil
	}
	name := path.Base(templatePath)
	if _, err := s.CreateNotification(ctx, userID, "task_template",
		"任务已下发，请先下载模板："+name,
		"「"+taskName+"」需要按模板执行，请在任务详情里下载《"+name+"》。",
		"/tasks/"+taskID, "task_template:"+taskID); err != nil {
		return err
	}
	return s.CreateTaskTemplateTodo(ctx, userID, projectID, taskID,
		"下载模板："+name+"（"+taskName+"）")
}

// CreatePlanTodos 给研发部经理生成「为项目创建项目策划任务」的待办。
// 同一项目重复调用不会重复插入。
func (s *Store) CreatePlanTodos(ctx context.Context, projectID, projectName string) (int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM app_user
		WHERE dept = '研发部' AND job_type = '部门经理' AND status = '在职'`)
	if err != nil {
		return 0, err
	}
	userIDs := make([]string, 0, 4)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		userIDs = append(userIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	title := "为「" + projectName + "」创建项目策划任务"
	created := 0
	for _, userID := range userIDs {
		tag, err := s.pool.Exec(ctx, `
			INSERT INTO todo (id, user_id, project_id, kind, title)
			VALUES ($1, $2, $3, 'project_plan', $4)
			ON CONFLICT (user_id, kind, project_id) DO NOTHING`,
			NewID(), userID, projectID, title)
		if err != nil {
			return created, err
		}
		created += int(tag.RowsAffected())
	}
	return created, nil
}

// ListSystemTodos 我未处理的系统待办。
func (s *Store) ListSystemTodos(ctx context.Context, userID string) ([]SystemTodo, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.user_id, COALESCE(t.project_id, ''), COALESCE(p.name, ''),
			COALESCE(t.task_id, ''), t.kind, t.title, t.status, t.created_at, t.updated_at
		FROM todo t LEFT JOIN project p ON p.id = t.project_id
		WHERE t.user_id = $1 AND t.status = '待处理' AND p.deleted_at IS NULL
		ORDER BY t.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SystemTodo, 0, 8)
	for rows.Next() {
		var item SystemTodo
		if err := rows.Scan(&item.ID, &item.UserID, &item.ProjectID, &item.ProjectName,
			&item.TaskID, &item.Kind, &item.Title, &item.Status, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// MarkTodoDone 手动把待办标记为已完成（只能处理自己的）。
func (s *Store) MarkTodoDone(ctx context.Context, id, userID string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE todo SET status = '已完成', done_at = now(), updated_at = now()
		WHERE id = $1 AND user_id = $2 AND status = '待处理'`, id, userID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// CompletePlanTodos 项目下已创建「项目策划」任务时，把该项目相关的待办自动完成。
func (s *Store) CompletePlanTodos(ctx context.Context, projectID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE todo SET status = '已完成', done_at = now(), updated_at = now()
		WHERE project_id = $1 AND kind = 'project_plan' AND status = '待处理'`, projectID)
	return err
}

// CreateArtifactUploadedTodo 产出上传成功后给负责人留一条「产出已上传」待办。
// 同一项目复用同一条，标题刷新为最近一次上传。
func (s *Store) CreateArtifactUploadedTodo(ctx context.Context, userID, projectID, taskID, title string) error {
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO todo (id, user_id, project_id, task_id, kind, title)
		VALUES ($1, $2, $3, NULLIF($4, ''), 'artifact_uploaded', $5)
		ON CONFLICT (user_id, kind, project_id) DO UPDATE SET
			task_id = EXCLUDED.task_id, title = EXCLUDED.title,
			status = '待处理', done_at = NULL, updated_at = now()`,
		NewID(), userID, projectID, taskID, truncateText(title, 255))
	return err
}

// UpsertSystemTodo 写入或刷新一条系统待办；同一用户、类型、项目只保留一条。
func (s *Store) UpsertSystemTodo(ctx context.Context, userID, projectID, kind, title string) error {
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO todo (id, user_id, project_id, kind, title)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5)
		ON CONFLICT (user_id, kind, project_id) DO UPDATE SET
			title = EXCLUDED.title, status = '待处理', done_at = NULL, updated_at = now()`,
		NewID(), userID, projectID, kind, truncateText(title, 255))
	return err
}

// CompleteSystemTodos 完成项目下某类系统待办。
func (s *Store) CompleteSystemTodos(ctx context.Context, projectID, kind string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE todo SET status = '已完成', done_at = now(), updated_at = now()
		WHERE project_id = $1 AND kind = $2 AND status = '待处理'`, projectID, kind)
	return err
}

// ListSystemTodosByKind 取某人某类未处理的系统待办。
func (s *Store) ListSystemTodosByKind(ctx context.Context, userID, kind string) ([]SystemTodo, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.user_id, COALESCE(t.project_id, ''), COALESCE(p.name, ''),
			COALESCE(t.task_id, ''), t.kind, t.title, t.status, t.created_at, t.updated_at
		FROM todo t LEFT JOIN project p ON p.id = t.project_id
		WHERE t.user_id = $1 AND t.kind = $2 AND t.status = '待处理' AND p.deleted_at IS NULL
		ORDER BY t.created_at DESC`, userID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SystemTodo, 0, 8)
	for rows.Next() {
		var item SystemTodo
		if err := rows.Scan(&item.ID, &item.UserID, &item.ProjectID, &item.ProjectName,
			&item.TaskID, &item.Kind, &item.Title, &item.Status, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

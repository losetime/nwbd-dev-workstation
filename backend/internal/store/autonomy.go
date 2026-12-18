package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// AutonomySetting 是全局或项目级自治设置。
type AutonomySetting struct {
	Scope     string
	Enabled   bool
	Actions   map[string]bool
	Note      string
	UpdatedBy string
	UpdatedAt time.Time
}

// AutonomyProject 是项目开关视图。
type AutonomyProject struct {
	ID        string
	Name      string
	Code      string
	Status    string
	Enabled   bool
	UpdatedAt *time.Time
}

// AutonomyAction 是一次自动动作的审计记录。
type AutonomyAction struct {
	ID           string
	ProjectID    string
	ProjectName  string
	Action       string
	TargetType   string
	TargetID     string
	Level        string
	Status       string
	Summary      string
	Before       []byte
	After        []byte
	Reversible   bool
	CreatedAt    time.Time
	RolledBackAt *time.Time
	RolledBackBy string
	RollbackNote string
}

// AutonomyActionInput 写入一条自动动作。
type AutonomyActionInput struct {
	ProjectID  string
	Action     string
	TargetType string
	TargetID   string
	Level      string
	Summary    string
	Before     []byte
	After      []byte
	Reversible bool
}

// GetGlobalAutonomy 读取全局自治设置；全局行缺失时按停用处理。
func (s *Store) GetGlobalAutonomy(ctx context.Context) (*AutonomySetting, error) {
	var setting AutonomySetting
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT scope, enabled, actions, note, COALESCE(updated_by, ''), updated_at
		FROM autonomy_setting WHERE scope = 'global'`).
		Scan(&setting.Scope, &setting.Enabled, &raw, &setting.Note, &setting.UpdatedBy, &setting.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return &AutonomySetting{Scope: "global", Actions: map[string]bool{}}, nil
	}
	if err != nil {
		return nil, err
	}
	setting.Actions = map[string]bool{}
	_ = json.Unmarshal(raw, &setting.Actions)
	return &setting, nil
}

// SaveGlobalAutonomy 保存全局开关与动作开关。
func (s *Store) SaveGlobalAutonomy(ctx context.Context, enabled bool, actions map[string]bool, userID string) error {
	raw, err := json.Marshal(actions)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO autonomy_setting (scope, enabled, actions, updated_by, updated_at)
		VALUES ('global', $1, $2::jsonb, NULLIF($3, ''), now())
		ON CONFLICT (scope) DO UPDATE SET
			enabled = EXCLUDED.enabled, actions = EXCLUDED.actions,
			updated_by = EXCLUDED.updated_by, updated_at = now()`,
		enabled, string(raw), userID)
	return err
}

// ListAutonomyProjects 在办项目及项目开关。
func (s *Store) ListAutonomyProjects(ctx context.Context) ([]AutonomyProject, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, p.name, p.code, p.status, COALESCE(s.enabled, false), s.updated_at
		FROM project p
		LEFT JOIN autonomy_setting s ON s.scope = p.id
		WHERE p.deleted_at IS NULL AND p.status IN ('进行中', '暂停')
		ORDER BY p.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AutonomyProject, 0, 16)
	for rows.Next() {
		var p AutonomyProject
		if err := rows.Scan(&p.ID, &p.Name, &p.Code, &p.Status, &p.Enabled, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetProjectAutonomy 开关单个项目的自治。
func (s *Store) SetProjectAutonomy(ctx context.Context, projectID string, enabled bool, userID string) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM project WHERE id = $1 AND deleted_at IS NULL)`, projectID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return pgx.ErrNoRows
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO autonomy_setting (scope, enabled, actions, updated_by, updated_at)
		VALUES ($1, $2, '{}'::jsonb, NULLIF($3, ''), now())
		ON CONFLICT (scope) DO UPDATE SET
			enabled = EXCLUDED.enabled, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		projectID, enabled, userID)
	return err
}

// EnabledAutonomyProjectIDs 返回已开启自治且仍在办的项目（全局开关由调用方判断）。
func (s *Store) EnabledAutonomyProjectIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.id
		FROM project p JOIN autonomy_setting s ON s.scope = p.id
		WHERE s.enabled AND p.deleted_at IS NULL AND p.status = '进行中'
		ORDER BY p.updated_at DESC
		LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 16)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// RecordAutonomyAction 记录自动动作；同一动作 + 目标的活跃记录已存在时不重复插入。
func (s *Store) RecordAutonomyAction(ctx context.Context, in AutonomyActionInput) (string, bool, error) {
	if in.Level == "" {
		in.Level = "L1"
	}
	before, after := in.Before, in.After
	if len(before) == 0 {
		before = []byte("{}")
	}
	if len(after) == 0 {
		after = []byte("{}")
	}
	id := NewID()
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO autonomy_action (id, project_id, action, target_type, target_id, level,
			summary, before, after, reversible)
		VALUES ($1, NULLIF($2, ''), $3, $4, $5, $6, $7, $8::jsonb, $9::jsonb, $10)
		ON CONFLICT (action, target_id) WHERE status = '已执行' DO NOTHING`,
		id, in.ProjectID, in.Action, in.TargetType, in.TargetID, in.Level,
		truncateText(in.Summary, 255), string(before), string(after), in.Reversible)
	if err != nil {
		return "", false, err
	}
	if tag.RowsAffected() == 0 {
		return "", false, nil
	}
	return id, true, nil
}

// ListAutonomyActions 最近的自动动作。
func (s *Store) ListAutonomyActions(ctx context.Context, limit int) ([]AutonomyAction, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, COALESCE(a.project_id, ''), COALESCE(p.name, ''), a.action, a.target_type, a.target_id,
			a.level, a.status, a.summary, a.before, a.after, a.reversible, a.created_at,
			a.rolled_back_at, COALESCE(a.rolled_back_by, ''), a.rollback_note
		FROM autonomy_action a LEFT JOIN project p ON p.id = a.project_id
		WHERE (a.project_id IS NULL OR p.deleted_at IS NULL)
		ORDER BY a.created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AutonomyAction, 0, limit)
	for rows.Next() {
		var a AutonomyAction
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.ProjectName, &a.Action, &a.TargetType, &a.TargetID,
			&a.Level, &a.Status, &a.Summary, &a.Before, &a.After, &a.Reversible, &a.CreatedAt,
			&a.RolledBackAt, &a.RolledBackBy, &a.RollbackNote); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAutonomyAction 读取单条自动动作。
func (s *Store) GetAutonomyAction(ctx context.Context, id string) (*AutonomyAction, error) {
	var a AutonomyAction
	err := s.pool.QueryRow(ctx, `
		SELECT a.id, COALESCE(a.project_id, ''), COALESCE(p.name, ''), a.action, a.target_type, a.target_id,
			a.level, a.status, a.summary, a.before, a.after, a.reversible, a.created_at,
			a.rolled_back_at, COALESCE(a.rolled_back_by, ''), a.rollback_note
		FROM autonomy_action a LEFT JOIN project p ON p.id = a.project_id
		WHERE a.id = $1 AND (a.project_id IS NULL OR p.deleted_at IS NULL)`, id).
		Scan(&a.ID, &a.ProjectID, &a.ProjectName, &a.Action, &a.TargetType, &a.TargetID,
			&a.Level, &a.Status, &a.Summary, &a.Before, &a.After, &a.Reversible, &a.CreatedAt,
			&a.RolledBackAt, &a.RolledBackBy, &a.RollbackNote)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// MarkAutonomyRolledBack 标记自动动作已回滚。
func (s *Store) MarkAutonomyRolledBack(ctx context.Context, id, status, userID, note string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE autonomy_action SET status = $2, rolled_back_at = now(),
			rolled_back_by = NULLIF($3, ''), rollback_note = $4
		WHERE id = $1 AND status = '已执行'`,
		id, status, userID, truncateText(note, 255))
	return err
}

// OverdueTask 是例外看板与逾期动作用的轻量任务。
type OverdueTask struct {
	ID            string
	ProjectID     string
	ProjectName   string
	Name          string
	Stage         string
	OwnerID       string
	OwnerName     string
	Status        string
	PlanDue       time.Time
	ReviewStatus  string
	ExecutorError string
}

// ListOverdueTasks 逾期未完成任务；projectID 为空时查全部项目。
func (s *Store) ListOverdueTasks(ctx context.Context, projectID string, limit int) ([]OverdueTask, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, t.stage, COALESCE(t.owner_id, ''), COALESCE(u.name, ''),
			t.status, t.plan_due, COALESCE(t.review_status, ''), COALESCE(t.executor_error, '')
		FROM task t
		JOIN project p ON p.id = t.project_id
		LEFT JOIN app_user u ON u.id = t.owner_id
		WHERE t.status IN ('未开始', '进行中', '已延期')
		  AND t.plan_due IS NOT NULL AND t.plan_due < CURRENT_DATE
		  AND p.deleted_at IS NULL
		  AND ($1 = '' OR t.project_id = $1)
		ORDER BY t.plan_due, t.name
		LIMIT $2`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]OverdueTask, 0, limit)
	for rows.Next() {
		var t OverdueTask
		if err := rows.Scan(&t.ID, &t.ProjectID, &t.ProjectName, &t.Name, &t.Stage,
			&t.OwnerID, &t.OwnerName, &t.Status, &t.PlanDue, &t.ReviewStatus, &t.ExecutorError); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ProjectAutonomyEnabled 项目是否开启自治（不看全局开关）。
func (s *Store) ProjectAutonomyEnabled(ctx context.Context, projectID string) (bool, error) {
	var enabled bool
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE((SELECT enabled FROM autonomy_setting WHERE scope = $1), false)`,
		projectID).Scan(&enabled)
	return enabled, err
}

// AssignableMember 是派单候选：项目成员 + 当前负载。
type AssignableMember struct {
	UserID      string
	Name        string
	JobType     string
	ProjectRole string
	OpenTasks   int
}

// ListAssignableMembers 项目内在职成员及未完成任务数。
func (s *Store) ListAssignableMembers(ctx context.Context, projectID string) ([]AssignableMember, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.user_id, u.name, u.job_type, m.project_role,
			(SELECT count(*) FROM task t
			 WHERE t.owner_id = m.user_id AND t.status IN ('未开始', '进行中', '已延期'))
		FROM project_member m JOIN app_user u ON u.id = m.user_id
		WHERE m.project_id = $1 AND m.status = '参与中' AND u.status = '在职'
		ORDER BY m.project_role, m.user_id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AssignableMember, 0, 12)
	for rows.Next() {
		var m AssignableMember
		if err := rows.Scan(&m.UserID, &m.Name, &m.JobType, &m.ProjectRole, &m.OpenTasks); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ReassignTaskOwner 改负责人（回滚自动派单用）。
func (s *Store) ReassignTaskOwner(ctx context.Context, taskID, ownerID, jobType string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE task SET owner_id = $2, job_type = $3, updated_at = now()
		WHERE id = $1`, taskID, ownerID, jobType)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// DeleteOpenSubtasks 删除未完成的子任务，返回删除数与保留数（已完成）。
func (s *Store) DeleteOpenSubtasks(ctx context.Context, taskID string, ids []string) (int, int, error) {
	if len(ids) == 0 {
		return 0, 0, nil
	}
	var total int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM task_subtask WHERE task_id = $1 AND id = ANY($2)`,
		taskID, ids).Scan(&total); err != nil {
		return 0, 0, err
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM task_subtask WHERE task_id = $1 AND id = ANY($2) AND done = false`,
		taskID, ids)
	if err != nil {
		return 0, 0, err
	}
	deleted := int(tag.RowsAffected())
	return deleted, total - deleted, nil
}

// ResetAgentTaskForRetry 清除执行认领与错误，让 runner 重新认领。
func (s *Store) ResetAgentTaskForRetry(ctx context.Context, taskID string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE task SET executor_claimed_at = NULL, executor_error = '',
			agent_state = CASE WHEN agent_state = '执行失败' THEN '待执行' ELSE agent_state END,
			updated_at = now()
		WHERE id = $1
		  AND status IN ('未开始', '进行中', '已延期')
		  AND executor_actor_id IS NOT NULL
		  AND COALESCE(review_status, '') = ''`, taskID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// HasAutonomyAction 某动作是否已对目标记录过（含已回滚），避免回滚后被下一轮扫描重新执行。
func (s *Store) HasAutonomyAction(ctx context.Context, action, targetID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM autonomy_action WHERE action = $1 AND target_id = $2)`,
		action, targetID).Scan(&exists)
	return exists, err
}

// HasRecentAutonomyAction 项目在某时间点之后是否执行过某动作（含已回滚）。
// 用于周报这类按周期生成的动作：本周回滚后不再自动重建。
func (s *Store) HasRecentAutonomyAction(ctx context.Context, projectID, action string, since time.Time) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM autonomy_action
			WHERE project_id = $1 AND action = $2 AND created_at >= $3
		)`, projectID, action, since).Scan(&exists)
	return exists, err
}

// MarkTaskDelayed 将开放任务置为已延期（已有其它状态时不覆盖）。
func (s *Store) MarkTaskDelayed(ctx context.Context, taskID string) (bool, string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM task WHERE id = $1 FOR UPDATE`, taskID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, "", nil
		}
		return false, "", err
	}
	if status != "未开始" && status != "进行中" {
		return false, status, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task SET status = '已延期', updated_at = now() WHERE id = $1`, taskID); err != nil {
		return false, status, err
	}
	if err := s.enqueueOATaskStatusTx(ctx, tx, taskID); err != nil {
		return false, status, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, status, err
	}
	return true, status, nil
}

// RestoreTaskStatusFromDelay 回滚逾期动作：仅当任务仍是已延期时恢复原状态。
func (s *Store) RestoreTaskStatusFromDelay(ctx context.Context, taskID, status string) (bool, error) {
	if status != "未开始" && status != "进行中" {
		return false, errors.New("原状态不可恢复")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE task SET status = $2, updated_at = now()
		WHERE id = $1 AND status = '已延期'`, taskID, status)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		if err := s.enqueueOATaskStatusTx(ctx, tx, taskID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// CancelAutoTask 回滚自动创建的任务：未开始且未被认领时取消。
func (s *Store) CancelAutoTask(ctx context.Context, taskID string) (bool, string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var status string
	var claimed *time.Time
	if err := tx.QueryRow(ctx, `
		SELECT status, executor_claimed_at FROM task WHERE id = $1 FOR UPDATE`, taskID).Scan(&status, &claimed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, "", nil
		}
		return false, "", err
	}
	if status != "未开始" || claimed != nil {
		return false, status, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task SET status = '已废弃', updated_at = now() WHERE id = $1`, taskID); err != nil {
		return false, status, err
	}
	if err := s.enqueueOATaskStatusTx(ctx, tx, taskID); err != nil {
		return false, status, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, status, err
	}
	return true, status, nil
}

// ExceptionRow 例外看板的一条记录。
type ExceptionRow struct {
	ID          string
	ProjectID   string
	ProjectName string
	Kind        string
	Action      string
	Title       string
	Detail      string
	Level       string
	OwnerID     string
	OccurredAt  time.Time
	TargetType  string
	TargetID    string
}

// ListGateRejections 最近驳回的项目阶段门禁（每项目每阶段取最新一条）。
func (s *Store) ListGateRejections(ctx context.Context, limit int) ([]ExceptionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT g.id, g.project_id, p.name, g.stage_key, g.result, g.updated_at
		FROM gate g JOIN project p ON p.id = g.project_id
		WHERE g.status = '驳回' AND p.deleted_at IS NULL
		ORDER BY g.updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExceptionRow, 0, limit)
	for rows.Next() {
		var id, projectID, projectName, stage string
		var result []byte
		var at time.Time
		if err := rows.Scan(&id, &projectID, &projectName, &stage, &result, &at); err != nil {
			return nil, err
		}
		var detail struct {
			MissingTasks        []string `json:"missing_tasks"`
			WaitingTasks        []string `json:"waiting_tasks"`
			PendingTasks        []string `json:"pending_tasks"`
			PendingReviews      []string `json:"pending_reviews"`
			MissingDeliverables []string `json:"missing_deliverables"`
		}
		_ = json.Unmarshal(result, &detail)
		parts := make([]string, 0, 5)
		if len(detail.MissingTasks) > 0 {
			parts = append(parts, "缺任务："+joinShort(detail.MissingTasks))
		}
		if len(detail.WaitingTasks) > 0 {
			parts = append(parts, "等待前置："+joinShort(detail.WaitingTasks))
		}
		if len(detail.PendingTasks) > 0 {
			parts = append(parts, "未完成："+joinShort(detail.PendingTasks))
		}
		if len(detail.PendingReviews) > 0 {
			parts = append(parts, "待复核："+joinShort(detail.PendingReviews))
		}
		if len(detail.MissingDeliverables) > 0 {
			parts = append(parts, "缺交付物："+joinShort(detail.MissingDeliverables))
		}
		out = append(out, ExceptionRow{
			ID: id, ProjectID: projectID, ProjectName: projectName, Kind: "gate",
			Title: "阶段「" + stage + "」门禁驳回", Detail: joinShort(parts),
			OccurredAt: at, TargetType: "project", TargetID: projectID,
		})
	}
	return out, rows.Err()
}

// ListReviewEscalations 复核两次不过或高风险待确认的任务。
func (s *Store) ListReviewEscalations(ctx context.Context, limit int) ([]ExceptionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, t.stage, COALESCE(t.owner_id, ''),
			COALESCE(t.executor_feedback, ''), t.review_rounds, t.updated_at
		FROM task t JOIN project p ON p.id = t.project_id
		WHERE t.review_status = '待确认' AND p.deleted_at IS NULL
		ORDER BY t.updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExceptionRow, 0, limit)
	for rows.Next() {
		var id, projectID, projectName, name, stage, ownerID, feedback string
		var rounds int
		var at time.Time
		if err := rows.Scan(&id, &projectID, &projectName, &name, &stage, &ownerID, &feedback, &rounds, &at); err != nil {
			return nil, err
		}
		out = append(out, ExceptionRow{
			ID: id, ProjectID: projectID, ProjectName: projectName, Kind: "review",
			Title:  name + "（第 " + itoa(rounds) + " 轮复核待确认）",
			Detail: truncateText(feedback, 180), OwnerID: ownerID, OccurredAt: at,
			TargetType: "task", TargetID: id,
		})
	}
	return out, rows.Err()
}

// ListExecutionFailures 平台执行失败的任务（保留最近错误）。
func (s *Store) ListExecutionFailures(ctx context.Context, limit int) ([]ExceptionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, COALESCE(t.owner_id, ''), t.executor_error, t.updated_at
		FROM task t JOIN project p ON p.id = t.project_id
		WHERE t.executor_error <> '' AND t.status IN ('未开始', '进行中', '已延期')
		  AND p.deleted_at IS NULL
		ORDER BY t.updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExceptionRow, 0, limit)
	for rows.Next() {
		var id, projectID, projectName, name, ownerID, errText string
		var at time.Time
		if err := rows.Scan(&id, &projectID, &projectName, &name, &ownerID, &errText, &at); err != nil {
			return nil, err
		}
		out = append(out, ExceptionRow{
			ID: id, ProjectID: projectID, ProjectName: projectName, Kind: "execution",
			Title: name, Detail: truncateText(errText, 180), OwnerID: ownerID, OccurredAt: at,
			TargetType: "task", TargetID: id,
		})
	}
	return out, rows.Err()
}

// ListArchivePending 复核通过但文件管理归档失败/待审批的任务。
func (s *Store) ListArchivePending(ctx context.Context, limit int) ([]ExceptionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, COALESCE(t.owner_id, ''), t.archive_status,
			COALESCE(t.archive_error, ''), t.updated_at
		FROM task t JOIN project p ON p.id = t.project_id
		WHERE t.archive_status IN ('待归档', '待审批') AND p.deleted_at IS NULL
		ORDER BY t.updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExceptionRow, 0, limit)
	for rows.Next() {
		var id, projectID, projectName, name, ownerID, status, errText string
		var at time.Time
		if err := rows.Scan(&id, &projectID, &projectName, &name, &ownerID, &status, &errText, &at); err != nil {
			return nil, err
		}
		out = append(out, ExceptionRow{
			ID: id, ProjectID: projectID, ProjectName: projectName, Kind: "archive",
			Title: name + "（" + status + "）", Detail: truncateText(errText, 200),
			OwnerID: ownerID, OccurredAt: at, TargetType: "task", TargetID: id,
		})
	}
	return out, rows.Err()
}
func (s *Store) ListPendingDecisions(ctx context.Context, limit int) ([]ExceptionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT d.id, COALESCE(d.project_id, ''), COALESCE(p.name, ''), d.title,
			COALESCE(d.reason, ''), d.risk_level, d.proposed_at,
			d.action, COALESCE(d.payload, '{}'::jsonb)
		FROM decision d LEFT JOIN project p ON p.id = d.project_id
		WHERE d.status = '提议' AND (d.project_id IS NULL OR p.deleted_at IS NULL)
		ORDER BY d.proposed_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExceptionRow, 0, limit)
	for rows.Next() {
		var id, projectID, projectName, title, reason, level string
		var at time.Time
		var action string
		var payload []byte
		if err := rows.Scan(&id, &projectID, &projectName, &title, &reason, &level, &at,
			&action, &payload); err != nil {
			return nil, err
		}
		// 跨阶段下发提议里的人是创建时的快照：按当前执行配置与人员重新解析，
		// 避免待办里显示已经调走的旧负责人（与提议展示、实际下发同一套规则）。
		if projectID != "" && (action == "task.cross_stage_issue" || action == "task.early_start") {
			if live, _, err := s.CurrentProposalOwner(ctx, projectID, payload); err == nil && live != "" {
				reason = live
			}
		}
		out = append(out, ExceptionRow{
			ID: id, ProjectID: projectID, ProjectName: projectName, Kind: "decision",
			Action: action, Title: title, Detail: truncateText(reason, 180), Level: level, OccurredAt: at,
			TargetType: "decision", TargetID: id,
		})
	}
	return out, rows.Err()
}

func joinShort(items []string) string {
	if len(items) == 0 {
		return ""
	}
	shown := items
	suffix := ""
	if len(shown) > 3 {
		shown = shown[:3]
		suffix = " 等 " + itoa(len(items)) + " 项"
	}
	return truncateText(strings.Join(shown, "、"), 180) + suffix
}

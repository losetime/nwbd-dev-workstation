package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// TaskSkill 是任务绑定的技能（多个）。
type TaskSkill struct {
	Name    string `json:"name"`
	Version *int   `json:"version"`
	// Source: type = 任务类型带的（锁定，不可删）；manual = 任务里自己加的
	Source string `json:"source,omitempty"`
}

// BoardTask 是「我的任务」看板的一条任务。
type BoardTask struct {
	ID            string
	ProjectID     string
	ProjectName   string
	Stage         string
	Name          string
	Description   string
	Priority      string
	Tags          []string
	Links         []TaskLink
	OwnerID       string
	OwnerName     string
	JobType       string
	PlanStart     *time.Time
	PlanDue       *time.Time
	ActualDone    *time.Time
	Status        string
	EstimateHours float64
	ActualHours   float64
	ResultSummary string
	Artifacts     []string
	ResultAgent   string
	FinishedAt    *time.Time
	SkillName     string
	SkillVersion  *int
	Skills        []TaskSkill
	AttemptCount  int
	LastEventAt   *time.Time
	UpdatedAt     time.Time
	CreatedAt     time.Time
	CreatedBy     string
	CreatorName   string
	TaskType      string
	TaskTypeCode  string
	ArchiveFolder string
	ArchiveTarget string
	// 下发时从任务类型快照的推荐执行环境（空 = 不限制）
	RecommendedPlatform string
	RecommendedModel    string
	ApprovalInstanceID  string
	ApprovalStatus      string
	ApprovalNodeName    string
	RestartRequestedAt  *time.Time
	// 复核闭环
	ReviewStatus     string
	ReviewRounds     int
	ReviewerActorID  string
	ExecutorFeedback string
	ExecutorSummary  string
	ArchiveStatus    string
	ArchiveError     string
	AgentState       string
	InputRequestID   string
	ExecutorActorID  string
	ExecutorError    string
	ExecutionMode    string
	ChatSessionID    string
	// SubtaskTotal / SubtaskDone 子任务进度（0/0 表示没有子任务）
	SubtaskTotal int
	SubtaskDone  int
	// InputRequirements 是技能输入清单快照（JSON 数组）。
	InputRequirements []byte
	// VoidReason 废弃原因（状态为「已废弃」时展示）
	VoidReason string
	// Source 任务来源：manual = 人工下发，auto = 流程自动生成
	Source string
}

// TaskLink 是任务上的外部链接。
type TaskLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

const boardTaskColumns = `t.id, t.project_id, p.name, COALESCE(t.stage, ''), t.name,
	COALESCE(t.description, ''), t.priority, t.tags, t.links,
	t.owner_id, u.name, COALESCE(t.job_type, ''), t.plan_start, t.plan_due, t.actual_done,
	t.status, t.estimate_hours, t.actual_hours,
	COALESCE(t.result_summary, ''), t.result_artifacts, COALESCE(t.result_agent, ''), t.finished_at,
	COALESCE(t.skill_name, ''), t.skill_version, t.attempt_count,
	(SELECT max(e.created_at) FROM task_event e WHERE e.task_id = t.id),
	t.updated_at, t.created_at, COALESCE(t.created_by, ''), COALESCE(cu.name, ''),
	COALESCE(t.task_type, '普通任务'), COALESCE(t.task_type_code, ''), COALESCE(t.archive_folder, ''),
	COALESCE(t.archive_target, 'project'),
	COALESCE(t.recommended_platform, ''), COALESCE(t.recommended_model, ''),
	COALESCE(t.approval_instance_id, ''), COALESCE(t.approval_status, ''),
	COALESCE(t.approval_node_name, ''), t.restart_requested_at,
	COALESCE(t.review_status, ''), t.review_rounds, COALESCE(t.reviewer_actor_id, ''),
	COALESCE(t.executor_feedback, ''), COALESCE(t.executor_summary, ''),
	COALESCE(t.archive_status, ''), COALESCE(t.archive_error, ''),
	COALESCE(t.agent_state, ''), COALESCE(t.input_request_id, ''),
	COALESCE(t.executor_actor_id, ''),
	COALESCE(t.executor_error, ''),
	COALESCE(t.execution_mode, 'agent'),
	COALESCE(t.chat_session_id, ''),
	COALESCE(t.input_requirements, '[]'::jsonb),
	(SELECT count(*) FROM task_subtask s WHERE s.task_id = t.id),
	(SELECT count(*) FROM task_subtask s WHERE s.task_id = t.id AND s.done),
	COALESCE(t.void_reason, ''),
	COALESCE(t.source, 'auto')`

func scanBoardTask(row pgx.Row) (BoardTask, error) {
	var t BoardTask
	var links []byte
	err := row.Scan(&t.ID, &t.ProjectID, &t.ProjectName, &t.Stage, &t.Name,
		&t.Description, &t.Priority, &t.Tags, &links,
		&t.OwnerID, &t.OwnerName, &t.JobType, &t.PlanStart, &t.PlanDue, &t.ActualDone,
		&t.Status, &t.EstimateHours, &t.ActualHours,
		&t.ResultSummary, &t.Artifacts, &t.ResultAgent, &t.FinishedAt,
		&t.SkillName, &t.SkillVersion, &t.AttemptCount, &t.LastEventAt, &t.UpdatedAt, &t.CreatedAt,
		&t.CreatedBy, &t.CreatorName, &t.TaskType, &t.TaskTypeCode, &t.ArchiveFolder, &t.ArchiveTarget,
		&t.RecommendedPlatform, &t.RecommendedModel,
		&t.ApprovalInstanceID, &t.ApprovalStatus,
		&t.ApprovalNodeName, &t.RestartRequestedAt,
		&t.ReviewStatus, &t.ReviewRounds, &t.ReviewerActorID, &t.ExecutorFeedback, &t.ExecutorSummary,
		&t.ArchiveStatus, &t.ArchiveError,
		&t.AgentState, &t.InputRequestID,
		&t.ExecutorActorID,
		&t.ExecutorError,
		&t.ExecutionMode,
		&t.ChatSessionID,
		&t.InputRequirements,
		&t.SubtaskTotal, &t.SubtaskDone,
		&t.VoidReason, &t.Source)
	if err != nil {
		return t, err
	}
	if len(links) > 0 {
		_ = json.Unmarshal(links, &t.Links)
	}
	return t, nil
}

// BoardFilter 我的任务筛选。
type BoardFilter struct {
	OwnerID string
	Status  string
	Keyword string
	// All 为 true 时不按负责人过滤（部门经理看全部）
	All bool
	// ProjectIDs 非空时只看这些项目下的任务
	ProjectIDs []string
}

// TaskStats 看板统计。
type TaskStats struct {
	Total    int            `json:"total"`
	ByStatus map[string]int `json:"by_status"`
	Overdue  int            `json:"overdue"`
}

// ListBoardTasks 返回任务列表与统计。
func (s *Store) ListBoardTasks(ctx context.Context, f BoardFilter) ([]BoardTask, TaskStats, error) {
	where := "WHERE p.deleted_at IS NULL"
	args := []any{}

	if len(f.ProjectIDs) > 0 {
		args = append(args, f.ProjectIDs)
		where += " AND t.project_id = ANY($" + itoa(len(args)) + "::text[])"
	} else if !f.All {
		args = append(args, f.OwnerID)
		where += " AND t.owner_id = $" + itoa(len(args))
	}
	if f.Status != "" {
		args = append(args, f.Status)
		where += " AND t.status = $" + itoa(len(args))
	}
	if f.Keyword != "" {
		args = append(args, "%"+f.Keyword+"%")
		n := itoa(len(args))
		where += " AND (t.name ILIKE $" + n + " OR COALESCE(t.description, '') ILIKE $" + n +
			" OR p.name ILIKE $" + n + " OR array_to_string(t.tags, ' ') ILIKE $" + n + ")"
	}

	sql := `SELECT ` + boardTaskColumns + `
		FROM task t JOIN project p ON p.id = t.project_id JOIN app_user u ON u.id = t.owner_id
		LEFT JOIN app_user cu ON cu.id = t.created_by
		` + where + `
		ORDER BY (t.status IN ('已完成', '已废弃')) , CASE t.status WHEN '已延期' THEN 0 WHEN '进行中' THEN 1 WHEN '未开始' THEN 2 ELSE 3 END,
		         t.plan_due NULLS LAST, t.created_at DESC`

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, TaskStats{}, err
	}
	defer rows.Close()

	items := make([]BoardTask, 0, 32)
	for rows.Next() {
		t, err := scanBoardTask(rows)
		if err != nil {
			return nil, TaskStats{}, err
		}
		items = append(items, t)
	}
	if err := rows.Err(); err != nil {
		return nil, TaskStats{}, err
	}
	if err := s.loadTaskSkills(ctx, items); err != nil {
		return nil, TaskStats{}, err
	}

	stats := TaskStats{ByStatus: map[string]int{}}
	now := time.Now()
	for i := range items {
		stats.Total++
		stats.ByStatus[items[i].Status]++
		if isOpenStatus(items[i].Status) && items[i].PlanDue != nil && items[i].PlanDue.Before(now) {
			stats.Overdue++
		}
	}
	return items, stats, nil
}

func isOpenStatus(status string) bool {
	return status == "未开始" || status == "进行中" || status == "已延期"
}

// OpenTaskNames 某人在某项目下未完成的任务名（用于阻止退出项目）。
func (s *Store) OpenTaskNames(ctx context.Context, projectID, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT name FROM task
		WHERE project_id = $1 AND owner_id = $2 AND status IN ('未开始', '进行中', '已延期')
		ORDER BY plan_due NULLS LAST, name`, projectID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 4)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// loadTaskSkills 批量填充任务绑定技能（一个任务可绑多个）。
func (s *Store) loadTaskSkills(ctx context.Context, items []BoardTask) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
		items[i].Skills = []TaskSkill{}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT task_id, skill_name, skill_version, source FROM task_skill
		WHERE task_id = ANY($1)
		ORDER BY sort_order, created_at`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()

	byTask := map[string][]TaskSkill{}
	for rows.Next() {
		var taskID, name, source string
		var version *int
		if err := rows.Scan(&taskID, &name, &version, &source); err != nil {
			return err
		}
		if source == "" {
			source = "manual"
		}
		byTask[taskID] = append(byTask[taskID], TaskSkill{Name: name, Version: version, Source: source})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range items {
		if list, ok := byTask[items[i].ID]; ok {
			items[i].Skills = list
		}
	}
	return nil
}

// SetTaskApproval 更新任务关联审批的状态与错误信息。
func (s *Store) SetTaskApproval(ctx context.Context, id, status, lastErr string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET
			approval_status = NULLIF($2, ''),
			approval_error = NULLIF($3, ''),
			archive_status = CASE
				WHEN $2 = '已通过' AND archive_status = '待审批' THEN '待归档'
				ELSE archive_status
			END,
			archive_error = CASE
				WHEN $2 = '已通过' AND archive_status = '待审批' THEN ''
				ELSE archive_error
			END,
			updated_at = now()
		WHERE id = $1`, id, status, lastErr)
	return err
}

// SetTaskApprovalInstance 写入审批实例并置为审批中（流程管家发起 04 后调用）。
func (s *Store) SetTaskApprovalInstance(ctx context.Context, id, instanceID, status string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET approval_instance_id = NULLIF($2, ''), approval_status = NULLIF($3, ''),
			approval_error = '', updated_at = now()
		WHERE id = $1`, id, instanceID, status)
	return err
}

// PendingApprovalTask 是还在钉钉审批中的任务。
type PendingApprovalTask struct {
	ID                 string
	ProjectID          string
	Name               string
	OwnerID            string
	Stage              string
	TaskTypeCode       string
	Status             string
	ApprovalInstanceID string
	ApprovalStatus     string
	ApprovalNodeName   string
	AttemptCount       int
}

// ListPendingApprovalTasks 取还在审批中的任务，供 worker 定时同步状态。
func (s *Store) ListPendingApprovalTasks(ctx context.Context, limit int) ([]PendingApprovalTask, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, project_id, name, COALESCE(owner_id, ''), COALESCE(stage, ''),
			COALESCE(task_type_code, ''), status, approval_instance_id,
			COALESCE(approval_status, ''), COALESCE(approval_node_name, ''), attempt_count
		FROM task
		WHERE COALESCE(approval_instance_id, '') <> ''
		  AND COALESCE(approval_status, '') = '审批中'
		  AND status <> '已废弃'
		  AND project_id IN (SELECT id FROM project WHERE deleted_at IS NULL)
		ORDER BY updated_at
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PendingApprovalTask, 0, limit)
	for rows.Next() {
		var t PendingApprovalTask
		if err := rows.Scan(&t.ID, &t.ProjectID, &t.Name, &t.OwnerID, &t.Stage,
			&t.TaskTypeCode, &t.Status, &t.ApprovalInstanceID,
			&t.ApprovalStatus, &t.ApprovalNodeName, &t.AttemptCount); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TaskByApprovalInstance 按审批实例找任务（Stream 事件回写用）。
func (s *Store) TaskByApprovalInstance(ctx context.Context, instanceID string) (*BoardTask, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT id FROM task WHERE approval_instance_id = $1`, instanceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetBoardTask(ctx, id)
}

// GetBoardTask 取单条任务（含项目/负责人信息）。
func (s *Store) GetBoardTask(ctx context.Context, id string) (*BoardTask, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+boardTaskColumns+`
		FROM task t JOIN project p ON p.id = t.project_id JOIN app_user u ON u.id = t.owner_id
		LEFT JOIN app_user cu ON cu.id = t.created_by
		WHERE t.id = $1 AND p.deleted_at IS NULL`, id)
	t, err := scanBoardTask(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.Skills = []TaskSkill{}
	single := []BoardTask{t}
	if err := s.loadTaskSkills(ctx, single); err != nil {
		return nil, err
	}
	t.Skills = single[0].Skills
	return &t, nil
}

// TaskByType 取项目下某个任务类型最近的一条任务。
func (s *Store) TaskByType(ctx context.Context, projectID, taskTypeCode string) (*BoardTask, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		SELECT id FROM task
		WHERE project_id = $1 AND task_type_code = $2
		ORDER BY created_at DESC LIMIT 1`, projectID, taskTypeCode).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetBoardTask(ctx, id)
}

// TaskEvent 是任务时间线上的一条。
type TaskEvent struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Message   string    `json:"message"`
	ActorName string    `json:"actor"`
	Level     string    `json:"level"`
	Attempt   int       `json:"attempt"`
	CreatedAt time.Time `json:"at"`
}

// ListTaskEvents 返回任务时间线（倒序）。
func (s *Store) ListTaskEvents(ctx context.Context, taskID string) ([]TaskEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, type, message, COALESCE(actor_name, ''), level, attempt, created_at
		FROM task_event WHERE task_id = $1 ORDER BY created_at DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TaskEvent, 0, 16)
	for rows.Next() {
		var e TaskEvent
		if err := rows.Scan(&e.ID, &e.Type, &e.Message, &e.ActorName, &e.Level, &e.Attempt, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddTaskEvent 追加一条时间线记录（attempt 为所属执行次数）。
func (s *Store) AddTaskEvent(ctx context.Context, taskID, eventType, message, actorID, actorName, level string, attempt int) error {
	if level == "" {
		level = "info"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO task_event (id, task_id, type, message, actor_id, actor_name, level, attempt)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), $7, $8)`,
		NewID(), taskID, eventType, message, actorID, actorName, level, attempt)
	return err
}

// StartAttempt 开始一次执行：第 N 次、是否属于重新打开。
func (s *Store) StartAttempt(ctx context.Context, taskID string) (int, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	var attempt int
	if err := tx.QueryRow(ctx, `
		SELECT status, attempt_count FROM task WHERE id = $1 FOR UPDATE`, taskID).Scan(&status, &attempt); err != nil {
		return 0, false, err
	}
	if status == "已废弃" {
		return 0, false, ErrTaskVoided
	}
	if status == "进行中" {
		return attempt, false, nil
	}

	reopen := status == "已完成" || status == "已废弃"
	attempt++
	if _, err := tx.Exec(ctx, `
		UPDATE task SET status = '进行中', attempt_count = $2, finished_at = NULL, updated_at = now()
		WHERE id = $1`, taskID, attempt); err != nil {
		return 0, false, err
	}
	if err := s.enqueueOATaskStatusTx(ctx, tx, taskID); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, err
	}
	return attempt, reopen, nil
}

// TaskEditInput 编辑任务内容（仅下发人）。
type TaskEditInput struct {
	Name          *string
	Description   *string
	Priority      *string
	Tags          *[]string
	Links         *[]TaskLink
	Skills        *[]TaskSkill
	PlanStart     *time.Time
	PlanDue       *time.Time
	EstimateHours *float64
	Stage         *string
	// OwnerID / OwnerJobType 同时给出时表示转派（改负责人）。
	OwnerID      *string
	OwnerJobType *string
}

// UpdateTaskContent 更新任务内容字段；技能整体替换，转派同时更新负责人岗位。
func (s *Store) UpdateTaskContent(ctx context.Context, id string, in TaskEditInput) error {
	var links []byte
	if in.Links != nil {
		encoded, err := json.Marshal(*in.Links)
		if err != nil {
			return err
		}
		links = encoded
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		UPDATE task SET
			name = COALESCE($2, name),
			description = COALESCE($3, description),
			priority = COALESCE($4, priority),
			tags = COALESCE($5, tags),
			links = COALESCE($6, links),
			plan_start = COALESCE($7, plan_start),
			plan_due = COALESCE($8, plan_due),
			estimate_hours = COALESCE($9, estimate_hours),
			stage = COALESCE($10, stage),
			owner_id = COALESCE($11, owner_id),
			job_type = COALESCE($12, job_type),
			updated_at = now()
		WHERE id = $1`,
		id, in.Name, in.Description, in.Priority, in.Tags, links,
		in.PlanStart, in.PlanDue, in.EstimateHours, in.Stage, in.OwnerID, in.OwnerJobType); err != nil {
		return err
	}
	if in.Skills != nil {
		// 类型带的技能锁定，只替换任务里自己加的
		typeNames := map[string]bool{}
		rows, err := tx.Query(ctx,
			`SELECT skill_name FROM task_skill WHERE task_id = $1 AND source = 'type'`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			typeNames[name] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `DELETE FROM task_skill WHERE task_id = $1 AND source <> 'type'`, id); err != nil {
			return err
		}
		for i, sk := range *in.Skills {
			if typeNames[sk.Name] {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO task_skill (id, task_id, skill_name, skill_version, sort_order, source)
				VALUES ($1, $2, $3, $4, $5, 'manual')`,
				NewID(), id, sk.Name, sk.Version, i); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// CompleteTask 回写执行结果并结束任务。
// 产出由服务端按执行轮次选取：只收「本次执行」（attempt = attempt_count）上传的产出，
// 历史轮次或任务建立时留下的文件不会串进本次结果。
func (s *Store) CompleteTask(ctx context.Context, id, status, summary, actor string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE task SET status = $2,
			result_summary = NULLIF($3, ''),
			result_artifacts = COALESCE((
				SELECT array_agg(a.name ORDER BY a.created_at DESC)
				FROM task_artifact a
				WHERE a.task_id = task.id AND a.attempt = CASE
					WHEN EXISTS (SELECT 1 FROM task_artifact cur WHERE cur.task_id = task.id AND cur.attempt = task.attempt_count)
						THEN task.attempt_count
					ELSE COALESCE((SELECT MAX(prev.attempt) FROM task_artifact prev WHERE prev.task_id = task.id), task.attempt_count)
				END
			), '{}'),
			result_agent = NULLIF($4, ''),
			finished_at = now(),
			actual_done = COALESCE(actual_done, CURRENT_DATE),
			agent_state = '',
			updated_at = now()
		WHERE id = $1 AND status <> '已废弃'`,
		id, status, summary, actor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		if err := s.enqueueOATaskStatusTx(ctx, tx, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	_ = s.CleanupSkillInputs(ctx, id)
	_ = s.AutoSettleLaborOnComplete(ctx, id, "", actor)
	return nil
}

// TaskArtifact 是任务产出物，文件本体在 nwbd-file-manage。
type TaskArtifact struct {
	ID            string     `json:"id"`
	TaskID        string     `json:"task_id"`
	FilePath      string     `json:"-"`
	Name          string     `json:"name"`
	Folder        string     `json:"folder"`
	SizeBytes     int64      `json:"size"`
	ContentType   string     `json:"content_type"`
	UploadedBy    string     `json:"uploaded_by"`
	UploaderName  string     `json:"uploader_name"`
	Attempt       int        `json:"attempt"`
	ConfirmStatus string     `json:"confirm_status"`
	ArchiveName   string     `json:"archive_name"`
	ConfirmError  string     `json:"confirm_error"`
	ConfirmedBy   string     `json:"confirmed_by"`
	ConfirmedAt   *time.Time `json:"confirmed_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

const artifactColumns = `a.id, a.task_id, COALESCE(a.file_path, ''), a.name, a.folder, a.size_bytes,
	COALESCE(a.content_type, ''), COALESCE(a.uploaded_by, ''), COALESCE(u.name, ''), a.attempt,
	COALESCE(a.confirm_status, ''), COALESCE(a.archive_name, ''), COALESCE(a.confirm_error, ''),
	COALESCE(a.confirmed_by, ''), a.confirmed_at, a.created_at`

func scanArtifact(row pgx.Row) (*TaskArtifact, error) {
	var a TaskArtifact
	err := row.Scan(&a.ID, &a.TaskID, &a.FilePath, &a.Name, &a.Folder, &a.SizeBytes,
		&a.ContentType, &a.UploadedBy, &a.UploaderName, &a.Attempt,
		&a.ConfirmStatus, &a.ArchiveName, &a.ConfirmError, &a.ConfirmedBy, &a.ConfirmedAt, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// AddArtifact 保存产出物元数据（文件已在文件管理上传成功）。
// attempt 是上传时任务正处于第几次执行，完成任务时据此只收本次执行的产出。
func (s *Store) AddArtifact(ctx context.Context, taskID string, attempt int, name, folder, contentType string, size int64, userID string) (*TaskArtifact, error) {
	name = TimestampedArtifactName(name, time.Now())
	art := TaskArtifact{
		ID: NewID(), TaskID: taskID, Name: name, Folder: folder,
		SizeBytes: size, ContentType: contentType, Attempt: attempt, CreatedAt: time.Now(),
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO task_artifact (id, task_id, name, folder, size_bytes, content_type, uploaded_by, attempt)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), $8)`,
		art.ID, taskID, name, folder, size, contentType, userID, attempt)
	if err != nil {
		return nil, err
	}
	if userID != "" {
		_ = s.pool.QueryRow(ctx, "SELECT name FROM app_user WHERE id = $1", userID).Scan(&art.UploaderName)
	}
	return &art, nil
}

// ListArtifacts 任务的产出物（新到旧）。
func (s *Store) ListArtifacts(ctx context.Context, taskID string) ([]TaskArtifact, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+artifactColumns+`
		FROM task_artifact a LEFT JOIN app_user u ON u.id = a.uploaded_by
		WHERE a.task_id = $1 ORDER BY a.created_at DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TaskArtifact, 0, 8)
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// GetArtifact 取单个产出物。
func (s *Store) GetArtifact(ctx context.Context, id string) (*TaskArtifact, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+artifactColumns+`
		FROM task_artifact a LEFT JOIN app_user u ON u.id = a.uploaded_by
		WHERE a.id = $1`, id)
	return scanArtifact(row)
}

// BookedHours 某人在某任务上已报的每日工时。
func (s *Store) BookedHours(ctx context.Context, taskID, userID string) (map[string]float64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT to_char(work_date, 'YYYY-MM-DD'), hours
		FROM timesheet WHERE task_id = $1 AND user_id = $2`, taskID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]float64{}
	for rows.Next() {
		var day string
		var hours float64
		if err := rows.Scan(&day, &hours); err != nil {
			return nil, err
		}
		out[day] = hours
	}
	return out, rows.Err()
}

// ProjectLaborRate 取项目人力费率（未设置返回 0）。
func (s *Store) ProjectLaborRate(ctx context.Context, projectID string) (float64, error) {
	var rate *float64
	if err := s.pool.QueryRow(ctx, `SELECT labor_rate FROM project WHERE id = $1`, projectID).Scan(&rate); err != nil {
		return 0, err
	}
	if rate == nil {
		return 0, nil
	}
	return *rate, nil
}

// TimesheetItem 一条待写入的工时。
type TimesheetItem struct {
	Date  time.Time
	Hours float64
}

// AddTimesheets 逐日写入工时（同日累加），并累加任务实际工时。
func (s *Store) AddTimesheets(ctx context.Context, taskID, projectID, userID, jobType string, rate float64, items []TimesheetItem) (float64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	total := 0.0
	for _, item := range items {
		if item.Hours <= 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO timesheet (id, work_date, project_id, task_id, user_id, job_type, hours, rate, cost)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, $8, $9)
			ON CONFLICT (task_id, user_id, work_date) DO UPDATE SET
				hours = timesheet.hours + EXCLUDED.hours,
				rate = EXCLUDED.rate,
				cost = (timesheet.hours + EXCLUDED.hours) * EXCLUDED.rate`,
			NewID(), item.Date, projectID, taskID, userID, jobType, item.Hours, rate, item.Hours*rate); err != nil {
			return 0, err
		}
		total += item.Hours
	}
	if total > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE task SET actual_hours = actual_hours + $2, updated_at = now() WHERE id = $1`,
			taskID, total); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}

// IsTaskOwner 判断某人是否是任务负责人。
func (s *Store) IsTaskOwner(ctx context.Context, taskID, userID string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM task WHERE id = $1 AND owner_id = $2)`,
		taskID, userID).Scan(&ok)
	return ok, err
}

// ErrTaskRunning 表示任务有活跃执行，暂时不能删除。
var ErrTaskRunning = errors.New("任务正在执行")

// DeleteManualTask 删除人工下发的任务及其关联数据（外键级联删除）。
func (s *Store) DeleteManualTask(ctx context.Context, taskID string) (bool, error) {
	var active bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM run
			WHERE task_id = $1 AND finished_at IS NULL AND status IN ('排队', '运行中')
		)`, taskID).Scan(&active); err != nil {
		return false, err
	}
	if active {
		return false, ErrTaskRunning
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM task WHERE id = $1 AND COALESCE(source, 'auto') = 'manual'`, taskID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ProjectIDsOfManager 返回某人担任项目经理的项目（含参与中的项目）。
func (s *Store) ProjectIDsOfManager(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT project_id FROM project_member
		WHERE user_id = $1 AND status = '参与中' AND project_role = '项目经理'`, userID)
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

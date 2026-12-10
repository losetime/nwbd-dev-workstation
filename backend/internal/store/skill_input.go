package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// SkillInputFile 是技能输入文件（与任务产出分开）。
type SkillInputFile struct {
	ID           string
	RequestID    string
	TaskID       string
	Name         string
	ContentType  string
	SizeBytes    int64
	UploadedBy   string
	UploaderName string
	CreatedAt    time.Time
	Deleted      bool
	Content      []byte
}

// SkillInputRequest 是一次技能输入补充请求。
type SkillInputRequest struct {
	ID          string
	TaskID      string
	Round       int
	Status      string
	Message     string
	Note        string
	CreatedAt   time.Time
	SubmittedAt *time.Time
	SubmittedBy string
	Files       []SkillInputFile
}

// SkillInputFileInput 是提交的一个文件。
type SkillInputFileInput struct {
	Name        string
	ContentType string
	Content     []byte
}

// ErrSkillInputHandled 输入请求已经提交。
var ErrSkillInputHandled = errors.New("输入请求已提交")

// CreateSkillInputRequest 为任务创建（或更新）待补充请求。
func (s *Store) CreateSkillInputRequest(ctx context.Context, taskID, message string) (*SkillInputRequest, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existing string
	err = tx.QueryRow(ctx, `
		SELECT id FROM task_skill_input_request
		WHERE task_id = $1 AND status = '待补充'`, taskID).Scan(&existing)
	if err == nil {
		if _, err := tx.Exec(ctx, `
			UPDATE task_skill_input_request SET message = $2 WHERE id = $1`, existing, message); err != nil {
			return nil, err
		}
	} else if errors.Is(err, pgx.ErrNoRows) {
		var round int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(max(round), 0) + 1 FROM task_skill_input_request WHERE task_id = $1`, taskID).Scan(&round); err != nil {
			return nil, err
		}
		id := NewID()
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_skill_input_request (id, task_id, round, status, message)
			VALUES ($1, $2, $3, '待补充', $4)`, id, taskID, round, message); err != nil {
			return nil, err
		}
		existing = id
	} else {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE task SET agent_state = '待补充', input_request_id = $2,
			executor_claimed_at = NULL, executor_error = '', updated_at = now()
		WHERE id = $1`, taskID, existing); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetSkillInputRequest(ctx, taskID, existing)
}

// GetSkillInputRequest 读取一次输入请求及文件元数据。
func (s *Store) GetSkillInputRequest(ctx context.Context, taskID, requestID string) (*SkillInputRequest, error) {
	var r SkillInputRequest
	err := s.pool.QueryRow(ctx, `
		SELECT id, task_id, round, status, message, note, created_at,
			submitted_at, COALESCE(submitted_by, '')
		FROM task_skill_input_request WHERE id = $1 AND task_id = $2`, requestID, taskID).
		Scan(&r.ID, &r.TaskID, &r.Round, &r.Status, &r.Message, &r.Note, &r.CreatedAt,
			&r.SubmittedAt, &r.SubmittedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := s.listSkillInputFiles(ctx, requestID)
	if err != nil {
		return nil, err
	}
	r.Files = files
	return &r, nil
}

// GetOpenSkillInputRequest 取任务当前待补充请求。
func (s *Store) GetOpenSkillInputRequest(ctx context.Context, taskID string) (*SkillInputRequest, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		SELECT id FROM task_skill_input_request
		WHERE task_id = $1 AND status = '待补充'
		ORDER BY round DESC LIMIT 1`, taskID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetSkillInputRequest(ctx, taskID, id)
}

// ListSkillInputRequests 任务的全部输入请求（含已提交）。
func (s *Store) ListSkillInputRequests(ctx context.Context, taskID string) ([]SkillInputRequest, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, task_id, round, status, message, note, created_at,
			submitted_at, COALESCE(submitted_by, '')
		FROM task_skill_input_request WHERE task_id = $1 ORDER BY round DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SkillInputRequest, 0, 4)
	for rows.Next() {
		var r SkillInputRequest
		if err := rows.Scan(&r.ID, &r.TaskID, &r.Round, &r.Status, &r.Message, &r.Note, &r.CreatedAt,
			&r.SubmittedAt, &r.SubmittedBy); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		files, err := s.listSkillInputFiles(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Files = files
	}
	return out, nil
}

func (s *Store) listSkillInputFiles(ctx context.Context, requestID string) ([]SkillInputFile, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT f.id, f.request_id, f.task_id, f.name, f.content_type, f.size_bytes,
			COALESCE(f.uploaded_by, ''), COALESCE(u.name, ''), f.created_at, f.deleted_at IS NOT NULL
		FROM task_skill_input_file f LEFT JOIN app_user u ON u.id = f.uploaded_by
		WHERE f.request_id = $1 ORDER BY f.created_at`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SkillInputFile, 0, 4)
	for rows.Next() {
		var f SkillInputFile
		if err := rows.Scan(&f.ID, &f.RequestID, &f.TaskID, &f.Name, &f.ContentType, &f.SizeBytes,
			&f.UploadedBy, &f.UploaderName, &f.CreatedAt, &f.Deleted); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SubmitSkillInput 保存补充文件和备注，任务回到待执行。
func (s *Store) SubmitSkillInput(
	ctx context.Context, taskID, requestID, note string, files []SkillInputFileInput, userID string,
) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM task_skill_input_request WHERE id = $1 AND task_id = $2`,
		requestID, taskID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}
		return err
	}
	if status != "待补充" {
		return ErrSkillInputHandled
	}
	for _, file := range files {
		if len(file.Content) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_skill_input_file (id, request_id, task_id, name, content_type, size_bytes, content, uploaded_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
			NewID(), requestID, taskID, file.Name, file.ContentType, len(file.Content), file.Content, userID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task_skill_input_request SET status = '已提交', note = $2,
			submitted_at = now(), submitted_by = NULLIF($3, '')
		WHERE id = $1`, requestID, note, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task SET agent_state = '待执行', input_request_id = NULL,
			executor_claimed_at = NULL, executor_error = '', updated_at = now()
		WHERE id = $1`, taskID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CreateReworkInput 为「退回返工」创建一轮已提交的技能输入（返工意见 + 参考文件）。
//
// runner 每次执行都会取最新一轮「已提交」输入，因此这轮会作为下一次执行的反馈。
func (s *Store) CreateReworkInput(
	ctx context.Context, taskID, note string, files []SkillInputFileInput, userID string,
) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var round int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(max(round), 0) + 1 FROM task_skill_input_request WHERE task_id = $1`,
		taskID).Scan(&round); err != nil {
		return err
	}
	requestID := NewID()
	if _, err := tx.Exec(ctx, `
		INSERT INTO task_skill_input_request (id, task_id, round, status, message, note, submitted_at, submitted_by)
		VALUES ($1, $2, $3, '已提交', $4, $5, now(), NULLIF($6, ''))`,
		requestID, taskID, round, "退回返工，请按意见修改", note, userID); err != nil {
		return err
	}
	for _, file := range files {
		if len(file.Content) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_skill_input_file (id, request_id, task_id, name, content_type, size_bytes, content, uploaded_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
			NewID(), requestID, taskID, file.Name, file.ContentType, len(file.Content), file.Content, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// RejectPendingArtifacts 把某一轮待确认的产出标记为「已退回」，避免被归档。
func (s *Store) RejectPendingArtifacts(ctx context.Context, taskID string, attempt int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_artifact SET confirm_status = '已退回', updated_at = now()
		WHERE task_id = $1 AND attempt = $2 AND confirm_status = '待确认'`, taskID, attempt)
	return err
}

// UpsertAutoSkillInput 由系统自动写入一条已提交的技能输入。
// 与 SubmitSkillInput 不同：不清空任务认领，避免 runner 执行中被再次认领。
func (s *Store) UpsertAutoSkillInput(
	ctx context.Context, taskID, message, note string, file SkillInputFileInput, userID string,
) (*SkillInputRequest, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var requestID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM task_skill_input_request
		WHERE task_id = $1 AND status = '待补充'`, taskID).Scan(&requestID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		var round int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(max(round), 0) + 1 FROM task_skill_input_request WHERE task_id = $1`, taskID).Scan(&round); err != nil {
			return nil, err
		}
		requestID = NewID()
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_skill_input_request (id, task_id, round, status, message, note, submitted_at, submitted_by)
			VALUES ($1, $2, $3, '已提交', $4, $5, now(), NULLIF($6, ''))`,
			requestID, taskID, round, message, note, userID); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if _, err := tx.Exec(ctx, `
			UPDATE task_skill_input_request SET status = '已提交', message = $2, note = $3,
				submitted_at = now(), submitted_by = NULLIF($4, '')
			WHERE id = $1`, requestID, message, note, userID); err != nil {
			return nil, err
		}
	}
	if len(file.Content) > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO task_skill_input_file (id, request_id, task_id, name, content_type, size_bytes, content, uploaded_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
			NewID(), requestID, taskID, file.Name, file.ContentType, len(file.Content), file.Content, userID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE task SET input_request_id = NULL, executor_error = '', updated_at = now()
		WHERE id = $1`, taskID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetSkillInputRequest(ctx, taskID, requestID)
}

// GetSkillInputFile 读取输入文件内容。
func (s *Store) GetSkillInputFile(ctx context.Context, fileID string) (*SkillInputFile, error) {
	var f SkillInputFile
	err := s.pool.QueryRow(ctx, `
		SELECT id, request_id, task_id, name, content_type, size_bytes,
			COALESCE(uploaded_by, ''), created_at, deleted_at IS NOT NULL, content
		FROM task_skill_input_file WHERE id = $1`, fileID).
		Scan(&f.ID, &f.RequestID, &f.TaskID, &f.Name, &f.ContentType, &f.SizeBytes,
			&f.UploadedBy, &f.CreatedAt, &f.Deleted, &f.Content)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if f.Deleted {
		f.Content = nil
	}
	return &f, nil
}

// CleanupSkillInputs 删除任务输入文件内容，保留元数据。
func (s *Store) CleanupSkillInputs(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_skill_input_file SET content = ''::bytea, deleted_at = COALESCE(deleted_at, now())
		WHERE task_id = $1 AND length(content) > 0`, taskID)
	return err
}

// SetTaskAgentState 更新平台执行状态。
func (s *Store) SetTaskAgentState(ctx context.Context, taskID, state string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET agent_state = $2, updated_at = now() WHERE id = $1`, taskID, state)
	return err
}

// SetTaskExecutionMode 切换任务的执行方式：agent / human。
func (s *Store) SetTaskExecutionMode(ctx context.Context, taskID, mode string) error {
	if mode != "human" {
		mode = "agent"
	}
	state := ""
	if mode == "agent" {
		state = "待执行"
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET execution_mode = $2, agent_state = $3,
			executor_claimed_at = NULL, executor_error = '', executor_actor_id = NULL,
			updated_at = now()
		WHERE id = $1`, taskID, mode, state)
	return err
}

// ListNeedsInputTasks 例外看板：等待补充输入的任务。
func (s *Store) ListNeedsInputTasks(ctx context.Context, limit int) ([]ExceptionRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, COALESCE(t.owner_id, ''),
			COALESCE(r.message, '等待补充技能输入'), t.updated_at, COALESCE(r.id, '')
		FROM task t
		JOIN project p ON p.id = t.project_id
		LEFT JOIN task_skill_input_request r ON r.id = t.input_request_id
		WHERE t.agent_state = '待补充' AND t.status IN ('未开始', '进行中', '已延期')
		  AND p.deleted_at IS NULL
		ORDER BY t.updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExceptionRow, 0, limit)
	for rows.Next() {
		var id, projectID, projectName, name, ownerID, message, requestID string
		var at time.Time
		if err := rows.Scan(&id, &projectID, &projectName, &name, &ownerID, &message, &at, &requestID); err != nil {
			return nil, err
		}
		out = append(out, ExceptionRow{
			ID: id, ProjectID: projectID, ProjectName: projectName, Kind: "needs_input",
			Title: name, Detail: truncateText(message, 200), OwnerID: ownerID, OccurredAt: at,
			TargetType: "task", TargetID: id,
		})
	}
	return out, rows.Err()
}

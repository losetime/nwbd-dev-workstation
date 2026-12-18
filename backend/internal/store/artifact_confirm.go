package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ArtifactUpload 是 runner 认领的一条待上传产出。
type ArtifactUpload struct {
	ArtifactID         string
	ArchiveName        string
	Name               string
	ContentType        string
	TaskID             string
	ProjectID          string
	Attempt            int
	OwnerID            string
	OwnerName          string
	ArchiveFolder      string
	ArchiveTarget      string
	ContractInstanceID string
	TaskTypeCode       string
	IsPlan             bool
}

// MarkArtifactsPendingConfirm 复核通过后，把本轮产出置为待确认。
func (s *Store) MarkArtifactsPendingConfirm(ctx context.Context, taskID string, attempt int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_artifact
		SET confirm_status = '待确认', confirm_error = '', updated_at = now()
		WHERE task_id = $1 AND attempt = $2
		  AND COALESCE(file_path, '') = ''
		  AND confirm_status IN ('', '待确认')`, taskID, attempt)
	return err
}

// AttemptArtifactsSettled 判断本轮产出是否全部处理完：没有待确认/待上传/上传中/失败/已退回。
func (s *Store) AttemptArtifactsSettled(ctx context.Context, taskID string, attempt int) (bool, error) {
	var pending int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM task_artifact
		WHERE task_id = $1 AND attempt = $2
		  AND confirm_status IN ('待确认', '待上传', '上传中', '失败', '已退回')`,
		taskID, attempt).Scan(&pending)
	if err != nil {
		return false, err
	}
	return pending == 0, nil
}

// TaskArtifactsUploading 判断本轮是否有产出正在上传。
func (s *Store) TaskArtifactsUploading(ctx context.Context, taskID string, attempt int) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM task_artifact
			WHERE task_id = $1 AND attempt = $2
			  AND confirm_status IN ('待上传', '上传中')
		)`, taskID, attempt).Scan(&ok)
	return ok, err
}

// MarkArtifactStageOutput 标记阶段产出（如问题清单）：仅用于下载/预览，不参与复核和归档确认。
func (s *Store) MarkArtifactStageOutput(ctx context.Context, artifactID string) error {
	if artifactID == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE task_artifact
		SET confirm_status = '阶段产出', confirm_error = '', updated_at = now()
		WHERE id = $1`, artifactID)
	return err
}

// ConfirmArtifact 负责人确认一个产出：只标记待上传，由 runner 异步上传。
func (s *Store) ConfirmArtifact(ctx context.Context, artifactID, archiveName, userID string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE task_artifact
		SET confirm_status = '待上传', archive_name = $2, confirmed_by = NULLIF($3, ''),
			confirmed_at = now(), confirm_error = ''
		WHERE id = $1 AND COALESCE(file_path, '') = ''
		  AND confirm_status IN ('待确认', '失败')`, artifactID, archiveName, userID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ClaimArtifactUpload 认领一条待上传产出。
func (s *Store) ClaimArtifactUpload(ctx context.Context) (*ArtifactUpload, error) {
	// 上传中长时间没有结果（runner 重启/网络挂起）时重新排队。
	_, _ = s.pool.Exec(ctx, `
		UPDATE task_artifact SET confirm_status = '待上传', updated_at = now()
		WHERE confirm_status = '上传中' AND updated_at < now() - interval '10 minutes'`)

	var id string
	err := s.pool.QueryRow(ctx, `
		WITH picked AS (
			SELECT a2.id FROM task_artifact a2
			WHERE a2.confirm_status = '待上传'
			ORDER BY a2.confirmed_at NULLS LAST, a2.created_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE task_artifact a
		SET confirm_status = '上传中', confirm_error = '', updated_at = now()
		FROM picked WHERE a.id = picked.id
		RETURNING a.id`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var out ArtifactUpload
	out.ArtifactID = id
	err = s.pool.QueryRow(ctx, `
		SELECT a.archive_name, a.name, COALESCE(a.content_type, ''), a.task_id, t.project_id,
			a.attempt, COALESCE(t.owner_id, ''), COALESCE(u.name, ''),
			COALESCE(t.archive_folder, ''), COALESCE(t.archive_target, 'project'),
			COALESCE(p.dt_contract_instance_id, ''), COALESCE(t.task_type_code, '')
		FROM task_artifact a
		JOIN task t ON t.id = a.task_id
		JOIN project p ON p.id = t.project_id
		LEFT JOIN app_user u ON u.id = t.owner_id
		WHERE a.id = $1`, id).Scan(
		&out.ArchiveName, &out.Name, &out.ContentType, &out.TaskID, &out.ProjectID,
		&out.Attempt, &out.OwnerID, &out.OwnerName, &out.ArchiveFolder, &out.ArchiveTarget,
		&out.ContractInstanceID, &out.TaskTypeCode)
	if err != nil {
		return nil, err
	}
	out.IsPlan = out.TaskTypeCode == "TT01"
	return &out, nil
}

// CompleteArtifactUploadPath 归档到 Nextcloud 成功：写相对路径、目录，删除本地 blob。
func (s *Store) CompleteArtifactUploadPath(ctx context.Context, artifactID, filePath, folder string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE task_artifact
		SET confirm_status = '已确认', file_path = $2, folder = $3,
			confirm_error = '', confirmed_at = COALESCE(confirmed_at, now()), updated_at = now()
		WHERE id = $1`, artifactID, filePath, folder); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM task_artifact_blob WHERE artifact_id = $1`, artifactID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FailArtifactUpload 上传失败：保留本地 blob，等待重试。
func (s *Store) FailArtifactUpload(ctx context.Context, artifactID, message string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_artifact
		SET confirm_status = '失败', confirm_error = $2, updated_at = now()
		WHERE id = $1`, artifactID, truncateText(message, 500))
	return err
}

// MarkArtifactPlatformConfirmed 平台自建项目没有文件管理目录，产出留在平台。
func (s *Store) MarkArtifactPlatformConfirmed(ctx context.Context, artifactID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_artifact
		SET confirm_status = '已确认', folder = '平台存储',
			confirm_error = '', confirmed_at = COALESCE(confirmed_at, now()), updated_at = now()
		WHERE id = $1`, artifactID)
	return err
}

// SetTaskApprovalNode 记录 04 当前节点名称。
func (s *Store) SetTaskApprovalNode(ctx context.Context, taskID, nodeName string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET approval_node_name = $2, updated_at = now()
		WHERE id = $1 AND COALESCE(approval_node_name, '') <> $2`, taskID, nodeName)
	return err
}

// RequestTaskRestart 04 评审退回时，给负责人留一条重启待办。
func (s *Store) RequestTaskRestart(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET restart_requested_at = now(), updated_at = now()
		WHERE id = $1 AND restart_requested_at IS NULL`, taskID)
	return err
}

// ClearTaskRestart 负责人暂不重启时清除待办。
func (s *Store) ClearTaskRestart(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET restart_requested_at = NULL, updated_at = now()
		WHERE id = $1`, taskID)
	return err
}

// StartTaskRestart 通用任务重启：轮次 +1，重新进入执行。
func (s *Store) StartTaskRestart(ctx context.Context, taskID string) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var attempt int
	err = tx.QueryRow(ctx, `
		UPDATE task SET
			status = '进行中',
			attempt_count = attempt_count + 1,
			finished_at = NULL,
			actual_done = NULL,
			result_summary = '',
			result_artifacts = '{}',
			result_agent = '',
			review_status = '',
			review_rounds = 0,
			review_claimed_at = NULL,
			reviewer_actor_id = NULL,
			executor_feedback = '',
			executor_summary = '',
			executor_claimed_at = NULL,
			executor_error = '',
			archive_status = '',
			archive_error = '',
			restart_requested_at = NULL,
			agent_state = CASE WHEN COALESCE(execution_mode, 'agent') = 'agent' THEN '待执行' ELSE '' END,
			updated_at = now()
		WHERE id = $1
		RETURNING attempt_count`, taskID).Scan(&attempt)
	if err != nil {
		return 0, err
	}
	if err := s.enqueueOATaskStatusTx(ctx, tx, taskID); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return attempt, nil
}

// ArtifactConfirmTaskRow 是按任务合并的产出待确认待办。
type ArtifactConfirmTaskRow struct {
	TaskID      string
	ProjectID   string
	ProjectName string
	TaskName    string
	OwnerID     string
	Count       int
	OccurredAt  time.Time
}

// ListArtifactConfirmTasks 当前轮次有待确认产出的任务，按任务合并。
func (s *Store) ListArtifactConfirmTasks(ctx context.Context, ownerID string, limit int) ([]ArtifactConfirmTaskRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, COALESCE(t.owner_id, ''),
			count(a.id), max(a.created_at)
		FROM task t
		JOIN project p ON p.id = t.project_id
		JOIN task_artifact a ON a.task_id = t.id
		WHERE a.confirm_status = '待确认'
		  AND a.attempt = t.attempt_count
		  AND COALESCE(a.file_path, '') = ''
		  AND t.review_status = '通过'
		  AND COALESCE(t.status, '') <> '已废弃'
		  AND p.deleted_at IS NULL
		  AND ($1 = '' OR t.owner_id = $1)
		GROUP BY t.id, t.project_id, p.name, t.name, t.owner_id
		ORDER BY max(a.created_at) DESC
		LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ArtifactConfirmTaskRow, 0, 8)
	for rows.Next() {
		var r ArtifactConfirmTaskRow
		if err := rows.Scan(&r.TaskID, &r.ProjectID, &r.ProjectName, &r.TaskName,
			&r.OwnerID, &r.Count, &r.OccurredAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RestartRequestRow 是负责人待处理的任务重启事项。
type RestartRequestRow struct {
	TaskID      string
	ProjectID   string
	ProjectName string
	TaskName    string
	OwnerID     string
	RequestedAt time.Time
}

// ListRestartRequests 取某人的任务重启待办。
func (s *Store) ListRestartRequests(ctx context.Context, ownerID string, limit int) ([]RestartRequestRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, COALESCE(t.owner_id, ''), t.restart_requested_at
		FROM task t JOIN project p ON p.id = t.project_id
		WHERE t.restart_requested_at IS NOT NULL AND t.status <> '已废弃'
		  AND p.deleted_at IS NULL
		  AND ($1 = '' OR t.owner_id = $1)
		ORDER BY t.restart_requested_at DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RestartRequestRow, 0, 8)
	for rows.Next() {
		var r RestartRequestRow
		if err := rows.Scan(&r.TaskID, &r.ProjectID, &r.ProjectName, &r.TaskName, &r.OwnerID, &r.RequestedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ArtifactUploadName 生成带时间戳的归档名。
func ArtifactUploadName(name string, at time.Time) string {
	ext := ""
	base := name
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			base, ext = name[:i], name[i:]
			break
		}
	}
	if base == "" {
		base = "产出"
	}
	return fmt.Sprintf("%s_%s%s", base, at.Format("20060102150405"), ext)
}

// TimestampedArtifactName 在产出创建时生成带时间戳的名字；已经带时间戳的不重复添加。
func TimestampedArtifactName(name string, at time.Time) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "产出"
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if len(base) >= 15 && base[len(base)-15] == '_' {
		suffix := base[len(base)-14:]
		digits := true
		for _, r := range suffix {
			if r < '0' || r > '9' {
				digits = false
				break
			}
		}
		if digits {
			return name
		}
	}
	return fmt.Sprintf("%s_%s%s", base, at.Format("20060102150405"), ext)
}

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	OAOutboxKindCreate         = "create"
	OAOutboxKindReportProgress = "report_progress"
	OAOutboxKindReportStatus   = "report_status"

	OAOutboxStatusPending = "pending"
	OAOutboxStatusDone    = "done"
	OAOutboxStatusFailed  = "failed"

	OAMirrorPending = "pending"
	OAMirrorSynced  = "synced"
	OAMirrorSkipped = "skipped"
	OAMirrorFailed  = "failed"

	OAStatusInProgress = "IN_PROGRESS"
	OAStatusSuspended  = "SUSPENDED"
	OAStatusCompleted  = "COMPLETED"

	OADeptName = "研发部"
)

// IsOATaskTypeEligible 判断任务类型是否属于需登记总体的项目任务（TT01–TT34）。
// DT01–DT04 日常任务、空类型与其它类型不登记；04 评审/审批是钉钉审批而非任务类型，天然跳过。
func IsOATaskTypeEligible(code string) bool {
	code = strings.TrimSpace(code)
	if len(code) != 4 || !strings.HasPrefix(code, "TT") {
		return false
	}
	n, err := strconv.Atoi(code[2:])
	if err != nil || n < 1 || n > 34 {
		return false
	}
	return true
}

// IsOADept 判断部门名称是否为研发部（trim 比较）。
func IsOADept(dept string) bool {
	return strings.TrimSpace(dept) == OADeptName
}

// OARequestIDCreate 返回任务登记 create 的确定性幂等键。
func OARequestIDCreate(taskID string) string {
	return truncateRequestID("nwbd-task-create:" + taskID)
}

func truncateRequestID(id string) string {
	if len(id) <= 96 {
		return id
	}
	return id[:96]
}

// OATaskMirror 是任务在总体的镜像状态。
type OATaskMirror struct {
	ID            string
	TaskID        string
	OACode        string
	SyncState     string
	LastStatus    string
	LastProgress  int
	LastRequestID string
	LastError     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// OAOutboxRow 是发件箱中的一条待发送记录。
type OAOutboxRow struct {
	ID        string
	TaskID    string
	RequestID string
	Kind      string
	Payload   []byte
	Attempts  int
	CreatedAt time.Time
}

// OAReportPayload 是 report_progress / report_status 发件箱 payload 结构。
type OAReportPayload struct {
	Event     string `json:"event"`
	Status    string `json:"status,omitempty"`
	Progress  *int   `json:"progress,omitempty"`
	Note      string `json:"note,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

type oaTaskParticipant struct {
	UserID  string
	Name    string
	Dept    string
	StaffID string
	Status  string
}

type oaTaskLinks []struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

var oaURLPattern = regexp.MustCompile(`https?://[^\s"'<>）)]+`)

func extractOutputURL(summary string, rawLinks []byte) string {
	var links oaTaskLinks
	if len(rawLinks) > 0 {
		_ = json.Unmarshal(rawLinks, &links)
	}
	// 优先 files.nwbd.net 产出链接，其次任意 http(s) 链接。
	for _, l := range links {
		u := strings.TrimSpace(l.URL)
		if strings.Contains(u, "files.nwbd.net") {
			return u
		}
	}
	for _, l := range links {
		if u := strings.TrimSpace(l.URL); strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			return u
		}
	}
	if m := oaURLPattern.FindString(strings.TrimSpace(summary)); m != "" {
		return strings.TrimRight(m, ".,;，。；")
	}
	return ""
}

func buildOANote(base, summary string, rawLinks []byte) string {
	note := strings.TrimSpace(base)
	if link := extractOutputURL(summary, rawLinks); link != "" {
		if note == "" {
			note = "产出：" + link
		} else {
			note += "；产出：" + link
		}
	}
	return truncateText(note, 512)
}

func insertOAOutboxTx(ctx context.Context, tx pgx.Tx, taskID, requestID, kind string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO oa_outbox (id, task_id, request_id, kind, payload)
		VALUES ($1, $2, $3, $4, $5::jsonb)
		ON CONFLICT (task_id, request_id) DO NOTHING`,
		NewID(), taskID, truncateRequestID(requestID), kind, string(raw))
	return err
}

// enqueueOATaskCreateTx 在任务创建同一事务内写入镜像与 create 发件箱。
// 仅当任务类型为 TT01–TT34 且参与人全部为研发部时登记；含非研发部参与人则记录 skipped。
func (s *Store) enqueueOATaskCreateTx(ctx context.Context, tx pgx.Tx, taskID string) error {
	if !s.oaTaskSyncEnabled {
		return nil
	}
	var typeCode, ownerID, createdBy, projectID string
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(task_type_code, ''), COALESCE(owner_id, ''), COALESCE(created_by, ''), project_id
		FROM task WHERE id = $1`, taskID).Scan(&typeCode, &ownerID, &createdBy, &projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !IsOATaskTypeEligible(typeCode) {
		return nil
	}
	participants, err := loadOAParticipantsTx(ctx, tx, projectID, ownerID, createdBy)
	if err != nil {
		return err
	}
	nonDept := make([]string, 0, 2)
	for _, p := range participants {
		if !IsOADept(p.Dept) {
			dept := strings.TrimSpace(p.Dept)
			if dept == "" {
				dept = "未知部门"
			}
			nonDept = append(nonDept, p.Name+"("+dept+")")
		}
	}
	if len(nonDept) > 0 {
		reason := truncateText("跳过登记：存在非研发部参与人："+strings.Join(nonDept, "、"), 500)
		_, err := tx.Exec(ctx, `
			INSERT INTO oa_task_mirror (id, task_id, sync_state, last_error)
			VALUES ($1, $2, 'skipped', $3)
			ON CONFLICT (task_id) DO NOTHING`, NewID(), taskID, reason)
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO oa_task_mirror (id, task_id, sync_state, last_status, last_progress)
		VALUES ($1, $2, 'pending', 'IN_PROGRESS', 10)
		ON CONFLICT (task_id) DO NOTHING`, NewID(), taskID); err != nil {
		return err
	}
	return insertOAOutboxTx(ctx, tx, taskID, OARequestIDCreate(taskID), OAOutboxKindCreate, map[string]any{})
}

func loadOAParticipantsTx(ctx context.Context, tx pgx.Tx, projectID, ownerID, createdBy string) ([]oaTaskParticipant, error) {
	rows, err := tx.Query(ctx, `
		SELECT u.id, COALESCE(u.name, ''), COALESCE(u.dept, ''), COALESCE(u.staff_id, ''), COALESCE(u.status, '')
		FROM app_user u
		WHERE u.id = $2
		   OR ($3::text <> '' AND u.id = $3)
		   OR EXISTS (
		       SELECT 1 FROM project_member m
		       WHERE m.project_id = $1 AND m.user_id = u.id AND m.status = '参与中'
		   )
		ORDER BY u.id`, projectID, ownerID, createdBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]oaTaskParticipant, 0, 8)
	for rows.Next() {
		var p oaTaskParticipant
		if err := rows.Scan(&p.UserID, &p.Name, &p.Dept, &p.StaffID, &p.Status); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func loadOAMirrorTx(ctx context.Context, tx pgx.Tx, taskID string) (*OATaskMirror, error) {
	var m OATaskMirror
	err := tx.QueryRow(ctx, `
		SELECT id, task_id, COALESCE(oa_code, ''), sync_state, last_status, last_progress,
		       COALESCE(last_request_id, ''), COALESCE(last_error, '')
		FROM oa_task_mirror WHERE task_id = $1 FOR UPDATE`, taskID).Scan(
		&m.ID, &m.TaskID, &m.OACode, &m.SyncState, &m.LastStatus, &m.LastProgress,
		&m.LastRequestID, &m.LastError)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func insertOAStatusReportTx(ctx context.Context, tx pgx.Tx, mirror *OATaskMirror, taskID, targetStatus, baseNote string) error {
	var seq int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM oa_outbox
		WHERE task_id = $1 AND kind IN ('report_progress', 'report_status')`, taskID).Scan(&seq); err != nil {
		return err
	}
	seq++
	requestID := truncateRequestID(fmt.Sprintf("nwbd-task:%s:STATUS:%d", taskID, seq))
	note := truncateText(strings.TrimSpace(baseNote), 512)
	payload := OAReportPayload{Event: "STATUS", Status: targetStatus, Note: note, RequestID: requestID}
	if err := insertOAOutboxTx(ctx, tx, taskID, requestID, OAOutboxKindReportStatus, payload); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE oa_task_mirror SET last_status = $2, last_request_id = $3, updated_at = now()
		WHERE task_id = $1`, taskID, targetStatus, requestID); err != nil {
		return err
	}
	mirror.LastStatus = targetStatus
	mirror.LastRequestID = requestID
	return nil
}

// enqueueOATaskStatusTx 根据本地任务当前状态与镜像状态机差异入队状态回传。
func (s *Store) enqueueOATaskStatusTx(ctx context.Context, tx pgx.Tx, taskID string) error {
	if !s.oaTaskSyncEnabled {
		return nil
	}
	mirror, err := loadOAMirrorTx(ctx, tx, taskID)
	if err != nil || mirror == nil {
		return err
	}
	if mirror.SyncState == OAMirrorSkipped || mirror.SyncState == OAMirrorFailed {
		return nil
	}
	var localStatus, voidReason, summary string
	var links []byte
	err = tx.QueryRow(ctx, `
		SELECT status, COALESCE(void_reason, ''), COALESCE(result_summary, ''), COALESCE(links, '[]'::jsonb)
		FROM task WHERE id = $1`, taskID).Scan(&localStatus, &voidReason, &summary, &links)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if mirror.LastStatus == "" {
		mirror.LastStatus = OAStatusInProgress
	}
	switch localStatus {
	case "未开始", "进行中":
		if mirror.LastStatus == OAStatusSuspended {
			return insertOAStatusReportTx(ctx, tx, mirror, taskID, OAStatusInProgress,
				buildOANote("任务恢复进行中", summary, links))
		}
	case "已完成":
		switch mirror.LastStatus {
		case OAStatusCompleted:
			return nil
		case OAStatusSuspended:
			if err := insertOAStatusReportTx(ctx, tx, mirror, taskID, OAStatusInProgress,
				buildOANote("任务恢复进行中", summary, links)); err != nil {
				return err
			}
			return insertOAStatusReportTx(ctx, tx, mirror, taskID, OAStatusCompleted,
				buildOANote("任务已完成", summary, links))
		default:
			return insertOAStatusReportTx(ctx, tx, mirror, taskID, OAStatusCompleted,
				buildOANote("任务已完成", summary, links))
		}
	case "已延期":
		if mirror.LastStatus == OAStatusInProgress {
			return insertOAStatusReportTx(ctx, tx, mirror, taskID, OAStatusSuspended,
				buildOANote("任务已延期", summary, links))
		}
	case "已废弃":
		if mirror.LastStatus == OAStatusInProgress {
			note := "本地已取消"
			if reason := strings.TrimSpace(voidReason); reason != "" {
				note += "：" + reason
			}
			return insertOAStatusReportTx(ctx, tx, mirror, taskID, OAStatusSuspended,
				buildOANote(note, summary, links))
		}
	}
	return nil
}

// enqueueOATaskProgressTx 在子任务变化后按完成比例折算进度，单调递增地入队 PROGRESS。
func (s *Store) enqueueOATaskProgressTx(ctx context.Context, tx pgx.Tx, taskID string) error {
	if !s.oaTaskSyncEnabled {
		return nil
	}
	mirror, err := loadOAMirrorTx(ctx, tx, taskID)
	if err != nil || mirror == nil {
		return err
	}
	if mirror.SyncState == OAMirrorSkipped || mirror.SyncState == OAMirrorFailed {
		return nil
	}
	if mirror.LastStatus != OAStatusInProgress {
		return nil
	}
	var total, done int
	if err := tx.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE done)
		FROM task_subtask WHERE task_id = $1`, taskID).Scan(&total, &done); err != nil {
		return err
	}
	if total <= 0 {
		return nil
	}
	progress := int(math.Round(float64(done) * 100 / float64(total)))
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	if progress <= mirror.LastProgress {
		return nil
	}
	requestID := truncateRequestID(fmt.Sprintf("nwbd-task:%s:PROGRESS:%d", taskID, progress))
	p := progress
	payload := OAReportPayload{
		Event:     "PROGRESS",
		Progress:  &p,
		Note:      truncateText(fmt.Sprintf("子任务完成 %d/%d", done, total), 512),
		RequestID: requestID,
	}
	if err := insertOAOutboxTx(ctx, tx, taskID, requestID, OAOutboxKindReportProgress, payload); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE oa_task_mirror SET last_progress = $2, last_request_id = $3, updated_at = now()
		WHERE task_id = $1`, taskID, progress, requestID)
	return err
}

// ClaimOAOutboxBatch 认领一批到期的发件箱记录；用 next_retry_at 作为租约，避免并发重复处理。
func (s *Store) ClaimOAOutboxBatch(ctx context.Context, limit int, lease time.Duration) ([]OAOutboxRow, error) {
	if limit <= 0 {
		limit = 20
	}
	if lease <= 0 {
		lease = time.Minute
	}
	rows, err := s.pool.Query(ctx, `
		WITH picked AS (
			SELECT id FROM oa_outbox
			WHERE status = 'pending'
			  AND (next_retry_at IS NULL OR next_retry_at <= now())
			ORDER BY created_at, id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE oa_outbox o
		SET next_retry_at = $2
		FROM picked
		WHERE o.id = picked.id
		RETURNING o.id, o.task_id, o.request_id, o.kind, o.payload, o.attempts, o.created_at`,
		limit, time.Now().Add(lease))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]OAOutboxRow, 0, limit)
	for rows.Next() {
		var r OAOutboxRow
		if err := rows.Scan(&r.ID, &r.TaskID, &r.RequestID, &r.Kind, &r.Payload, &r.Attempts, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetOATaskMirror 按任务取镜像状态。
func (s *Store) GetOATaskMirror(ctx context.Context, taskID string) (*OATaskMirror, error) {
	var m OATaskMirror
	err := s.pool.QueryRow(ctx, `
		SELECT id, task_id, COALESCE(oa_code, ''), sync_state, last_status, last_progress,
		       COALESCE(last_request_id, ''), COALESCE(last_error, ''), created_at, updated_at
		FROM oa_task_mirror WHERE task_id = $1`, taskID).Scan(
		&m.ID, &m.TaskID, &m.OACode, &m.SyncState, &m.LastStatus, &m.LastProgress,
		&m.LastRequestID, &m.LastError, &m.CreatedAt, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// MarkOAOutboxDone 标记发件箱记录发送成功。
func (s *Store) MarkOAOutboxDone(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_outbox SET status = 'done', attempts = attempts + 1, last_error = '',
			sent_at = now(), next_retry_at = NULL
		WHERE id = $1`, id)
	return err
}

// MarkOAOutboxRetry 记录可重试失败，保持 pending 并设置下次退避时间。
func (s *Store) MarkOAOutboxRetry(ctx context.Context, id, errText string, nextRetry time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_outbox SET attempts = attempts + 1, last_error = $2,
			status = 'pending', next_retry_at = $3
		WHERE id = $1`, id, truncateText(errText, 4000), nextRetry)
	return err
}

// MarkOAOutboxFailed 记录不可重试失败（4xx/409/跳过）。
func (s *Store) MarkOAOutboxFailed(ctx context.Context, id, errText string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_outbox SET status = 'failed', attempts = attempts + 1,
			last_error = $2, next_retry_at = NULL
		WHERE id = $1`, id, truncateText(errText, 4000))
	return err
}

// MarkOATaskMirrorSynced create 成功：保存 D-#### 并置为 synced。
func (s *Store) MarkOATaskMirrorSynced(ctx context.Context, taskID, oaCode, requestID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_task_mirror SET
			oa_code = NULLIF($2, ''),
			sync_state = 'synced',
			last_status = CASE WHEN last_status = '' THEN 'IN_PROGRESS' ELSE last_status END,
			last_request_id = $3,
			last_error = '',
			updated_at = now()
		WHERE task_id = $1`, taskID, oaCode, truncateText(requestID, 96))
	return err
}

// MarkOATaskMirrorState create 失败或跳过时记录镜像状态。
func (s *Store) MarkOATaskMirrorState(ctx context.Context, taskID, state, requestID, errText string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_task_mirror SET
			sync_state = COALESCE(NULLIF($2, ''), sync_state),
			last_request_id = COALESCE(NULLIF($3, ''), last_request_id),
			last_error = $4,
			updated_at = now()
		WHERE task_id = $1`, taskID, state, truncateText(requestID, 96), truncateText(errText, 4000))
	return err
}

// MarkOATaskMirrorReportDone 回传成功后更新镜像最近请求/错误（状态与进度已在业务事务内乐观推进）。
func (s *Store) MarkOATaskMirrorReportDone(ctx context.Context, taskID, requestID, event, status string, progress *int) error {
	var progressArg any
	if progress != nil {
		progressArg = *progress
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_task_mirror SET
			last_status = CASE WHEN $3 = 'STATUS' AND $4 <> '' THEN $4 ELSE last_status END,
			last_progress = CASE WHEN $3 = 'PROGRESS' AND $5::int IS NOT NULL THEN $5::int ELSE last_progress END,
			last_request_id = $2,
			last_error = '',
			updated_at = now()
		WHERE task_id = $1 AND ($2 = '' OR last_request_id = $2)`,
		taskID, truncateText(requestID, 96), event, status, progressArg)
	return err
}

// SetOATaskMirrorAfterConflict 409 后按总体最新日志修正镜像状态并记录诊断。
func (s *Store) SetOATaskMirrorAfterConflict(ctx context.Context, taskID, requestID, lastStatus string, lastProgress *int, errText string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_task_mirror SET
			last_status = COALESCE(NULLIF($3, ''), last_status),
			last_progress = COALESCE($4::int, last_progress),
			last_request_id = COALESCE(NULLIF($2, ''), last_request_id),
			last_error = $5,
			updated_at = now()
		WHERE task_id = $1`, taskID, truncateText(requestID, 96), lastStatus, lastProgress, truncateText(errText, 4000))
	return err
}

// OATaskSyncData 是 worker 发送 create 时从任务/项目/人员表拼装的数据快照。
type OATaskSyncData struct {
	TaskID         string
	ProjectID      string
	ProjectCode    string
	ProjectName    string
	TaskName       string
	Description    string
	TaskType       string
	TaskTypeCode   string
	Stage          string
	Priority       string
	Status         string
	VoidReason     string
	OwnerID        string
	OwnerName      string
	OwnerStaffID   string
	OwnerDept      string
	OwnerStatus    string
	CreatedBy      string
	CreatorName    string
	CreatorStaffID string
	CreatorDept    string
	CreatorStatus  string
	PlanDue        *time.Time
	ResultSummary  string
	Links          []byte
	SubtaskTotal   int
	SubtaskDone    int
	Participants   []OASyncParticipant
}

// OASyncParticipant 是任务参与人（负责人/创建人/项目参与中成员去重）。
type OASyncParticipant struct {
	UserID  string
	Name    string
	Dept    string
	StaffID string
	Status  string
}

// LoadOATaskForSync 读取发送 create 所需的完整任务上下文。
func (s *Store) LoadOATaskForSync(ctx context.Context, taskID string) (*OATaskSyncData, error) {
	var d OATaskSyncData
	var links []byte
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.project_id, p.code, p.name, t.name, COALESCE(t.description, ''),
		       COALESCE(t.task_type, ''), COALESCE(t.task_type_code, ''), COALESCE(t.stage, ''),
		       t.priority, t.status, COALESCE(t.void_reason, ''),
		       t.owner_id, COALESCE(ou.name, ''), COALESCE(ou.staff_id, ''), COALESCE(ou.dept, ''), COALESCE(ou.status, ''),
		       COALESCE(t.created_by, ''), COALESCE(cu.name, ''), COALESCE(cu.staff_id, ''), COALESCE(cu.dept, ''), COALESCE(cu.status, ''),
		       t.plan_due, COALESCE(t.result_summary, ''), COALESCE(t.links, '[]'::jsonb),
		       (SELECT count(*) FROM task_subtask s WHERE s.task_id = t.id),
		       (SELECT count(*) FROM task_subtask s WHERE s.task_id = t.id AND s.done)
		FROM task t
		JOIN project p ON p.id = t.project_id
		JOIN app_user ou ON ou.id = t.owner_id
		LEFT JOIN app_user cu ON cu.id = t.created_by
		WHERE t.id = $1`, taskID).Scan(
		&d.TaskID, &d.ProjectID, &d.ProjectCode, &d.ProjectName, &d.TaskName, &d.Description,
		&d.TaskType, &d.TaskTypeCode, &d.Stage,
		&d.Priority, &d.Status, &d.VoidReason,
		&d.OwnerID, &d.OwnerName, &d.OwnerStaffID, &d.OwnerDept, &d.OwnerStatus,
		&d.CreatedBy, &d.CreatorName, &d.CreatorStaffID, &d.CreatorDept, &d.CreatorStatus,
		&d.PlanDue, &d.ResultSummary, &links, &d.SubtaskTotal, &d.SubtaskDone)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.Links = links
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, COALESCE(u.name, ''), COALESCE(u.dept, ''), COALESCE(u.staff_id, ''), COALESCE(u.status, '')
		FROM app_user u
		WHERE u.id = $2
		   OR ($3::text <> '' AND u.id = $3)
		   OR EXISTS (
		       SELECT 1 FROM project_member m
		       WHERE m.project_id = $1 AND m.user_id = u.id AND m.status = '参与中'
		   )
		ORDER BY u.id`, d.ProjectID, d.OwnerID, d.CreatedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p OASyncParticipant
		if err := rows.Scan(&p.UserID, &p.Name, &p.Dept, &p.StaffID, &p.Status); err != nil {
			return nil, err
		}
		d.Participants = append(d.Participants, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &d, nil
}

// OAOutboxFailed 标记任务未登记成功时，把该任务仍 pending 的回传记录一并置失败。
func (s *Store) FailPendingOAReports(ctx context.Context, taskID, reason string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE oa_outbox SET status = 'failed', last_error = $2, next_retry_at = NULL
		WHERE task_id = $1 AND status = 'pending' AND kind IN ('report_progress', 'report_status')`,
		taskID, truncateText(reason, 4000))
	return err
}

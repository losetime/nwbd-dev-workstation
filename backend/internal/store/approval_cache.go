package store

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// 审批缓存业务类型。
const (
	ApprovalBizContract    = "contract"
	ApprovalBizProjectPlan = "project_plan"
	ApprovalBizProcurement = "procurement"
	ApprovalBizChange      = "change"
	ApprovalBizUnknown     = "unknown"
)

// 钉钉审批实例状态。
const (
	ApprovalStatusRunning    = "RUNNING"
	ApprovalStatusCompleted  = "COMPLETED"
	ApprovalStatusTerminated = "TERMINATED"
)

// 缓存快照来源。
const (
	ApprovalFetchStart    = "start"
	ApprovalFetchStream   = "stream"
	ApprovalFetchBackfill = "backfill"
	ApprovalFetchOnDemand = "on_demand"
	ApprovalFetchCatchUp  = "catchup"
)

// ApprovalFormValue 是审批表单控件值，与钉钉表单值结构一致。
type ApprovalFormValue struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	ExtValue string `json:"ext_value,omitempty"`
}

// ApprovalTask 是审批节点任务。
type ApprovalTask struct {
	TaskID     string     `json:"task_id,omitempty"`
	UserID     string     `json:"user_id,omitempty"`
	Status     string     `json:"status,omitempty"`
	Result     string     `json:"result,omitempty"`
	ActivityID string     `json:"activity_id,omitempty"`
	GroupName  string     `json:"group_name,omitempty"`
	CreatedAt  *time.Time `json:"created_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// ApprovalOperation 是审批操作记录。
type ApprovalOperation struct {
	UserID   string     `json:"user_id,omitempty"`
	Date     *time.Time `json:"date,omitempty"`
	Type     string     `json:"type,omitempty"`
	Result   string     `json:"result,omitempty"`
	Remark   string     `json:"remark,omitempty"`
	ShowName string     `json:"show_name,omitempty"`
}

// ApprovalCache 是一条钉钉审批实例的本地快照。
type ApprovalCache struct {
	InstanceID        string
	ProcessCode       string
	BizType           string
	Title             string
	Status            string
	Result            string
	BusinessID        string
	OriginatorUserID  string
	OriginatorDeptID  string
	ProjectCode       string
	CurrentNode       string
	CurrentNodeName   string
	FormValues        []ApprovalFormValue
	Tasks             []ApprovalTask
	Operations        []ApprovalOperation
	DingCreatedAt     *time.Time
	DingFinishedAt    *time.Time
	DetailsFetchedAt  *time.Time
	FetchedAt         *time.Time
	FetchSource       string
	LastEventAt       *time.Time
	LastEventType     string
	LastEventID       string
	RefreshLeaseUntil *time.Time
	RefreshOwner      string
	AppliedAt       *time.Time
	ApplyError      string
	ApplyRetryCount int
	NextRetryAt     *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ApprovalSaveInput 是写入本地发起占位或钉钉完整快照的参数。
type ApprovalSaveInput struct {
	InstanceID       string
	ProcessCode      string
	BizType          string
	Title            string
	Status           string
	Result           string
	BusinessID       string
	OriginatorUserID string
	OriginatorDeptID string
	ProjectCode      string
	CurrentNode      string
	CurrentNodeName  string
	FormValues       []ApprovalFormValue
	Tasks            []ApprovalTask
	Operations       []ApprovalOperation
	DingCreatedAt    *time.Time
	DingFinishedAt   *time.Time
	FetchSource      string
}

// ApprovalEventInput 是 Stream 事件携带的轻量状态。
type ApprovalEventInput struct {
	InstanceID  string
	ProcessCode string
	BizType     string
	EventID     string
	EventType   string
	EventAt     time.Time
	Status      string
	Result      string
	Title       string
}

// ApprovalContractFilter 是合同签订单缓存查询条件。
type ApprovalContractFilter struct {
	ProcessCode string
	Since       *time.Time
	Limit       int
}

// ApprovalSyncState 是全局同步状态（如 Stream 重连补账游标）。
type ApprovalSyncState struct {
	Key       string
	Value     []byte
	UpdatedAt time.Time
}

// ApprovalRefInstance 是业务表中已关联的审批实例引用。
type ApprovalRefInstance struct {
	InstanceID string
	BizType    string
}

// ListApprovalRefs 返回项目/任务/变更表中已记录的审批实例引用。
func (s *Store) ListApprovalRefs(ctx context.Context) ([]ApprovalRefInstance, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT instance_id, biz_type FROM (
			SELECT dt_contract_instance_id AS instance_id, 'contract' AS biz_type
			FROM project WHERE COALESCE(dt_contract_instance_id, '') <> ''
			UNION
			SELECT approval_instance_id AS instance_id,
				CASE task_type_code
					WHEN 'TT01' THEN 'project_plan'
					WHEN 'TT34' THEN 'procurement'
					ELSE 'unknown'
				END AS biz_type
			FROM task WHERE COALESCE(approval_instance_id, '') <> ''
			UNION
			SELECT dingtalk_instance_id AS instance_id, 'change' AS biz_type
			FROM change WHERE COALESCE(dingtalk_instance_id, '') <> ''
		) r
		WHERE instance_id <> ''
		ORDER BY instance_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ApprovalRefInstance{}
	for rows.Next() {
		var r ApprovalRefInstance
		if err := rows.Scan(&r.InstanceID, &r.BizType); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const approvalCacheColumns = `instance_id, process_code, biz_type, title, status, result, business_id,
	originator_user_id, originator_dept_id, project_code, current_node, current_node_name,
	form_values, tasks, operations, ding_created_at, ding_finished_at,
	details_fetched_at, fetched_at, fetch_source, last_event_at, last_event_type, last_event_id,
	refresh_lease_until, refresh_owner, applied_at, apply_error, apply_retry_count, next_retry_at,
	created_at, updated_at`

// FormField 按名称查找表单控件。
func (a *ApprovalCache) FormField(name string) (ApprovalFormValue, bool) {
	if a == nil {
		return ApprovalFormValue{}, false
	}
	for _, f := range a.FormValues {
		if f.Name == name {
			return f, true
		}
	}
	return ApprovalFormValue{}, false
}

// FormValue 按名称取表单值；不存在时返回空串。
func (a *ApprovalCache) FormValue(name string) string {
	if f, ok := a.FormField(name); ok {
		return f.Value
	}
	return ""
}

func normalizeApprovalSaveInput(in ApprovalSaveInput) ApprovalSaveInput {
	if strings.TrimSpace(in.BizType) == "" {
		in.BizType = ApprovalBizUnknown
	}
	if in.FormValues == nil {
		in.FormValues = []ApprovalFormValue{}
	}
	if in.Tasks == nil {
		in.Tasks = []ApprovalTask{}
	}
	if in.Operations == nil {
		in.Operations = []ApprovalOperation{}
	}
	return in
}

func approvalJSONString(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "[]", nil
	}
	return string(raw), nil
}

func decodeApprovalJSON(raw []byte, dest any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

func scanApprovalCache(row pgx.Row) (*ApprovalCache, error) {
	var a ApprovalCache
	var formRaw, tasksRaw, opsRaw []byte
	err := row.Scan(
		&a.InstanceID, &a.ProcessCode, &a.BizType, &a.Title, &a.Status, &a.Result, &a.BusinessID,
		&a.OriginatorUserID, &a.OriginatorDeptID, &a.ProjectCode, &a.CurrentNode, &a.CurrentNodeName,
		&formRaw, &tasksRaw, &opsRaw, &a.DingCreatedAt, &a.DingFinishedAt,
		&a.DetailsFetchedAt, &a.FetchedAt, &a.FetchSource, &a.LastEventAt, &a.LastEventType, &a.LastEventID,
		&a.RefreshLeaseUntil, &a.RefreshOwner, &a.AppliedAt, &a.ApplyError, &a.ApplyRetryCount, &a.NextRetryAt,
		&a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if err := decodeApprovalJSON(formRaw, &a.FormValues); err != nil {
		return nil, err
	}
	if err := decodeApprovalJSON(tasksRaw, &a.Tasks); err != nil {
		return nil, err
	}
	if err := decodeApprovalJSON(opsRaw, &a.Operations); err != nil {
		return nil, err
	}
	if a.FormValues == nil {
		a.FormValues = []ApprovalFormValue{}
	}
	if a.Tasks == nil {
		a.Tasks = []ApprovalTask{}
	}
	if a.Operations == nil {
		a.Operations = []ApprovalOperation{}
	}
	return &a, nil
}

// GetApprovalCache 按实例 ID 读本地快照；不存在返回 nil。
func (s *Store) GetApprovalCache(ctx context.Context, instanceID string) (*ApprovalCache, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+approvalCacheColumns+` FROM approval_cache WHERE instance_id = $1`, instanceID)
	a, err := scanApprovalCache(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

// SaveApprovalStarted 记录本地发起审批后的占位快照，不访问钉钉、不标记为已拉详情。
// 同一实例已存在时保留已有记录（完整快照不会被占位覆盖）。
func (s *Store) SaveApprovalStarted(ctx context.Context, in ApprovalSaveInput) (*ApprovalCache, error) {
	in = normalizeApprovalSaveInput(in)
	if strings.TrimSpace(in.Status) == "" {
		in.Status = ApprovalStatusRunning
	}
	if strings.TrimSpace(in.FetchSource) == "" {
		in.FetchSource = ApprovalFetchStart
	}
	formJSON, err := approvalJSONString(in.FormValues)
	if err != nil {
		return nil, err
	}
	tasksJSON, err := approvalJSONString(in.Tasks)
	if err != nil {
		return nil, err
	}
	opsJSON, err := approvalJSONString(in.Operations)
	if err != nil {
		return nil, err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO approval_cache (
			instance_id, process_code, biz_type, title, status, result, business_id,
			originator_user_id, originator_dept_id, project_code, current_node, current_node_name,
			form_values, tasks, operations, ding_created_at, ding_finished_at, fetch_source
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
			$13::jsonb, $14::jsonb, $15::jsonb, $16, $17, $18
		)
		ON CONFLICT (instance_id) DO NOTHING`,
		in.InstanceID, in.ProcessCode, in.BizType, in.Title, in.Status, in.Result, in.BusinessID,
		in.OriginatorUserID, in.OriginatorDeptID, in.ProjectCode, in.CurrentNode, in.CurrentNodeName,
		formJSON, tasksJSON, opsJSON, in.DingCreatedAt, in.DingFinishedAt, in.FetchSource,
	)
	if err != nil {
		return nil, err
	}
	return s.GetApprovalCache(ctx, in.InstanceID)
}

// SaveApprovalSnapshot 保存一次完整的钉钉审批详情并标记详情已拉取。
func (s *Store) SaveApprovalSnapshot(ctx context.Context, in ApprovalSaveInput) (*ApprovalCache, error) {
	in = normalizeApprovalSaveInput(in)
	formJSON, err := approvalJSONString(in.FormValues)
	if err != nil {
		return nil, err
	}
	tasksJSON, err := approvalJSONString(in.Tasks)
	if err != nil {
		return nil, err
	}
	opsJSON, err := approvalJSONString(in.Operations)
	if err != nil {
		return nil, err
	}
	row := s.pool.QueryRow(ctx, `
		INSERT INTO approval_cache (
			instance_id, process_code, biz_type, title, status, result, business_id,
			originator_user_id, originator_dept_id, project_code, current_node, current_node_name,
			form_values, tasks, operations, ding_created_at, ding_finished_at,
			details_fetched_at, fetched_at, fetch_source
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
			$13::jsonb, $14::jsonb, $15::jsonb, $16, $17,
			now(), now(), $18::varchar
		)
		ON CONFLICT (instance_id) DO UPDATE SET
			process_code = EXCLUDED.process_code,
			biz_type = EXCLUDED.biz_type,
			title = EXCLUDED.title,
			status = EXCLUDED.status,
			result = EXCLUDED.result,
			business_id = EXCLUDED.business_id,
			originator_user_id = EXCLUDED.originator_user_id,
			originator_dept_id = EXCLUDED.originator_dept_id,
			project_code = EXCLUDED.project_code,
			current_node = EXCLUDED.current_node,
			current_node_name = EXCLUDED.current_node_name,
			form_values = EXCLUDED.form_values,
			tasks = EXCLUDED.tasks,
			operations = EXCLUDED.operations,
			ding_created_at = COALESCE(EXCLUDED.ding_created_at, approval_cache.ding_created_at),
			ding_finished_at = COALESCE(EXCLUDED.ding_finished_at, approval_cache.ding_finished_at),
			details_fetched_at = now(),
			fetched_at = now(),
			fetch_source = EXCLUDED.fetch_source,
			updated_at = now()
		RETURNING `+approvalCacheColumns,
		in.InstanceID, in.ProcessCode, in.BizType, in.Title, in.Status, in.Result, in.BusinessID,
		in.OriginatorUserID, in.OriginatorDeptID, in.ProjectCode, in.CurrentNode, in.CurrentNodeName,
		formJSON, tasksJSON, opsJSON, in.DingCreatedAt, in.DingFinishedAt, in.FetchSource,
	)
	return scanApprovalCache(row)
}

// RecordApprovalEvent 记录 Stream 事件元数据；缓存不存在时创建占位行。
func (s *Store) RecordApprovalEvent(ctx context.Context, in ApprovalEventInput) (*ApprovalCache, error) {
	if strings.TrimSpace(in.BizType) == "" {
		in.BizType = ApprovalBizUnknown
	}
	if in.EventAt.IsZero() {
		in.EventAt = time.Now()
	}
	row := s.pool.QueryRow(ctx, `
		INSERT INTO approval_cache (
			instance_id, process_code, biz_type, title, status, result,
			last_event_at, last_event_type, last_event_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (instance_id) DO UPDATE SET
			process_code = CASE WHEN approval_cache.process_code = '' THEN EXCLUDED.process_code ELSE approval_cache.process_code END,
			biz_type = CASE WHEN approval_cache.biz_type = 'unknown' THEN EXCLUDED.biz_type ELSE approval_cache.biz_type END,
			title = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE approval_cache.title END,
			status = CASE WHEN EXCLUDED.status <> '' THEN EXCLUDED.status ELSE approval_cache.status END,
			result = CASE WHEN EXCLUDED.result <> '' THEN EXCLUDED.result ELSE approval_cache.result END,
			last_event_at = EXCLUDED.last_event_at,
			last_event_type = EXCLUDED.last_event_type,
			last_event_id = CASE WHEN EXCLUDED.last_event_id <> '' THEN EXCLUDED.last_event_id ELSE approval_cache.last_event_id END,
			updated_at = now()
		RETURNING `+approvalCacheColumns,
		in.InstanceID, in.ProcessCode, in.BizType, in.Title, in.Status, in.Result,
		in.EventAt, in.EventType, in.EventID,
	)
	return scanApprovalCache(row)
}

// ListContractApprovals 查询本地缓存的合同签订单，供项目代号下拉使用。
func (s *Store) ListContractApprovals(ctx context.Context, f ApprovalContractFilter) ([]ApprovalCache, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 1000
	}
	if limit > 2000 {
		limit = 2000
	}
	rows, err := s.pool.Query(ctx, `SELECT `+approvalCacheColumns+`
		FROM approval_cache
		WHERE biz_type = $1
		  AND project_code <> ''
		  AND ($2 = '' OR process_code = $2)
		  AND ($3::timestamptz IS NULL OR ding_created_at >= $3)
		ORDER BY project_code, instance_id
		LIMIT $4`, ApprovalBizContract, strings.TrimSpace(f.ProcessCode), f.Since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ApprovalCache{}
	for rows.Next() {
		a, err := scanApprovalCache(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ClaimApprovalRefresh 抢占某实例的刷新租约；租约过期后可被其他进程抢占。
func (s *Store) ClaimApprovalRefresh(ctx context.Context, instanceID, owner string, lease time.Duration) (bool, error) {
	if lease <= 0 {
		lease = 30 * time.Second
	}
	secs := int(math.Ceil(lease.Seconds()))
	if secs < 1 {
		secs = 1
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE approval_cache
		SET refresh_owner = $2,
		    refresh_lease_until = now() + ($3::int * interval '1 second'),
		    updated_at = now()
		WHERE instance_id = $1
		  AND (refresh_lease_until IS NULL OR refresh_lease_until < now() OR refresh_owner = $2)`,
		instanceID, owner, secs)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ReleaseApprovalRefresh 释放刷新租约；owner 为空时强制释放。
func (s *Store) ReleaseApprovalRefresh(ctx context.Context, instanceID, owner string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE approval_cache
		SET refresh_lease_until = NULL, refresh_owner = '', updated_at = now()
		WHERE instance_id = $1 AND ($2 = '' OR refresh_owner = $2)`,
		instanceID, owner)
	return err
}

// MarkApprovalApplied 标记缓存快照已成功应用到业务表。
func (s *Store) MarkApprovalApplied(ctx context.Context, instanceID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE approval_cache
		SET applied_at = now(), apply_error = '', apply_retry_count = 0, next_retry_at = NULL, updated_at = now()
		WHERE instance_id = $1`, instanceID)
	return err
}

// MarkApprovalApplyError 记录业务应用失败及重试时间；retryAfter<=0 时不设置下次重试时间。
func (s *Store) MarkApprovalApplyError(ctx context.Context, instanceID, errMsg string, retryAfter time.Duration) error {
	secs := 0
	if retryAfter > 0 {
		secs = int(math.Ceil(retryAfter.Seconds()))
		if secs < 1 {
			secs = 1
		}
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE approval_cache
		SET apply_error = $2,
		    apply_retry_count = apply_retry_count + 1,
		    next_retry_at = CASE WHEN $3::int <= 0 THEN NULL ELSE now() + ($3::int * interval '1 second') END,
		    updated_at = now()
		WHERE instance_id = $1`, instanceID, truncateText(errMsg, 1000), secs)
	return err
}

// GetApprovalSyncState 读全局审批同步状态；不存在返回 nil。
func (s *Store) GetApprovalSyncState(ctx context.Context, key string) (*ApprovalSyncState, error) {
	var st ApprovalSyncState
	var value []byte
	err := s.pool.QueryRow(ctx, `
		SELECT key, value, updated_at FROM approval_sync_state WHERE key = $1`, key).
		Scan(&st.Key, &value, &st.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st.Value = value
	return &st, nil
}

// SetApprovalSyncState 写全局审批同步状态，value 会序列化为 JSONB。
func (s *Store) SetApprovalSyncState(ctx context.Context, key string, value any) error {
	var raw []byte
	switch v := value.(type) {
	case nil:
		raw = []byte("{}")
	case []byte:
		raw = v
	case json.RawMessage:
		raw = []byte(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		raw = b
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO approval_sync_state (key, value, updated_at)
		VALUES ($1, $2::jsonb, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
		key, string(raw))
	return err
}

package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrTaskVoided 已废弃任务不允许再开始执行 / 完成 / 改状态。
var ErrTaskVoided = errors.New("任务已废弃")

// DependencyImpactTask 受前置依赖变更影响的任务。
type DependencyImpactTask struct {
	TaskID      string `json:"task_id"`
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	Name        string `json:"name"`
	Stage       string `json:"stage"`
	Status      string `json:"status"`
	OwnerName   string `json:"owner_name"`
	Attempt     int    `json:"attempt"`
	HasOutput   bool   `json:"has_output"`
	// Running 表示有未结束的执行（排队 / 运行中 / 等待输入），确认后会先中止再废弃。
	Running bool `json:"running"`
}

// DependencyImpact 前置依赖变更影响清单。
type DependencyImpact struct {
	// StopAndVoid 需要先停止执行再废弃的任务。
	StopAndVoid []DependencyImpactTask `json:"stop_and_void"`
	// Void 直接废弃的任务。
	Void []DependencyImpactTask `json:"void"`
	// Untouched 新依赖在该项目已经满足、不受影响的任务。
	Untouched []DependencyImpactTask `json:"untouched"`
	// Fingerprint 清单指纹，提交时用于乐观校验（清单变了要重新确认）。
	Fingerprint string `json:"fingerprint"`
}

// PreviewDependencyChange 计算把任务类型的前置依赖改成 newDeps 后的影响清单。
// 只读，不落任何变更。
func (s *Store) PreviewDependencyChange(ctx context.Context, code string, newDeps []string) (*DependencyImpact, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.project_id, p.name, t.name, COALESCE(t.stage, ''), t.status,
		       COALESCE(u.name, ''), COALESCE(t.attempt_count, 0),
		       EXISTS (SELECT 1 FROM task_artifact a WHERE a.task_id = t.id),
		       EXISTS (SELECT 1 FROM run r
		               WHERE r.task_id = t.id
		                 AND ((r.finished_at IS NULL AND r.status IN ('排队', '运行中'))
		                      OR r.status = '等待输入'))
		FROM task t
		JOIN project p ON p.id = t.project_id
		LEFT JOIN app_user u ON u.id = t.owner_id
		WHERE t.task_type_code = $1 AND t.status <> '已废弃' AND p.deleted_at IS NULL
		ORDER BY p.name, t.created_at`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	impact := &DependencyImpact{
		StopAndVoid: make([]DependencyImpactTask, 0),
		Void:        make([]DependencyImpactTask, 0),
		Untouched:   make([]DependencyImpactTask, 0),
	}
	// 每个项目只需判断一次「新依赖是否已满足」。
	depSatisfied := map[string]bool{}
	for rows.Next() {
		var t DependencyImpactTask
		if err := rows.Scan(&t.TaskID, &t.ProjectID, &t.ProjectName, &t.Name, &t.Stage, &t.Status,
			&t.OwnerName, &t.Attempt, &t.HasOutput, &t.Running); err != nil {
			return nil, err
		}
		ok, seen := depSatisfied[t.ProjectID]
		if !seen {
			ok, err = s.depsSatisfiedInProject(ctx, t.ProjectID, newDeps)
			if err != nil {
				return nil, err
			}
			depSatisfied[t.ProjectID] = ok
		}
		if ok {
			impact.Untouched = append(impact.Untouched, t)
			continue
		}
		if t.Running {
			impact.StopAndVoid = append(impact.StopAndVoid, t)
		} else {
			impact.Void = append(impact.Void, t)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	impact.Fingerprint = impactFingerprint(code, newDeps, impact)
	return impact, nil
}

// depsSatisfiedInProject 新前置依赖在该项目是否全部满足（依赖类型的任务已完成且有产出）。
func (s *Store) depsSatisfiedInProject(ctx context.Context, projectID string, deps []string) (bool, error) {
	for _, dep := range deps {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		ok, err := s.HasCompletedTaskType(ctx, projectID, dep)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func impactFingerprint(code string, deps []string, impact *DependencyImpact) string {
	ids := make([]string, 0, len(impact.StopAndVoid)+len(impact.Void))
	for _, t := range impact.StopAndVoid {
		ids = append(ids, "s:"+t.TaskID+":"+t.Status)
	}
	for _, t := range impact.Void {
		ids = append(ids, "v:"+t.TaskID+":"+t.Status)
	}
	sort.Strings(ids)
	d := append([]string{}, deps...)
	sort.Strings(d)
	payload, _ := json.Marshal([]any{code, d, ids})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// VoidTaskRow 废弃结果，用于补事件与通知。
type VoidTaskRow struct {
	ID        string
	ProjectID string
	OwnerID   string
	Name      string
	Attempt   int
	Stopped   bool
}

// VoidTasks 中止受影响任务的在途执行并置为「已废弃」，写入废弃原因。
// 一个事务内完成：中止 run → 关闭待补充输入 → 取消排队中的聊天任务 → 废弃任务。
func (s *Store) VoidTasks(ctx context.Context, taskIDs []string, reason string) ([]VoidTaskRow, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 0) 先记下哪些任务有在途执行（用于回执和事件区分「停止并废弃」）
	runningIDs := map[string]bool{}
	runRows, err := tx.Query(ctx, `
		SELECT DISTINCT task_id FROM run
		WHERE task_id = ANY($1)
		  AND ((finished_at IS NULL AND status IN ('排队', '运行中'))
		       OR status = '等待输入')`, taskIDs)
	if err != nil {
		return nil, err
	}
	for runRows.Next() {
		var id string
		if err := runRows.Scan(&id); err != nil {
			runRows.Close()
			return nil, err
		}
		runningIDs[id] = true
	}
	runRows.Close()
	if err := runRows.Err(); err != nil {
		return nil, err
	}

	// 1) 中止在途执行：run 置「取消」并结束，释放同一任务只允许一条活跃执行的约束
	if _, err := tx.Exec(ctx, `
		UPDATE run SET status = '取消', error = $2, finished_at = now(), heartbeat_at = NULL
		WHERE task_id = ANY($1)
		  AND ((finished_at IS NULL AND status IN ('排队', '运行中'))
		       OR status = '等待输入')`, taskIDs, truncateText(reason, 500)); err != nil {
		return nil, err
	}

	// 2) 关闭仍挂着的技能输入请求（否则该任务会一直显示「待补充」）
	if _, err := tx.Exec(ctx, `
		UPDATE task_skill_input_request SET status = '已关闭'
		WHERE task_id = ANY($1) AND status = '待补充'`, taskIDs); err != nil {
		return nil, err
	}

	// 3) 取消排队 / 执行中的聊天任务
	if _, err := tx.Exec(ctx, `
		UPDATE task_chat_job SET status = '失败', error = $2, finished_at = now()
		WHERE task_id = ANY($1) AND finished_at IS NULL
		  AND status IN ('排队', '运行中')`, taskIDs, truncateText(reason, 500)); err != nil {
		return nil, err
	}

	// 4) 置为已废弃并清理执行态
	rows, err := tx.Query(ctx, `
		UPDATE task SET status = '已废弃', void_reason = $2,
			agent_state = '', input_request_id = NULL, restart_requested_at = NULL,
			review_status = '', executor_claimed_at = NULL, executor_error = '', updated_at = now()
		WHERE id = ANY($1) AND status <> '已废弃'
		RETURNING id, project_id, COALESCE(owner_id, ''), name, COALESCE(attempt_count, 0)`,
		taskIDs, truncateText(reason, 1000))
	if err != nil {
		return nil, err
	}
	out := make([]VoidTaskRow, 0, len(taskIDs))
	for rows.Next() {
		var r VoidTaskRow
		if err := rows.Scan(&r.ID, &r.ProjectID, &r.OwnerID, &r.Name, &r.Attempt); err != nil {
			rows.Close()
			return nil, err
		}
		r.Stopped = runningIDs[r.ID]
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, r := range out {
		if err := s.enqueueOATaskStatusTx(ctx, tx, r.ID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// ReleaseConsumedProposalKey 释放已被消费的跨阶段提案幂等键。
// 幂等键 proposal:cross_stage_issue:<项目>:<任务类型> 全局唯一且不随状态释放，
// 提案执行过（已执行）或执行失败后，同一项目同一类型再也建不出新提案；
// 而任务被废弃后正需要既有流程再出一轮提案，这里把旧键改写成带轮次的键，
// 旧行保留（审计可查），新提案照常走“出提案 → 项目经理确认 → 下发”。
// 已拒绝的提案不释放：尊重项目经理的决定。
func (s *Store) ReleaseConsumedProposalKey(ctx context.Context, key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	newKey := key + ":round:" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	if len(newKey) > 120 {
		newKey = key[:100] + ":round:" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE decision SET idempotency_key = $2
		WHERE idempotency_key = $1 AND status IN ('已执行', '失败')`, key, newKey)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ExecutionCancelled 判断任务是否已被中止（依赖变更废弃），runner 轮询后取消本地执行上下文。
func (s *Store) ExecutionCancelled(ctx context.Context, taskID string) (bool, error) {
	var cancelled bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM task WHERE id = $1 AND status = '已废弃'
		) OR EXISTS (
			SELECT 1 FROM run WHERE task_id = $1 AND status = '取消'
		)`, taskID).Scan(&cancelled)
	if err != nil && err != pgx.ErrNoRows {
		return false, err
	}
	return cancelled, nil
}

// VoidTasksReason 生成废弃原因文案。
func VoidTasksReason(depCodes map[string]string, newDeps []string) string {
	names := make([]string, 0, len(newDeps))
	for _, code := range newDeps {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if name, ok := depCodes[code]; ok && name != "" {
			names = append(names, fmt.Sprintf("%s（%s）", code, name))
		} else {
			names = append(names, code)
		}
	}
	if len(names) == 0 {
		return "前置依赖已变更，任务已废弃"
	}
	return fmt.Sprintf("前置依赖变更为 %s，原任务已废弃；依赖满足后按既有流程重新下发", strings.Join(names, "、"))
}

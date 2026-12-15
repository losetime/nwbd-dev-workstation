package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// TaskPackage 是编码/自测试任务的开发任务包：一个模块一行。
type TaskPackage struct {
	ID                string
	TaskID            string
	Seq               int
	ModuleName        string
	ModulePath        string
	Scope             json.RawMessage
	Requirements      json.RawMessage
	Design            json.RawMessage
	Stack             json.RawMessage
	Steps             json.RawMessage
	Acceptance        json.RawMessage
	Status            string
	StatusDescription string
	StatusUpdatedAt   time.Time
	CreatedBy         string
	CreatedByName     string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// TaskPackageStatuses 任务包允许的状态。
var TaskPackageStatuses = []string{"待执行", "执行中", "已完成"}

// CodingTaskTypeCodes 编码类任务：默认人工执行，由本地 devagent 或人工完成。
var CodingTaskTypeCodes = map[string]bool{
	"TT18": true, // 编码
	"TT19": true, // 自测试
}

// IsCodingTaskType 判断是否编码/自测试任务。
func IsCodingTaskType(code string) bool {
	return CodingTaskTypeCodes[strings.TrimSpace(code)]
}

const taskPackageColumns = `p.id, p.task_id, p.seq, p.module_name, COALESCE(p.module_path, ''),
	p.scope, p.requirements, p.design, p.stack, p.steps, p.acceptance, p.status,
	p.status_description, COALESCE(p.status_updated_at, p.updated_at),
	COALESCE(p.created_by, ''), COALESCE(u.name, ''), p.created_at, p.updated_at`

func scanTaskPackage(row pgx.Row) (*TaskPackage, error) {
	var p TaskPackage
	var scope, requirements, design, stack, steps, acceptance []byte
	err := row.Scan(&p.ID, &p.TaskID, &p.Seq, &p.ModuleName, &p.ModulePath,
		&scope, &requirements, &design, &stack, &steps, &acceptance, &p.Status,
		&p.StatusDescription, &p.StatusUpdatedAt,
		&p.CreatedBy, &p.CreatedByName, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Scope = jsonRaw(scope, "{}")
	p.Requirements = jsonRaw(requirements, "[]")
	p.Design = jsonRaw(design, "[]")
	p.Stack = jsonRaw(stack, "{}")
	p.Steps = jsonRaw(steps, "[]")
	p.Acceptance = jsonRaw(acceptance, "[]")
	return &p, nil
}

func jsonRaw(raw []byte, fallback string) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(fallback)
	}
	return json.RawMessage(raw)
}

// ListTaskPackages 列出任务的开发任务包。
func (s *Store) ListTaskPackages(ctx context.Context, taskID string) ([]TaskPackage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+taskPackageColumns+`
		FROM task_package p LEFT JOIN app_user u ON u.id = p.created_by
		WHERE p.task_id = $1
		ORDER BY p.seq, p.created_at`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TaskPackage, 0, 8)
	for rows.Next() {
		p, err := scanTaskPackage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// GetTaskPackage 取一个任务包。
func (s *Store) GetTaskPackage(ctx context.Context, taskID, packageID string) (*TaskPackage, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+taskPackageColumns+`
		FROM task_package p LEFT JOIN app_user u ON u.id = p.created_by
		WHERE p.id = $1 AND p.task_id = $2`, packageID, taskID)
	return scanTaskPackage(row)
}

// TaskPackageInput 新建任务包。
type TaskPackageInput struct {
	TaskID       string
	Seq          int
	ModuleName   string
	ModulePath   string
	Scope        []byte
	Requirements []byte
	Design       []byte
	Stack        []byte
	Steps        []byte
	Acceptance   []byte
	Status       string
	CreatedBy    string
}

// CreateTaskPackage 新增一个任务包。
func (s *Store) CreateTaskPackage(ctx context.Context, in TaskPackageInput) (*TaskPackage, error) {
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "待执行"
	}
	id := NewID()
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO task_package (
			id, task_id, seq, module_name, module_path, scope, requirements, design,
			stack, steps, acceptance, status, created_by
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8::jsonb, $9::jsonb,
		          $10::jsonb, $11::jsonb, $12, NULLIF($13, ''))`,
		id, in.TaskID, in.Seq, in.ModuleName, in.ModulePath,
		jsonText(in.Scope, "{}"), jsonText(in.Requirements, "[]"), jsonText(in.Design, "[]"),
		jsonText(in.Stack, "{}"), jsonText(in.Steps, "[]"), jsonText(in.Acceptance, "[]"),
		status, in.CreatedBy); err != nil {
		return nil, err
	}
	return s.GetTaskPackage(ctx, in.TaskID, id)
}

// TaskPackagePatch 更新任务包字段；nil 表示不改。
type TaskPackagePatch struct {
	ModuleName        *string
	ModulePath        *string
	Scope             []byte
	Requirements      []byte
	Design            []byte
	Stack             []byte
	Steps             []byte
	Acceptance        []byte
	Status            *string
	StatusDescription *string
}

// UpdateTaskPackage 更新任务包。
func (s *Store) UpdateTaskPackage(ctx context.Context, taskID, packageID string, patch TaskPackagePatch) (*TaskPackage, error) {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_package SET
			module_name = COALESCE($3, module_name),
			module_path = COALESCE($4, module_path),
			scope = COALESCE($5::jsonb, scope),
			requirements = COALESCE($6::jsonb, requirements),
			design = COALESCE($7::jsonb, design),
			stack = COALESCE($8::jsonb, stack),
			steps = COALESCE($9::jsonb, steps),
			acceptance = COALESCE($10::jsonb, acceptance),
			status = COALESCE($11, status),
			status_description = COALESCE($12, status_description),
			status_updated_at = CASE WHEN $11 IS NOT NULL OR $12 IS NOT NULL THEN now() ELSE status_updated_at END,
			updated_at = now()
		WHERE id = $1 AND task_id = $2`,
		packageID, taskID,
		patch.ModuleName, patch.ModulePath,
		jsonNullable(patch.Scope), jsonNullable(patch.Requirements), jsonNullable(patch.Design),
		jsonNullable(patch.Stack), jsonNullable(patch.Steps), jsonNullable(patch.Acceptance),
		patch.Status, patch.StatusDescription)
	if err != nil {
		return nil, err
	}
	return s.GetTaskPackage(ctx, taskID, packageID)
}

// DeleteTaskPackage 删除任务包。
func (s *Store) DeleteTaskPackage(ctx context.Context, taskID, packageID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM task_package WHERE id = $1 AND task_id = $2`, packageID, taskID)
	return err
}

// DeleteTaskPackages 删除任务下全部任务包（重新拆解时用）。
func (s *Store) DeleteTaskPackages(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM task_package WHERE task_id = $1`, taskID)
	return err
}

// TaskPackageStats 统计任务包数量与已完成数。
func (s *Store) TaskPackageStats(ctx context.Context, taskID string) (total, completed int, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE status = '已完成')
		FROM task_package WHERE task_id = $1`, taskID).Scan(&total, &completed)
	return total, completed, err
}

// NextTaskPackageSeq 取下一个排序号。
func (s *Store) NextTaskPackageSeq(ctx context.Context, taskID string) (int, error) {
	var seq int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM task_package WHERE task_id = $1`, taskID).Scan(&seq)
	return seq, err
}

// ProjectTaskIDsByType 按任务类型查项目内任务（最近更新的在前）。
func (s *Store) ProjectTaskIDsByType(ctx context.Context, projectID string, codes []string) ([]string, error) {
	if len(codes) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM task
		WHERE project_id = $1 AND task_type_code = ANY($2)
		ORDER BY updated_at DESC`, projectID, codes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 4)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func jsonText(raw []byte, fallback string) string {
	if len(raw) == 0 {
		return fallback
	}
	return string(raw)
}

func jsonNullable(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

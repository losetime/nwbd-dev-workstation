package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProjectPlan 是项目的策划书（来源：「项目策划」任务的 docx 产出）。
type ProjectPlan struct {
	ProjectID    string
	TaskID       string
	FileName     string
	ContentType  string
	SizeBytes    int64
	Parsed       []byte
	ParseError   string
	FilePath     string
	UploadedBy   string
	UploaderName string
	UploadedAt   time.Time
	AppliedAt    *time.Time
}

// ProjectPlanInput 是上传策划书时写入的内容。
type ProjectPlanInput struct {
	ProjectID   string
	TaskID      string
	FileName    string
	ContentType string
	SizeBytes   int64
	Content     []byte
	Parsed      []byte
	ParseError  string
	FilePath    string
	UploadedBy  string
}

const projectPlanColumns = `p.project_id, COALESCE(p.task_id, ''), p.file_name,
	COALESCE(p.content_type, ''), p.size_bytes, p.parsed, COALESCE(p.parse_error, ''),
	COALESCE(p.file_path, ''), COALESCE(p.uploaded_by, ''), COALESCE(u.name, ''),
	p.uploaded_at, p.applied_at`

// SaveProjectPlan 保存/覆盖项目的策划书（一个项目一份，重传覆盖）。
func (s *Store) SaveProjectPlan(ctx context.Context, in ProjectPlanInput) error {
	parsed := in.Parsed
	if len(parsed) == 0 {
		parsed = []byte("{}")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO project_plan (project_id, task_id, file_name, content_type, size_bytes, content,
			parsed, parse_error, file_path, uploaded_by, uploaded_at, updated_at, applied_at)
		VALUES ($1, NULLIF($2, ''), $3, NULLIF($4, ''), $5, $6, $7::jsonb, $8, NULLIF($9, ''), NULLIF($10, ''), now(), now(), NULL)
		ON CONFLICT (project_id) DO UPDATE SET
			task_id = EXCLUDED.task_id,
			file_name = EXCLUDED.file_name,
			content_type = EXCLUDED.content_type,
			size_bytes = EXCLUDED.size_bytes,
			content = EXCLUDED.content,
			parsed = EXCLUDED.parsed,
			parse_error = EXCLUDED.parse_error,
			file_path = EXCLUDED.file_path,
			uploaded_by = EXCLUDED.uploaded_by,
			uploaded_at = now(),
			updated_at = now(),
			applied_at = NULL`,
		in.ProjectID, in.TaskID, in.FileName, in.ContentType, in.SizeBytes, in.Content,
		string(parsed), in.ParseError, in.FilePath, in.UploadedBy)
	return err
}

// GetProjectPlan 取项目策划书（不含文件原文）。
// GetProjectPlanContent 取平台存储的策划书原文（已归档到 Nextcloud 时为空）。
func (s *Store) GetProjectPlanContent(ctx context.Context, projectID string) ([]byte, error) {
	var content []byte
	err := s.pool.QueryRow(ctx, `SELECT content FROM project_plan WHERE project_id = $1`, projectID).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return content, err
}

func (s *Store) GetProjectPlan(ctx context.Context, projectID string) (*ProjectPlan, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+projectPlanColumns+`
		FROM project_plan p LEFT JOIN app_user u ON u.id = p.uploaded_by
		WHERE p.project_id = $1`, projectID)
	var p ProjectPlan
	err := row.Scan(&p.ProjectID, &p.TaskID, &p.FileName, &p.ContentType, &p.SizeBytes,
		&p.Parsed, &p.ParseError, &p.FilePath, &p.UploadedBy, &p.UploaderName,
		&p.UploadedAt, &p.AppliedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ProjectPlanFile 是策划书原文。
type ProjectPlanFile struct {
	FileName    string
	ContentType string
	SizeBytes   int64
	Content     []byte
	FilePath    string
}

// GetProjectPlanFile 取策划书原文（下载用）。
func (s *Store) GetProjectPlanFile(ctx context.Context, projectID string) (*ProjectPlanFile, error) {
	var f ProjectPlanFile
	err := s.pool.QueryRow(ctx, `
		SELECT file_name, COALESCE(content_type, ''), size_bytes, content, COALESCE(file_path, '')
		FROM project_plan WHERE project_id = $1`, projectID).
		Scan(&f.FileName, &f.ContentType, &f.SizeBytes, &f.Content, &f.FilePath)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// PlanTask 是项目上的「项目策划」任务（附件状态跟着它走）。
type PlanTask struct {
	ID     string
	Status string
}

// ProjectPlanTask 取项目最近一条「项目策划」任务。
func (s *Store) ProjectPlanTask(ctx context.Context, projectID string) (*PlanTask, error) {
	var t PlanTask
	err := s.pool.QueryRow(ctx, `
		SELECT id, status FROM task
		WHERE project_id = $1 AND (task_type_code = 'TT01' OR name = '项目策划')
		ORDER BY created_at DESC LIMIT 1`, projectID).Scan(&t.ID, &t.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// PlanRisk 是从项目策划书风险识别表提取的一条风险。
type PlanRisk struct {
	Title       string
	Description string
	Type        string
	Level       string
	Impact      string
	Action      string
	SourceKey   string
}

// ProjectPlanApply 是策划书解析结果要写回项目的内容。
type ProjectPlanApply struct {
	Budget      *float64
	LaborBudget *float64
	PlanStart   *time.Time
	PlanEnd     *time.Time
	// Milestones: 阶段名 → 计划完成日
	Milestones map[string]time.Time
	// Risks 是策划书「项目风险识别」表里识别到的风险。
	Risks []PlanRisk
}

// ApplyProjectPlan 把策划书内容写回项目与阶段计划；返回更新的阶段数。
func (s *Store) ApplyProjectPlan(ctx context.Context, projectID string, in ProjectPlanApply) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		UPDATE project SET
			budget = COALESCE($2, budget),
			labor_budget = COALESCE($3, labor_budget),
			plan_start = COALESCE($4, plan_start),
			plan_end = COALESCE($5, plan_end),
			updated_at = now()
		WHERE id = $1`, projectID, in.Budget, in.LaborBudget, in.PlanStart, in.PlanEnd); err != nil {
		return 0, err
	}

	updated := 0
	for stage, due := range in.Milestones {
		tag, err := tx.Exec(ctx, `
			UPDATE milestone SET plan_due = $3, updated_at = now()
			WHERE project_id = $1 AND stage = $2 AND NOT locked`, projectID, stage, due)
		if err != nil {
			return 0, err
		}
		updated += int(tag.RowsAffected())
	}

	if len(in.Risks) > 0 {
		var seq int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(MAX(CAST(substr(code, 6) AS INTEGER)), 0)
			FROM risk WHERE code ~ '^RISK-[0-9]+$'`).Scan(&seq); err != nil {
			return 0, err
		}
		for _, risk := range in.Risks {
			title := strings.TrimSpace(risk.Title)
			if title == "" {
				continue
			}
			level := strings.TrimSpace(risk.Level)
			if level == "" {
				level = "中"
			}
			key := strings.TrimSpace(risk.SourceKey)
			if key == "" {
				key = riskSourceKey(risk)
			}
			seq++
			tag, err := tx.Exec(ctx, `
				INSERT INTO risk (id, code, project_id, title, description, type, level, impact, action,
					status, raised_by, identified_on, source, source_key)
				VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, NULLIF($8, ''), NULLIF($9, ''),
					'监控中', NULL, CURRENT_DATE, 'plan', $10)
				ON CONFLICT DO NOTHING`,
				NewID(), fmt.Sprintf("RISK-%04d", seq), projectID, title,
				strings.TrimSpace(risk.Description), normalizeRiskType(risk.Type), level,
				strings.TrimSpace(risk.Impact), strings.TrimSpace(risk.Action), key)
			if err != nil {
				return 0, err
			}
			if tag.RowsAffected() == 0 {
				seq--
			}
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE project_plan SET applied_at = now(), updated_at = now()
		WHERE project_id = $1`, projectID); err != nil {
		return 0, err
	}
	return updated, tx.Commit(ctx)
}

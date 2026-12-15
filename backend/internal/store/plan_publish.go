package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"nwbd-dev-workstation/internal/plandoc"
)

// PlanApplyFromDoc 把策划书解析结果转换成项目回填数据。
func PlanApplyFromDoc(doc plandoc.Document) ProjectPlanApply {
	apply := ProjectPlanApply{Milestones: map[string]time.Time{}}
	var earliest, latest time.Time
	for _, row := range doc.Schedule {
		stage := strings.TrimSpace(row.Stage)
		if stage == "" {
			continue
		}
		if start, ok := parsePlanDate(row.Start); ok {
			if earliest.IsZero() || start.Before(earliest) {
				earliest = start
			}
			if latest.IsZero() || start.After(latest) {
				latest = start
			}
		}
		if end, ok := parsePlanDate(row.End); ok {
			apply.Milestones[stage] = end
			if latest.IsZero() || end.After(latest) {
				latest = end
			}
		}
	}
	if !earliest.IsZero() {
		apply.PlanStart = &earliest
	}
	if !latest.IsZero() {
		apply.PlanEnd = &latest
	}

	total, labor, hasAmount := 0.0, 0.0, false
	for _, row := range doc.Budget {
		if strings.Contains(row.Item, "合计") {
			continue
		}
		amount, ok := parsePlanAmount(row.Amount)
		if !ok {
			continue
		}
		hasAmount = true
		total += amount
		if strings.Contains(row.Item, "直接人工") {
			labor += amount
		}
	}
	if hasAmount {
		apply.Budget = planWan(total)
		if labor > 0 {
			apply.LaborBudget = planWan(labor)
		}
	}

	for _, row := range doc.Risks {
		desc := strings.TrimSpace(row.Description)
		if desc == "" {
			continue
		}
		description := desc
		if note := strings.TrimSpace(row.Note); note != "" {
			description += "\n备注：" + note
		}
		risk := PlanRisk{
			Title:       desc,
			Description: description,
			Type:        normalizeRiskType(row.Type),
			Level:       "中",
			Action:      strings.TrimSpace(row.Solution),
		}
		risk.SourceKey = riskSourceKey(risk)
		apply.Risks = append(apply.Risks, risk)
	}
	return apply
}

// normalizeRiskType 把策划书风险类型归一到风险管理枚举，无法识别时归「其他」。
func normalizeRiskType(raw string) string {
	s := strings.TrimSpace(raw)
	for _, t := range []string{"资源", "进度", "经费", "客户", "技术"} {
		if strings.Contains(s, t) {
			return t
		}
	}
	return "其他"
}

// riskSourceKey 生成策划风险的内容指纹，用于重复回填时去重。
func riskSourceKey(r PlanRisk) string {
	raw := strings.Join([]string{
		normalizeRiskType(r.Type),
		strings.TrimSpace(r.Title),
		strings.TrimSpace(r.Description),
		strings.TrimSpace(r.Action),
		strings.TrimSpace(r.Impact),
	}, "\x00")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func parsePlanDate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "*") {
		return time.Time{}, false
	}
	if i := strings.IndexAny(s, " \t"); i > 0 {
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "年", "-")
	s = strings.ReplaceAll(s, "月", "-")
	s = strings.ReplaceAll(s, "日", "")
	s = strings.ReplaceAll(s, ".", "-")
	s = strings.ReplaceAll(s, "/", "-")
	for _, layout := range []string{"2006-1-2", "2006-01-02"} {
		if value, err := time.Parse(layout, s); err == nil {
			return value, true
		}
	}
	return time.Time{}, false
}

func parsePlanAmount(raw string) (float64, bool) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, ",", ""))
	if s == "" || strings.Contains(s, "待定") || strings.Contains(s, "*") {
		return 0, false
	}
	multiplier := 1.0
	if strings.Contains(s, "万") {
		multiplier = 10000
		s = strings.TrimSuffix(s, "万")
	}
	s = strings.TrimSuffix(s, "元")
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v * multiplier, true
}

func planWan(yuan float64) *float64 {
	v := float64(int64(yuan/10000*100+0.5)) / 100
	return &v
}

// SavePublishedPlan 保存已归档的策划书；内容不再留本地，下载走 Nextcloud。
func (s *Store) SavePublishedPlan(
	ctx context.Context, projectID, taskID, fileName, contentType string,
	size int64, parsed []byte, filePath, uploadedBy string,
) error {
	if len(parsed) == 0 {
		parsed = []byte("{}")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO project_plan (project_id, task_id, file_name, content_type, size_bytes,
			content, parsed, file_path, uploaded_by)
		VALUES ($1, NULLIF($2,''), $3, $4, $5, ''::bytea, $6::jsonb, NULLIF($7,''), NULLIF($8,''))
		ON CONFLICT (project_id) DO UPDATE SET
			task_id = EXCLUDED.task_id, file_name = EXCLUDED.file_name,
			content_type = EXCLUDED.content_type, size_bytes = EXCLUDED.size_bytes,
			content = ''::bytea, parsed = EXCLUDED.parsed, parse_error = '',
			file_path = EXCLUDED.file_path,
			uploaded_by = EXCLUDED.uploaded_by,
			uploaded_at = now(), updated_at = now()`,
		projectID, taskID, fileName, contentType, size, string(parsed), filePath, uploadedBy)
	return err
}

// SetArtifactFilePath 产出归档到 Nextcloud 后回写相对路径。
func (s *Store) SetArtifactFilePath(ctx context.Context, artifactID, filePath, folder string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task_artifact SET file_path = $2, folder = $3 WHERE id = $1`, artifactID, filePath, folder)
	return err
}

// DeleteArtifactBlob 删除本地暂存文件，保留产出元数据。
func (s *Store) DeleteArtifactBlob(ctx context.Context, artifactID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM task_artifact_blob WHERE artifact_id = $1`, artifactID)
	return err
}

// DeleteTaskArtifactBlobs 删除任务所有产出的本地文件（归档成功后清理历史草稿）。
func (s *Store) DeleteTaskArtifactBlobs(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM task_artifact_blob
		WHERE artifact_id IN (SELECT id FROM task_artifact WHERE task_id = $1)`, taskID)
	return err
}

// DeleteArtifact 删除整条产出（含本地文件）。
func (s *Store) DeleteArtifact(ctx context.Context, artifactID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM task_artifact WHERE id = $1`, artifactID)
	return err
}

// SetTaskArchive 更新任务归档状态。
func (s *Store) SetTaskArchive(ctx context.Context, taskID, status, errText string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE task SET archive_status = $2, archive_error = $3, updated_at = now()
		WHERE id = $1`, taskID, status, truncateText(errText, 500))
	return err
}

// ClaimPublishTask 认领一条待发布（审批通过/待归档重试）的项目策划任务。
func (s *Store) ClaimPublishTask(ctx context.Context, executorID string) (*BoardTask, error) {
	_, _ = s.pool.Exec(ctx, `
		UPDATE task SET archive_status = '待归档', archive_error = '归档超时，已重新排队', updated_at = now()
		WHERE archive_status = '归档中' AND updated_at < now() - interval '10 minutes'`)

	var id string
	err := s.pool.QueryRow(ctx, `
		UPDATE task SET archive_status = '归档中', updated_at = now()
		WHERE id = (
			SELECT id FROM task
			WHERE archive_status IN ('待审批', '待归档')
			  AND review_status = '通过'
			  AND (executor_actor_id = $1 OR executor_actor_id IS NULL)
			  AND (COALESCE(approval_instance_id, '') = '' OR approval_status = '已通过')
			ORDER BY updated_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id`, executorID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetBoardTask(ctx, id)
}

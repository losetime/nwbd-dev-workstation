package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// AgentSkill 是页面可配置的技能/提示词模板。
type AgentSkill struct {
	ID            string
	Code          string
	Name          string
	Kind          string
	TaskTypeCode  string
	OutputKind    string
	Prompt        string
	ContextConfig []byte
	Version       int
	Enabled       bool
}

// ListExecutors 所有启用的执行者智能体。
func (s *Store) ListExecutors(ctx context.Context) ([]Actor, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+actorColumns+`
		FROM actor a JOIN agent_profile p ON p.actor_id = a.id
		WHERE p.role = 'executor' AND a.status = '启用'
		ORDER BY a.created_at, a.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Actor, 0, 8)
	for rows.Next() {
		a, err := scanActor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ExecutorByID 取启用的执行者。
func (s *Store) ExecutorByID(ctx context.Context, actorID string) (*Actor, error) {
	return scanActor(s.pool.QueryRow(ctx, `
		SELECT `+actorColumns+`
		FROM actor a JOIN agent_profile p ON p.actor_id = a.id
		WHERE a.id = $1 AND p.role = 'executor' AND a.status = '启用'`, actorID))
}

// ActiveSkill 按任务类型取启用技能。
func (s *Store) ActiveSkill(ctx context.Context, taskTypeCode, kind string) (*AgentSkill, error) {
	var sk AgentSkill
	err := s.pool.QueryRow(ctx, `
		SELECT id, code, name, kind, COALESCE(task_type_code, ''), output_kind,
			prompt, context_config, version, enabled
		FROM agent_skill
		WHERE task_type_code = $1 AND kind = $2 AND enabled
		ORDER BY version DESC LIMIT 1`, taskTypeCode, kind).
		Scan(&sk.ID, &sk.Code, &sk.Name, &sk.Kind, &sk.TaskTypeCode, &sk.OutputKind,
			&sk.Prompt, &sk.ContextConfig, &sk.Version, &sk.Enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sk, nil
}

// ListAgentSkills 技能模板列表（管理页）。
func (s *Store) ListAgentSkills(ctx context.Context) ([]AgentSkill, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, code, name, kind, COALESCE(task_type_code, ''), output_kind,
			prompt, context_config, version, enabled
		FROM agent_skill ORDER BY kind, code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AgentSkill, 0, 16)
	for rows.Next() {
		var sk AgentSkill
		if err := rows.Scan(&sk.ID, &sk.Code, &sk.Name, &sk.Kind, &sk.TaskTypeCode, &sk.OutputKind,
			&sk.Prompt, &sk.ContextConfig, &sk.Version, &sk.Enabled); err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

// UpdateAgentSkill 保存技能模板，版本号递增。
func (s *Store) UpdateAgentSkill(ctx context.Context, id string, in AgentSkill) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_skill SET name = $2, task_type_code = NULLIF($3, ''), output_kind = $4,
			prompt = $5, context_config = $6::jsonb, enabled = $7,
			version = version + 1, updated_at = now()
		WHERE id = $1`,
		id, in.Name, in.TaskTypeCode, in.OutputKind, in.Prompt, string(jsonOrEmpty(in.ContextConfig)), in.Enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// SetAgentSkillEnabled 启停技能。
func (s *Store) SetAgentSkillEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE agent_skill SET enabled = $2, updated_at = now() WHERE id = $1`, id, enabled)
	return err
}

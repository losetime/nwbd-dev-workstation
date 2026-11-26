package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Actor 是统一身份：人 / 智能体 / 系统。
type Actor struct {
	ID            string
	Kind          string
	Name          string
	Status        string
	Role          string
	Capabilities  []string
	ModelProvider string
	ModelName     string
	Concurrency   int
	CreatedAt     time.Time
}

const actorColumns = `a.id, a.kind, a.name, a.status,
	COALESCE(p.role, ''), COALESCE(p.capabilities, '{}'),
	COALESCE(p.model_provider, ''), COALESCE(p.model_name, ''), COALESCE(p.concurrency, 0),
	a.created_at`

func scanActor(row pgx.Row) (*Actor, error) {
	var a Actor
	err := row.Scan(&a.ID, &a.Kind, &a.Name, &a.Status, &a.Role, &a.Capabilities,
		&a.ModelProvider, &a.ModelName, &a.Concurrency, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ListAgents 列出所有智能体。
func (s *Store) ListAgents(ctx context.Context) ([]Actor, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+actorColumns+`
		FROM actor a JOIN agent_profile p ON p.actor_id = a.id
		ORDER BY CASE p.role WHEN 'orchestrator' THEN 0 WHEN 'executor' THEN 1 ELSE 2 END, a.name`)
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

// AgentByRole 取指定角色的第一个启用智能体。
func (s *Store) AgentByRole(ctx context.Context, role string) (*Actor, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+actorColumns+`
		FROM actor a JOIN agent_profile p ON p.actor_id = a.id
		WHERE p.role = $1 AND a.status = '启用'
		ORDER BY a.created_at LIMIT 1`, role)
	return scanActor(row)
}

// SetActorStatus 启用/停用智能体。
func (s *Store) SetActorStatus(ctx context.Context, id, status string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE actor SET status = $2, updated_at = now()
		WHERE id = $1 AND kind = 'agent'`, id, status)
	return err
}

// ExecutorInput 页面配置执行者。
type ExecutorInput struct {
	Name         string
	ModelName    string
	Concurrency  int
	Capabilities []string
}

// CreateExecutor 新建执行者身份与配置。
func (s *Store) CreateExecutor(ctx context.Context, in ExecutorInput) (*Actor, error) {
	if in.Concurrency < 1 {
		in.Concurrency = 1
	}
	id := NewID()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO actor (id, kind, name, status) VALUES ($1, 'agent', $2, '启用')`,
		id, in.Name); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_profile (actor_id, role, capabilities, model_provider, model_name, concurrency)
		VALUES ($1, 'executor', $2, 'opencode-go', $3, $4)`,
		id, in.Capabilities, in.ModelName, in.Concurrency); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.ExecutorByID(ctx, id)
}

// UpdateExecutor 修改执行者名称、模型、并发与能力。
func (s *Store) UpdateExecutor(ctx context.Context, id string, in ExecutorInput) error {
	if in.Concurrency < 1 {
		in.Concurrency = 1
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		UPDATE actor SET name = $2, updated_at = now() WHERE id = $1 AND kind = 'agent'`, id, in.Name); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agent_profile SET capabilities = $2, model_name = $3, concurrency = $4, updated_at = now()
		WHERE actor_id = $1 AND role = 'executor'`, id, in.Capabilities, in.ModelName, in.Concurrency); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ListExecutorTaskTypes 执行者被哪些任务类型指定为默认执行者。
func (s *Store) ListExecutorTaskTypes(ctx context.Context, actorID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT code FROM task_type WHERE executor_actor_id = $1 ORDER BY code`, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0, 8)
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		out = append(out, code)
	}
	return out, rows.Err()
}

// AssignExecutorTaskTypes 把任务类型默认执行者重设为该执行者。
func (s *Store) AssignExecutorTaskTypes(ctx context.Context, actorID string, codes []string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE task_type SET executor_actor_id = NULL WHERE executor_actor_id = $1`, actorID); err != nil {
		return err
	}
	if len(codes) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE task_type SET executor_actor_id = $1 WHERE code = ANY($2)`, actorID, codes); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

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

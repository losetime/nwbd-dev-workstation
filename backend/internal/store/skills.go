package store

import "context"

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

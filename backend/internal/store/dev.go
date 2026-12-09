package store

import "context"

// ClearProjects 删除全部项目及其级联数据，返回删除前的目录名与项目数。
//
// 仅供本地开发接口调用；生产环境不会注册该接口。
func (s *Store) ClearProjects(ctx context.Context) ([]string, int, error) {
	rows, err := s.pool.Query(ctx, `SELECT dir_name FROM project_file_dir WHERE dir_name <> ''`)
	if err != nil {
		return nil, 0, err
	}
	dirs := make([]string, 0, 8)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, 0, err
		}
		dirs = append(dirs, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM project`).Scan(&count); err != nil {
		return nil, 0, err
	}

	if _, err := s.pool.Exec(ctx, `DELETE FROM domain_event`); err != nil {
		return nil, 0, err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM notification`); err != nil {
		return nil, 0, err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM project`); err != nil {
		return nil, 0, err
	}
	return dirs, count, nil
}

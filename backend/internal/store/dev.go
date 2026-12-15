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

// DeleteProjectHard 硬删单个项目：关联表外键级联，另清理无外键的事件与项目级通知。
// 与 ClearProjects（全清）对应，供 mock-approval 的「清空此项目」按项目编号调用。
func (s *Store) DeleteProjectHard(ctx context.Context, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// domain_event 没有指向 project 的外键；通知按项目链接清理
	// （任务级通知链接指向 /tasks/…，残留无害——点开是空页）。
	if _, err := tx.Exec(ctx, `DELETE FROM domain_event WHERE project_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM notification WHERE link LIKE '%' || $1 || '%'`, id); err != nil {
		return err
	}
	// project 的 16 张关联表（task/milestone/decision/file_dir…）均为 ON DELETE CASCADE。
	if _, err := tx.Exec(ctx, `DELETE FROM project WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

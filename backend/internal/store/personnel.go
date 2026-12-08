package store

import (
	"context"
	"sort"
)

// PersonnelEntry 是项目人员保存时的一行：某个人属于某个岗位。
type PersonnelEntry struct {
	UserID string
	Role   string
}

// PersonnelConflict 表示要移出项目的人还有未完成任务，不能直接退出。
type PersonnelConflict struct {
	UserID string
	Name   string
	Tasks  []string
}

// ListPersonnelCandidates 返回全部在职人员，并带上其在当前项目的岗位与状态。
// 通讯录岗位只作展示参考，项目岗位由部门经理在「项目人员」里分配。
func (s *Store) ListPersonnelCandidates(ctx context.Context, projectID string) ([]PersonnelCandidate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.name, u.job_type, COALESCE(u.dept, ''), COALESCE(u.title, ''),
		       COALESCE(m.project_role, ''), COALESCE(m.status, '')
		FROM app_user u
		LEFT JOIN project_member m ON m.project_id = $1 AND m.user_id = u.id
		WHERE u.status = '在职'
		ORDER BY u.dept, u.name`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PersonnelCandidate, 0, 64)
	for rows.Next() {
		var item PersonnelCandidate
		if err := rows.Scan(&item.ID, &item.Name, &item.JobType, &item.Dept, &item.Title,
			&item.ProjectRole, &item.Status); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// PersonnelCandidate 是项目人员弹窗的候选人。
type PersonnelCandidate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	JobType     string `json:"job_type"`
	Dept        string `json:"dept"`
	Title       string `json:"title"`
	ProjectRole string `json:"project_role"`
	Status      string `json:"status"`
}

// SaveProjectPersonnel 批量保存项目人员：新增、换岗、退出一次完成。
// 退出前检查未完成任务；有冲突时不做任何修改，返回冲突清单。
func (s *Store) SaveProjectPersonnel(
	ctx context.Context, projectID string, entries []PersonnelEntry, primaryManagerID string,
) ([]PersonnelConflict, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT m.user_id, u.name
		FROM project_member m JOIN app_user u ON u.id = m.user_id
		WHERE m.project_id = $1 AND m.status = '参与中'`, projectID)
	if err != nil {
		return nil, err
	}
	current := map[string]string{}
	for rows.Next() {
		var userID, name string
		if err := rows.Scan(&userID, &name); err != nil {
			rows.Close()
			return nil, err
		}
		current[userID] = name
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	desired := make(map[string]string, len(entries))
	for _, entry := range entries {
		desired[entry.UserID] = entry.Role
	}

	conflicts := make([]PersonnelConflict, 0)
	for userID, name := range current {
		if _, keep := desired[userID]; keep {
			continue
		}
		taskRows, err := tx.Query(ctx, `
			SELECT name FROM task
			WHERE project_id = $1 AND owner_id = $2 AND status IN ('未开始', '进行中', '已延期')
			ORDER BY plan_due NULLS LAST, name`, projectID, userID)
		if err != nil {
			return nil, err
		}
		tasks := make([]string, 0, 4)
		for taskRows.Next() {
			var taskName string
			if err := taskRows.Scan(&taskName); err != nil {
				taskRows.Close()
				return nil, err
			}
			tasks = append(tasks, taskName)
		}
		taskRows.Close()
		if err := taskRows.Err(); err != nil {
			return nil, err
		}
		if len(tasks) > 0 {
			conflicts = append(conflicts, PersonnelConflict{UserID: userID, Name: name, Tasks: tasks})
		}
	}
	if len(conflicts) > 0 {
		sort.Slice(conflicts, func(i, j int) bool { return conflicts[i].Name < conflicts[j].Name })
		return conflicts, nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE project_member SET is_primary = false
		WHERE project_id = $1 AND project_role = '项目经理'`, projectID); err != nil {
		return nil, err
	}

	for userID, role := range desired {
		isPrimary := role == "项目经理" && userID == primaryManagerID
		if _, err := tx.Exec(ctx, `
			INSERT INTO project_member (id, project_id, user_id, project_role, status, is_primary)
			VALUES ($1, $2, $3, $4, '参与中', $5)
			ON CONFLICT (project_id, user_id) DO UPDATE SET
				project_role = EXCLUDED.project_role, status = '参与中',
				left_at = NULL, is_primary = EXCLUDED.is_primary`,
			NewID(), projectID, userID, role, isPrimary); err != nil {
			return nil, err
		}
	}

	removed := make([]string, 0, len(current))
	for userID := range current {
		if _, keep := desired[userID]; keep {
			continue
		}
		removed = append(removed, userID)
		if _, err := tx.Exec(ctx, `
			UPDATE project_member SET status = '已退出', left_at = now(), is_primary = false
			WHERE project_id = $1 AND user_id = $2`, projectID, userID); err != nil {
			return nil, err
		}
	}
	if len(removed) > 0 {
		// 人离开项目后，执行配置里手动指向他的负责人改为按岗位自动，避免悬挂。
		if _, err := tx.Exec(ctx, `
			UPDATE project_task_rule SET owner_id = NULL, updated_at = now()
			WHERE project_id = $1 AND owner_id = ANY($2)`, projectID, removed); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return nil, nil
}

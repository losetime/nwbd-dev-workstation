package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Notification 是一条站内通知。
type Notification struct {
	ID        string
	Kind      string
	Title     string
	Body      string
	Link      string
	ReadAt    *time.Time
	CreatedAt time.Time
}

type notificationExecer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// createNotificationExec 写入一条站内通知；同一 (user_id, dedupe_key) 只写一次。
// createdAt 非空时作为通知业务创建时间（如通用工作台消息的 createdAt），否则取 now()。
func createNotificationExec(
	ctx context.Context, exec notificationExecer,
	userID, kind, title, body, link, dedupeKey string, createdAt *time.Time,
) (bool, error) {
	if userID == "" {
		return false, nil
	}
	var created any
	if createdAt != nil && !createdAt.IsZero() {
		created = *createdAt
	}
	tag, err := exec.Exec(ctx, `
		INSERT INTO notification (id, user_id, kind, title, body, link, dedupe_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8::timestamptz, now()))
		ON CONFLICT (user_id, dedupe_key) DO NOTHING`,
		NewID(), userID, truncateText(kind, 32), truncateText(title, 255),
		truncateText(body, 1000), truncateText(link, 255), truncateText(dedupeKey, 160), created)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// CreateNotification 给一个人写通知；同一 dedupe_key 只写一次。
func (s *Store) CreateNotification(
	ctx context.Context, userID, kind, title, body, link, dedupeKey string,
) (bool, error) {
	return createNotificationExec(ctx, s.pool, userID, kind, title, body, link, dedupeKey, nil)
}

// MarkTaskNotificationsRead 把某人与某任务相关的未读通知标记为已读（转派时用）。
func (s *Store) MarkTaskNotificationsRead(ctx context.Context, userID, taskID string) error {
	if userID == "" || taskID == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE notification SET read_at = now()
		WHERE user_id = $1 AND link = $2 AND read_at IS NULL`,
		userID, "/tasks/"+taskID)
	return err
}

const visibleNotificationCondition = `
	NOT EXISTS (
		SELECT 1 FROM project p
		WHERE p.deleted_at IS NOT NULL
		  AND (n.link = '/projects/' || p.id OR n.link LIKE '/projects/' || p.id || '/%')
	)
	AND NOT EXISTS (
		SELECT 1 FROM task t JOIN project p ON p.id = t.project_id
		WHERE p.deleted_at IS NOT NULL
		  AND (n.link = '/tasks/' || t.id OR n.link LIKE '/tasks/' || t.id || '/%')
	)
	AND NOT EXISTS (
		SELECT 1 FROM change c JOIN project p ON p.id = c.project_id
		WHERE p.deleted_at IS NOT NULL
		  AND (n.link = '/changes/' || c.id OR n.link LIKE '/changes/' || c.id || '/%')
	)`

func (s *Store) ListNotifications(ctx context.Context, userID string, limit int) ([]Notification, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT n.id, n.kind, n.title, n.body, n.link, n.read_at, n.created_at
		FROM notification n WHERE n.user_id = $1 AND `+visibleNotificationCondition+`
		ORDER BY n.created_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Notification, 0, limit)
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Kind, &n.Title, &n.Body, &n.Link, &n.ReadAt, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// UnreadNotificationCount 未读数量。
func (s *Store) UnreadNotificationCount(ctx context.Context, userID string) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM notification n WHERE n.user_id = $1 AND n.read_at IS NULL AND `+visibleNotificationCondition, userID).Scan(&count)
	return count, err
}

// MarkNotificationRead 标记单条已读（只能操作自己的）。
func (s *Store) MarkNotificationRead(ctx context.Context, userID, id string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE notification SET read_at = now()
		WHERE id = $1 AND user_id = $2 AND read_at IS NULL`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		// 已读或不存在都按成功处理，避免前端重复点击报错。
		var exists bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM notification WHERE id = $1 AND user_id = $2)`,
			id, userID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return pgx.ErrNoRows
		}
	}
	return nil
}

// MarkAllNotificationsRead 全部标记已读。
func (s *Store) MarkAllNotificationsRead(ctx context.Context, userID string) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE notification SET read_at = now() WHERE user_id = $1 AND read_at IS NULL`, userID)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ProjectManagerIDs 项目在任项目经理的用户 ID。
func (s *Store) ProjectManagerIDs(ctx context.Context, projectID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id FROM project_member
		WHERE project_id = $1 AND project_role = '项目经理' AND status = '参与中'`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 2)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AdminUserIDs 部门经理与管理员（L3 提议的通知对象）。
func (s *Store) AdminUserIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM app_user
		WHERE status = '在职' AND job_type = '部门经理'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 8)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

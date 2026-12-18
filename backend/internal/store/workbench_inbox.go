package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// WorkbenchNotificationKind 是通用工作台消息投递的站内通知类型（非待办类，展示在通知列表）。
const WorkbenchNotificationKind = "workbench_message"

// WorkbenchGenericRecipient 是通用工作台消息中已通过 / 待校验的收件人。
type WorkbenchGenericRecipient struct {
	StaffID   string
	Name      string
	DeptID    string
	Workbench string
}

// WorkbenchGenericMessage 是通用工作台间消息的落库输入。
type WorkbenchGenericMessage struct {
	MessageID       string
	EventKey        string
	SenderWorkbench string
	SenderName      string
	SenderStaffID   string
	Title           string
	Content         string
	Link            string
	SentAt          *time.Time
	Recipients      []WorkbenchGenericRecipient
}

func isRDWorkbenchRecipient(r WorkbenchGenericRecipient) bool {
	if strings.TrimSpace(r.StaffID) == "" {
		return false
	}
	workbench := strings.TrimSpace(r.Workbench)
	return workbench == "" || strings.EqualFold(workbench, "rd")
}

// safeWorkbenchNotificationLink 只接受工作台内相对路径（以单个 / 开头），避免把外部链接或脚本协议带入通知跳转。
func safeWorkbenchNotificationLink(raw string) string {
	link := strings.TrimSpace(raw)
	if link == "" {
		return ""
	}
	if !strings.HasPrefix(link, "/") || strings.HasPrefix(link, "//") {
		return ""
	}
	if strings.ContainsAny(link, "\r\n\t") {
		return ""
	}
	return link
}

// HandleWorkbenchGenericMessage 处理一条通用工作台消息：在事务内按收件人落 workbench_inbox_message，
// 同一 (message_id, target_staff_id) 幂等跳过；新落库的收件人若匹配到本地在职账号（app_user.staff_id），
// 同步写入站内通知并标记 notified_at/notified_user_id。返回本次新插入的收件箱行数。
func (s *Store) HandleWorkbenchGenericMessage(ctx context.Context, msg WorkbenchGenericMessage) (int, error) {
	messageID := truncateText(msg.MessageID, 64)
	if messageID == "" {
		return 0, errors.New("通用工作台消息缺少 messageId")
	}
	senderWorkbench := truncateText(msg.SenderWorkbench, 64)
	senderName := truncateText(msg.SenderName, 128)
	senderStaffID := truncateText(msg.SenderStaffID, 64)
	eventKey := truncateText(msg.EventKey, 128)
	title := truncateText(msg.Title, 256)
	link := truncateText(msg.Link, 512)
	content := msg.Content
	var sentAt any
	if msg.SentAt != nil && !msg.SentAt.IsZero() {
		sentAt = *msg.SentAt
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	insertedCount := 0
	for _, recipient := range msg.Recipients {
		if !isRDWorkbenchRecipient(recipient) {
			continue
		}
		staffID := truncateText(recipient.StaffID, 64)
		if staffID == "" {
			continue
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO workbench_inbox_message (
				message_id, target_staff_id, target_name, dept_id, workbench,
				sender_workbench, sender_name, sender_staff_id, event_key,
				title, content, link, sent_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			ON CONFLICT (message_id, target_staff_id) DO NOTHING`,
			messageID, staffID, truncateText(recipient.Name, 128),
			truncateText(recipient.DeptID, 128), truncateText(recipient.Workbench, 32),
			senderWorkbench, senderName, senderStaffID, eventKey,
			title, content, link, sentAt)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		insertedCount++

		var userID string
		err = tx.QueryRow(ctx, `
			SELECT id FROM app_user
			WHERE staff_id = $1 AND status = '在职'
			LIMIT 1`, staffID).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			// 本地账号尚未绑定/同步该 staff_id：保留未通知状态，待后续绑定时补发。
			continue
		}
		if err != nil {
			return 0, err
		}
		if _, err := createNotificationExec(ctx, tx, userID, WorkbenchNotificationKind,
			title, content, safeWorkbenchNotificationLink(link),
			workbenchNotificationDedupeKey(messageID, staffID), msg.SentAt); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE workbench_inbox_message
			SET notified_at = now(), notified_user_id = $3
			WHERE message_id = $1 AND target_staff_id = $2`,
			messageID, staffID, userID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return insertedCount, nil
}

func workbenchNotificationDedupeKey(messageID, staffID string) string {
	return fmt.Sprintf("wbmsg:%s:%s", messageID, staffID)
}

// DeliverPendingWorkbenchNotificationsForStaff 为已绑定 staff_id 的在职本地账号补发未通知的通用工作台消息通知，
// 并标记 notified_at/notified_user_id。返回本次补发的收件箱行数。
func (s *Store) DeliverPendingWorkbenchNotificationsForStaff(ctx context.Context, staffID string) (int, error) {
	staffID = truncateText(staffID, 64)
	if staffID == "" {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM app_user
		WHERE staff_id = $1 AND status = '在职'
		LIMIT 1`, staffID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	type pendingRow struct {
		ID        int64
		MessageID string
		Title     string
		Content   string
		Link      string
		SentAt    *time.Time
	}
	rows, err := tx.Query(ctx, `
		SELECT id, message_id, title, content, link, sent_at
		FROM workbench_inbox_message
		WHERE target_staff_id = $1 AND notified_at IS NULL
		ORDER BY id
		FOR UPDATE`, staffID)
	if err != nil {
		return 0, err
	}
	pending := make([]pendingRow, 0, 4)
	for rows.Next() {
		var row pendingRow
		if err := rows.Scan(&row.ID, &row.MessageID, &row.Title, &row.Content, &row.Link, &row.SentAt); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	notified := 0
	for _, row := range pending {
		if _, err := createNotificationExec(ctx, tx, userID, WorkbenchNotificationKind,
			row.Title, row.Content, safeWorkbenchNotificationLink(row.Link),
			workbenchNotificationDedupeKey(row.MessageID, staffID), row.SentAt); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE workbench_inbox_message
			SET notified_at = now(), notified_user_id = $2
			WHERE id = $1`, row.ID, userID); err != nil {
			return 0, err
		}
		notified++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return notified, nil
}

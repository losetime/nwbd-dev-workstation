package store

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	dbpkg "nwbd-dev-workstation/internal/db"
)

// TestWorkbenchGenericInboxFlow 需要真实测试库（会先执行内嵌迁移）：
// 设置 NWBD_TEST_DATABASE_URL 才执行，测试结束清理自建数据。
func TestWorkbenchGenericInboxFlow(t *testing.T) {
	dsn := os.Getenv("NWBD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 NWBD_TEST_DATABASE_URL，跳过数据库集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试库失败：%v", err)
	}
	defer pool.Close()
	if err := dbpkg.Migrate(ctx, pool); err != nil {
		t.Fatalf("执行迁移失败：%v", err)
	}
	st := New(pool)

	suffix := NewID()
	prefix := "wbinbox-" + suffix[len(suffix)-8:] + "-"
	msgPrefix := "wbmsg-" + suffix + "-"
	matchedStaff := prefix + "S1"
	inactiveStaff := prefix + "S2"
	pendingLinkStaff := prefix + "S3"
	pendingManualStaff := prefix + "S4"
	unmatchedStaff := prefix + "S5"

	matchedUserID := NewID()
	inactiveUserID := NewID()
	manualUserID := NewID()
	userIDs := []string{matchedUserID, inactiveUserID, manualUserID}
	defer func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM workbench_inbox_message WHERE message_id LIKE $1`, msgPrefix+"%")
		_, _ = pool.Exec(bg, `DELETE FROM notification WHERE user_id = ANY($1::text[])`, userIDs)
		_, _ = pool.Exec(bg, `DELETE FROM app_user WHERE id = ANY($1::text[]) OR staff_id LIKE $2 OR dingtalk_userid LIKE $2`,
			userIDs, prefix+"%")
	}()

	if _, err := pool.Exec(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, status, staff_id)
		VALUES ($1, $2, '匹配用户', '研发部', '在职', $3)`,
		matchedUserID, "ding-"+matchedStaff, matchedStaff); err != nil {
		t.Fatalf("创建匹配用户失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, status, staff_id)
		VALUES ($1, $2, '离职用户', '研发部', '离职', $3)`,
		inactiveUserID, "ding-"+inactiveStaff, inactiveStaff); err != nil {
		t.Fatalf("创建离职用户失败：%v", err)
	}

	sentAt := time.Date(2026, 12, 18, 15, 30, 0, 0, time.FixedZone("CST", 8*3600))
	msgID := msgPrefix + "m1"
	msg := WorkbenchGenericMessage{
		MessageID:       msgID,
		EventKey:        "ex:T-EX1:start-notice",
		SenderWorkbench: "qa",
		SenderName:      "质量部工作台",
		SenderStaffID:   "S10086",
		Title:           "关于开展外部审核的通知",
		Content:         "请各部门按审核计划做好迎审准备。",
		Link:            "/tasks",
		SentAt:          &sentAt,
		Recipients: []WorkbenchGenericRecipient{
			{StaffID: matchedStaff, Name: "张三", DeptID: "研发部", Workbench: "rd"},
			{StaffID: matchedStaff, Name: "张三重复", DeptID: "研发部", Workbench: "rd"},
			{StaffID: inactiveStaff, Name: "李四", DeptID: "研发部", Workbench: ""},
			{StaffID: pendingLinkStaff, Name: "王五", DeptID: "研发部", Workbench: " RD "},
			{StaffID: unmatchedStaff, Name: "质量同事", DeptID: "质量部", Workbench: "qa"},
			{StaffID: " ", Name: "空工号", DeptID: "研发部", Workbench: "rd"},
		},
	}

	inserted, err := st.HandleWorkbenchGenericMessage(ctx, msg)
	if err != nil {
		t.Fatalf("处理通用工作台消息失败：%v", err)
	}
	if inserted != 3 {
		t.Fatalf("首次落库行数=%d，期望 3（含重复收件人去重）", inserted)
	}

	var inboxCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workbench_inbox_message WHERE message_id = $1`, msgID).Scan(&inboxCount); err != nil {
		t.Fatal(err)
	}
	if inboxCount != 3 {
		t.Fatalf("收件箱行数=%d，期望 3", inboxCount)
	}

	// 1) 已匹配在职账号：落库 + 通知 + 标记已通知
	var targetName, deptID, workbench, senderWB, senderName, senderStaffID, eventKey, title, content, link string
	var storedSentAt *time.Time
	var notifiedAt *time.Time
	var notifiedUserID *string
	if err := pool.QueryRow(ctx, `
		SELECT target_name, dept_id, workbench, sender_workbench, sender_name, sender_staff_id,
		       event_key, title, content, link, sent_at, notified_at, notified_user_id
		FROM workbench_inbox_message WHERE message_id = $1 AND target_staff_id = $2`,
		msgID, matchedStaff).Scan(
		&targetName, &deptID, &workbench, &senderWB, &senderName, &senderStaffID,
		&eventKey, &title, &content, &link, &storedSentAt, &notifiedAt, &notifiedUserID); err != nil {
		t.Fatalf("读取匹配收件人落库行失败：%v", err)
	}
	if targetName != "张三" || deptID != "研发部" || workbench != "rd" ||
		senderWB != "qa" || senderName != "质量部工作台" || senderStaffID != "S10086" ||
		eventKey != "ex:T-EX1:start-notice" || title != msg.Title || content != msg.Content || link != "/tasks" {
		t.Fatalf("落库字段不正确：name=%q dept=%q wb=%q sender=%q/%q/%q key=%q title=%q content=%q link=%q",
			targetName, deptID, workbench, senderWB, senderName, senderStaffID, eventKey, title, content, link)
	}
	if storedSentAt == nil || !storedSentAt.Equal(sentAt) {
		t.Fatalf("sent_at 应保存 createdAt 业务时间：%v", storedSentAt)
	}
	if notifiedAt == nil || notifiedUserID == nil || *notifiedUserID != matchedUserID {
		t.Fatalf("应立即标记通知：notified_at=%v notified_user_id=%v", notifiedAt, notifiedUserID)
	}

	dedupeKey := "wbmsg:" + msgID + ":" + matchedStaff
	var notifKind, notifTitle, notifBody, notifLink string
	var notifCreatedAt time.Time
	if err := pool.QueryRow(ctx, `
		SELECT kind, title, body, link, created_at FROM notification
		WHERE user_id = $1 AND dedupe_key = $2`, matchedUserID, dedupeKey).Scan(
		&notifKind, &notifTitle, &notifBody, &notifLink, &notifCreatedAt); err != nil {
		t.Fatalf("读取匹配用户通知失败：%v", err)
	}
	if notifKind != WorkbenchNotificationKind || notifTitle != msg.Title || notifBody != msg.Content ||
		notifLink != "/tasks" || !notifCreatedAt.Equal(sentAt) {
		t.Fatalf("通知内容不正确：kind=%q title=%q body=%q link=%q createdAt=%v",
			notifKind, notifTitle, notifBody, notifLink, notifCreatedAt)
	}

	// 2) 离职账号 / 未匹配账号：保留未通知状态
	for _, staffID := range []string{inactiveStaff, pendingLinkStaff} {
		var receivedAt time.Time
		var nAt *time.Time
		if err := pool.QueryRow(ctx, `
			SELECT received_at, notified_at FROM workbench_inbox_message
			WHERE message_id = $1 AND target_staff_id = $2`, msgID, staffID).Scan(&receivedAt, &nAt); err != nil {
			t.Fatalf("读取未通知收件人 %s 失败：%v", staffID, err)
		}
		if nAt != nil {
			t.Fatalf("未匹配/离职账号不应立即通知：staff=%s notified_at=%v", staffID, nAt)
		}
	}

	// 3) 重复处理幂等：不新增行、不重复通知
	inserted, err = st.HandleWorkbenchGenericMessage(ctx, msg)
	if err != nil || inserted != 0 {
		t.Fatalf("重复消息应幂等返回 0：inserted=%d err=%v", inserted, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workbench_inbox_message WHERE message_id = $1`, msgID).Scan(&inboxCount); err != nil {
		t.Fatal(err)
	}
	if inboxCount != 3 {
		t.Fatalf("重复消息不应新增收件箱行：%d", inboxCount)
	}
	var notifCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification WHERE user_id = $1 AND dedupe_key = $2`,
		matchedUserID, dedupeKey).Scan(&notifCount); err != nil {
		t.Fatal(err)
	}
	if notifCount != 1 {
		t.Fatalf("重复消息不应重复通知：%d", notifCount)
	}
	if count, err := st.DeliverPendingWorkbenchNotificationsForStaff(ctx, inactiveStaff); err != nil || count != 0 {
		t.Fatalf("离职账号补发应为 0：count=%d err=%v", count, err)
	}

	// 4) 本地用户尚未存在时补发为 0；OA 关联 staff_id 后自动补发
	if count, err := st.DeliverPendingWorkbenchNotificationsForStaff(ctx, pendingLinkStaff); err != nil || count != 0 {
		t.Fatalf("无本地账号补发应为 0：count=%d err=%v", count, err)
	}
	linked, err := st.LinkOrCreateOAUser(ctx, OAIdentityInput{
		StaffID: pendingLinkStaff, Name: "王五", Dept: "研发部", DingtalkUserID: "ding-" + pendingLinkStaff,
	})
	if err != nil {
		t.Fatalf("OA 账号关联失败：%v", err)
	}
	userIDs = append(userIDs, linked.ID)
	if err := pool.QueryRow(ctx, `
		SELECT notified_user_id FROM workbench_inbox_message
		WHERE message_id = $1 AND target_staff_id = $2`, msgID, pendingLinkStaff).Scan(&notifiedUserID); err != nil {
		t.Fatalf("读取 OA 关联后的收件箱失败：%v", err)
	}
	if notifiedUserID == nil || *notifiedUserID != linked.ID {
		t.Fatalf("OA 关联后应自动补发：notified_user_id=%v", notifiedUserID)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM notification WHERE user_id = $1 AND dedupe_key = $2`,
		linked.ID, "wbmsg:"+msgID+":"+pendingLinkStaff).Scan(&notifCount); err != nil {
		t.Fatal(err)
	}
	if notifCount != 1 {
		t.Fatalf("OA 关联后应生成 1 条通知：%d", notifCount)
	}
	if count, err := st.DeliverPendingWorkbenchNotificationsForStaff(ctx, pendingLinkStaff); err != nil || count != 0 {
		t.Fatalf("已补发后再次调用应为 0：count=%d err=%v", count, err)
	}

	// 5) 手工绑定账号后通过补发钩子投递；sent_at 为空与不安全 link 处理
	msg2ID := msgPrefix + "m2"
	if inserted, err = st.HandleWorkbenchGenericMessage(ctx, WorkbenchGenericMessage{
		MessageID: msg2ID, SenderWorkbench: "qa", SenderName: "质量部工作台",
		Title: "第二条消息", Content: "", Link: "javascript:alert(1)",
		Recipients: []WorkbenchGenericRecipient{{StaffID: pendingManualStaff, Name: "赵六", DeptID: "研发部", Workbench: "rd"}},
	}); err != nil || inserted != 1 {
		t.Fatalf("写入第二条消息失败：inserted=%d err=%v", inserted, err)
	}
	var m2SentAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT sent_at FROM workbench_inbox_message WHERE message_id = $1 AND target_staff_id = $2`,
		msg2ID, pendingManualStaff).Scan(&m2SentAt); err != nil {
		t.Fatal(err)
	}
	if m2SentAt != nil {
		t.Fatalf("createdAt 未提供时 sent_at 应为空：%v", m2SentAt)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, status, staff_id)
		VALUES ($1, $2, '手工用户', '研发部', '在职', $3)`,
		manualUserID, "ding-"+pendingManualStaff, pendingManualStaff); err != nil {
		t.Fatalf("创建手工用户失败：%v", err)
	}
	count, err := st.DeliverPendingWorkbenchNotificationsForStaff(ctx, pendingManualStaff)
	if err != nil || count != 1 {
		t.Fatalf("手工绑定后补发应为 1：count=%d err=%v", count, err)
	}
	if count, err := st.DeliverPendingWorkbenchNotificationsForStaff(ctx, pendingManualStaff); err != nil || count != 0 {
		t.Fatalf("再次补发应为 0：count=%d err=%v", count, err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT kind, title, body, link, created_at FROM notification
		WHERE user_id = $1 AND dedupe_key = $2`,
		manualUserID, "wbmsg:"+msg2ID+":"+pendingManualStaff).Scan(
		&notifKind, &notifTitle, &notifBody, &notifLink, &notifCreatedAt); err != nil {
		t.Fatalf("读取第二条通知失败：%v", err)
	}
	if notifKind != WorkbenchNotificationKind || notifTitle != "第二条消息" || notifBody != "" || notifLink != "" {
		t.Fatalf("第二条通知内容不正确：kind=%q title=%q body=%q link=%q", notifKind, notifTitle, notifBody, notifLink)
	}
	var storedRawLink string
	if err := pool.QueryRow(ctx, `
		SELECT link FROM workbench_inbox_message WHERE message_id = $1 AND target_staff_id = $2`,
		msg2ID, pendingManualStaff).Scan(&storedRawLink); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(storedRawLink, "javascript:") {
		t.Fatalf("收件箱仍应保存原始 link 字段：%q", storedRawLink)
	}

	// 6) 离职账号恢复在职后补发
	if _, err := pool.Exec(ctx, `UPDATE app_user SET status = '在职' WHERE id = $1`, inactiveUserID); err != nil {
		t.Fatal(err)
	}
	if count, err = st.DeliverPendingWorkbenchNotificationsForStaff(ctx, inactiveStaff); err != nil || count != 1 {
		t.Fatalf("恢复在职后补发应为 1：count=%d err=%v", count, err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM notification WHERE user_id = $1 AND dedupe_key = $2`,
		inactiveUserID, "wbmsg:"+msgID+":"+inactiveStaff).Scan(&notifCount); err != nil {
		t.Fatal(err)
	}
	if notifCount != 1 {
		t.Fatalf("恢复在职后应生成 1 条通知：%d", notifCount)
	}
}

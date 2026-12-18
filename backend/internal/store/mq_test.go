package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	dbpkg "nwbd-dev-workstation/internal/db"
)

// TestMQOutboxAndInboundFlow 需要真实测试库（会先执行内嵌迁移）：
// 设置 NWBD_TEST_DATABASE_URL 才执行，测试结束清理自建数据。
func TestMQOutboxAndInboundFlow(t *testing.T) {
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

	userID, projectID, taskID := NewID(), NewID(), NewID()
	code := "MQTEST-" + projectID[len(projectID)-6:]
	prefix := "mqtest:" + projectID + ":"
	procKey := prefix + "procurement"
	qualKey := prefix + "quality"
	decideKey := prefix + "decide"
	statusKey := prefix + "status"
	defer func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM mq_outbox WHERE event_key LIKE $1`, prefix+"%")
		_, _ = pool.Exec(bg, `DELETE FROM mq_processed_event WHERE event_key = ANY($1::text[])`, []string{procKey, qualKey})
		_, _ = pool.Exec(bg, `DELETE FROM task_assist_prepare_job WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(bg, `DELETE FROM task_assist_task WHERE task_id = $1`, taskID)
		_, _ = pool.Exec(bg, `DELETE FROM task_event WHERE task_id = $1`, taskID)
		_, _ = pool.Exec(bg, `DELETE FROM inbound_notice WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(bg, `DELETE FROM project_member WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(bg, `DELETE FROM task WHERE id = $1`, taskID)
		_, _ = pool.Exec(bg, `DELETE FROM project WHERE id = $1`, projectID)
		_, _ = pool.Exec(bg, `DELETE FROM app_user WHERE id = $1`, userID)
	}()

	if _, err := pool.Exec(ctx, `INSERT INTO app_user (id, dingtalk_userid, name) VALUES ($1, $2, 'MQ Test User')`,
		userID, "mqtest-"+projectID); err != nil {
		t.Fatalf("创建测试用户失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO project (id, code, name, type, contract_draft_url)
		VALUES ($1, $2, 'MQ Test Project', '自研项目', '')`, projectID, code); err != nil {
		t.Fatalf("创建测试项目失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO task (id, project_id, name, owner_id, task_type, task_type_code, status)
		VALUES ($1, $2, 'TT34 MQ 测试任务', $3, '采购与外包', 'TT34', '进行中')`,
		taskID, projectID, userID); err != nil {
		t.Fatalf("创建测试任务失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO project_member (id, project_id, user_id, project_role, status)
		VALUES ($1, $2, $3, '项目经理', '参与中')`, NewID(), projectID, userID); err != nil {
		t.Fatalf("创建测试项目经理失败：%v", err)
	}

	// 1) 采购比价入站：落库 + 幂等 + 准备作业
	dup, err := st.HandleProcurementPriceCompareEvent(ctx, ProcurementPriceCompareEvent{
		EventKey: procKey, MessageID: "msg-1", ProjectCode: code,
		Title: "比价完成，请确认", Content: "请确认", FileURL: "https://files.example.com/result.xlsx",
	})
	if err != nil || dup {
		t.Fatalf("处理采购事件失败：dup=%v err=%v", dup, err)
	}
	dup, err = st.HandleProcurementPriceCompareEvent(ctx, ProcurementPriceCompareEvent{
		EventKey: procKey, MessageID: "msg-1-retry", ProjectCode: code,
		Title: "比价完成，请确认", Content: "请确认", FileURL: "https://files.example.com/result.xlsx",
	})
	if err != nil || !dup {
		t.Fatalf("重复采购事件应幂等：dup=%v err=%v", dup, err)
	}
	var noticeCount, jobCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM inbound_notice WHERE source='procurement' AND external_event_id=$1`, procKey).Scan(&noticeCount); err != nil {
		t.Fatal(err)
	}
	if noticeCount != 1 {
		t.Fatalf("采购入站事项数量=%d，期望 1", noticeCount)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM task_assist_prepare_job WHERE task_id=$1 AND event_id=$2`, taskID, procKey).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if jobCount != 1 {
		t.Fatalf("准备作业数量=%d，期望 1", jobCount)
	}
	job, err := st.ClaimTaskAssistPrepareJob(ctx, 10*time.Minute, 5)
	if err != nil || job == nil || job.TaskID != taskID || job.EventID != procKey || job.Attempts != 1 {
		t.Fatalf("认领准备作业失败：job=%+v err=%v", job, err)
	}
	if err := st.CompleteTaskAssistPrepareJob(ctx, job.ID); err != nil {
		t.Fatalf("完成准备作业失败：%v", err)
	}

	// 2) 质量审查不通过入站
	dup, err = st.HandleQualityReviewRejectedEvent(ctx, QualityReviewRejectedEvent{
		EventKey: qualKey, MessageID: "msg-2", ProjectCode: code, Title: "", Content: "缺签字页",
	})
	if err != nil || dup {
		t.Fatalf("处理质量事件失败：dup=%v err=%v", dup, err)
	}
	var qualTarget string
	if err := pool.QueryRow(ctx, `
		SELECT target_user_id FROM inbound_notice
		WHERE source='quality' AND external_event_id=$1`, qualKey).Scan(&qualTarget); err != nil {
		t.Fatal(err)
	}
	if qualTarget != userID {
		t.Fatalf("质量通知接收人=%s，期望项目经理 %s", qualTarget, userID)
	}
	if _, err := st.HandleProcurementPriceCompareEvent(ctx, ProcurementPriceCompareEvent{
		EventKey: prefix + "missing", MessageID: "msg-3", ProjectCode: "NO-SUCH-CODE", FileURL: "https://x/y.xlsx",
	}); !errors.Is(err, ErrInboundProjectNotFound) {
		t.Fatalf("未知项目应返回 ErrInboundProjectNotFound：%v", err)
	}

	// 3) 比价确认：决定与发件箱同一事务
	procNotice, err := st.GetInboundNoticeByEvent(ctx, "procurement", procKey)
	if err != nil || procNotice == nil {
		t.Fatalf("读取比价入站事项失败：%v", err)
	}
	decisionPayload := []byte(`{"messageId":"m","eventKey":"` + decideKey + `","eventType":"rd.price_compare.result"}`)
	decided, err := st.DecideInboundNoticeWithOutbox(ctx, procNotice.ID, userID, "已确认", "",
		&OutboxInsert{EventKey: decideKey, EventType: "rd.price_compare.result", TargetQueue: "q-production", Payload: decisionPayload},
		&TaskEventInput{TaskID: taskID, Type: "inbound_notice", Message: "确认", ActorID: userID, ActorName: "MQ Test User", Level: "info"})
	if err != nil || decided == nil || decided.Status != "已确认" {
		t.Fatalf("确认入站事项失败：decided=%+v err=%v", decided, err)
	}
	if again, err := st.DecideInboundNoticeWithOutbox(ctx, procNotice.ID, userID, "已确认", "", nil, nil); err != nil || again != nil {
		t.Fatalf("重复确认不应再次生效：again=%+v err=%v", again, err)
	}
	var outboxStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM mq_outbox WHERE event_key=$1`, decideKey).Scan(&outboxStatus); err != nil {
		t.Fatalf("确认后应写入发件箱：%v", err)
	}
	if outboxStatus != "pending" {
		t.Fatalf("发件箱初始状态=%q", outboxStatus)
	}

	// 4) 项目状态→已结束与发件箱同一事务
	statusPayload := []byte(`{"messageId":"m2","eventKey":"` + statusKey + `","eventType":"rd.project.closed"}`)
	var infoSnapshot ProjectStatusInfo
	if err := st.UpdateProjectStatusWithOutbox(ctx, projectID, "已结束",
		func(info ProjectStatusInfo, _ time.Time) ([]OutboxInsert, error) {
			infoSnapshot = info
			return []OutboxInsert{{
				EventKey: statusKey, EventType: "rd.project.closed",
				TargetQueue: "q-gmo", Payload: statusPayload,
			}}, nil
		}); err != nil {
		t.Fatalf("更新项目状态并发件失败：%v", err)
	}
	if infoSnapshot.PreviousStatus != "未开始" || infoSnapshot.Status != "已结束" || infoSnapshot.Code != code {
		t.Fatalf("状态快照不正确：%+v", infoSnapshot)
	}
	var projStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM project WHERE id=$1`, projectID).Scan(&projStatus); err != nil || projStatus != "已结束" {
		t.Fatalf("项目状态=%q err=%v", projStatus, err)
	}

	// 5) 发件箱认领与状态迁移
	rows, err := st.ClaimOutboxBatch(ctx, 10, time.Minute)
	if err != nil {
		t.Fatalf("认领发件箱失败：%v", err)
	}
	if len(rows) < 2 {
		t.Fatalf("应认领到至少两条发件箱消息，实际 %d", len(rows))
	}
	for _, row := range rows {
		if row.EventKey == decideKey || row.EventKey == statusKey {
			if err := st.MarkOutboxSent(ctx, row.ID); err != nil {
				t.Fatalf("标记已发送失败：%v", err)
			}
		}
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM mq_outbox WHERE event_key=$1`, statusKey).Scan(&outboxStatus); err != nil || outboxStatus != "sent" {
		t.Fatalf("发件箱应标记为 sent：%q err=%v", outboxStatus, err)
	}

	failKey := prefix + "fail"
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO mq_outbox (id, event_key, event_type, target_queue, payload)
		VALUES ($1, $2, 'x', 'q', '{}'::jsonb)`, NewID(), failKey); err != nil {
		t.Fatal(err)
	}
	var failID, failStatus string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT id FROM mq_outbox WHERE event_key=$1`, failKey).Scan(&failID); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkOutboxFailed(ctx, failID, "boom", 2, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT status, attempts FROM mq_outbox WHERE id=$1`, failID).Scan(&failStatus, &attempts); err != nil {
		t.Fatal(err)
	}
	if failStatus != "pending" || attempts != 1 {
		t.Fatalf("首次失败应为 pending/1：%s/%d", failStatus, attempts)
	}
	if err := st.MarkOutboxFailed(ctx, failID, "boom2", 2, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT status, attempts FROM mq_outbox WHERE id=$1`, failID).Scan(&failStatus, &attempts); err != nil {
		t.Fatal(err)
	}
	if failStatus != "failed" || attempts != 2 {
		t.Fatalf("达到上限应为 failed/2：%s/%d", failStatus, attempts)
	}
}

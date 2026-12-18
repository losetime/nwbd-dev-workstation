package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/assistprep"
	"nwbd-dev-workstation/internal/store"
)

// TestProcurementPriceCompareEventCreatesAssist 模拟采购比价 MQ 入站事件，验证持久化准备作业生成辅助任务。
// 需要 NWBD_TEST_DATABASE_URL，测试结束删除自建项目/任务/辅助任务/作业/幂等记录。
func TestProcurementPriceCompareEventCreatesAssist(t *testing.T) {
	dsn := os.Getenv("NWBD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 NWBD_TEST_DATABASE_URL，跳过数据库集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试库失败：%v", err)
	}
	defer pool.Close()
	st := store.New(pool)

	userID, projectID, taskID := store.NewID(), store.NewID(), store.NewID()
	code := "ASSTEST-" + taskID[len(taskID)-6:]
	eventID := "assist-e2e-" + taskID
	defer func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM mq_processed_event WHERE event_key = $1`, eventID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM task_assist_prepare_job WHERE task_id = $1`, taskID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM task_assist_task WHERE task_id = $1`, taskID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM inbound_notice WHERE task_id = $1`, taskID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM project_plan WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM task WHERE id = $1`, taskID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM project WHERE id = $1`, projectID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM app_user WHERE id = $1`, userID)
	}()

	contractServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="contract.pdf"`)
		_, _ = w.Write([]byte("%PDF-1.7 contract"))
	}))
	defer contractServer.Close()
	resultServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="result.xlsx"`)
		_, _ = w.Write([]byte("PK\x03\x04xlsx"))
	}))
	defer resultServer.Close()

	if _, err := pool.Exec(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name) VALUES ($1, $2, 'Assist E2E User')`,
		userID, "assist-e2e-"+taskID); err != nil {
		t.Fatalf("创建测试用户失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO project (id, code, name, type, contract_draft_url)
		VALUES ($1, $2, 'Assist E2E Project', '自研项目', $3)`,
		projectID, code, contractServer.URL); err != nil {
		t.Fatalf("创建测试项目失败：%v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO task (id, project_id, name, owner_id, task_type, task_type_code, status)
		VALUES ($1, $2, 'TT34 E2E 采购任务', $3, '采购与外包', 'TT34', '进行中')`,
		taskID, projectID, userID); err != nil {
		t.Fatalf("创建测试任务失败：%v", err)
	}
	planContent := []byte("PK\x03\x04plan")
	if _, err := pool.Exec(ctx, `
		INSERT INTO project_plan (project_id, file_name, content_type, size_bytes, content, file_path)
		VALUES ($1, '项目策划任务书.docx', 'application/octet-stream', $2, $3, '')`,
		projectID, len(planContent), planContent); err != nil {
		t.Fatalf("创建测试策划书失败：%v", err)
	}

	duplicate, err := st.HandleProcurementPriceCompareEvent(ctx, store.ProcurementPriceCompareEvent{
		EventKey: eventID, MessageID: "msg-" + eventID, ProjectCode: code,
		Title: "比价完成，请确认", FileURL: resultServer.URL + "/result.xlsx",
	})
	if err != nil || duplicate {
		t.Fatalf("处理 MQ 事件失败：duplicate=%v err=%v", duplicate, err)
	}

	preparer := assistprep.New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if n := preparer.ProcessJobsOnce(ctx); n != 1 {
		t.Fatalf("应处理 1 条准备作业，实际 %d", n)
	}
	assist, err := st.GetTaskAssist(ctx, taskID, store.TaskAssistKindProcurementReview)
	if err != nil || assist == nil {
		t.Fatalf("未生成辅助任务：%v", err)
	}
	if assist.Status != store.TaskAssistPending {
		t.Fatalf("辅助任务状态 = %q（error=%s）", assist.Status, assist.Error)
	}
	if assist.SourceEventID != eventID || assist.InputResultName != "result.xlsx" ||
		assist.InputContractName != "contract.pdf" || assist.InputPlanName != "项目策划任务书.docx" {
		t.Fatalf("辅助任务输入不正确：%+v", assist)
	}

	task, err := st.GetBoardTask(ctx, taskID)
	if err != nil || task == nil {
		t.Fatalf("读取任务失败：%v", err)
	}
	if task.Status != "进行中" {
		t.Fatalf("TT34 任务状态被改动：%s", task.Status)
	}
	if artifacts, err := st.ListArtifacts(ctx, taskID); err != nil {
		t.Fatalf("读取产出失败：%v", err)
	} else if len(artifacts) != 0 {
		t.Fatalf("辅助任务不应写产出，实际 %d 条", len(artifacts))
	}

	// 同一 eventKey 重复投递：幂等命中，不重复创建作业/覆盖辅助任务。
	duplicate, err = st.HandleProcurementPriceCompareEvent(ctx, store.ProcurementPriceCompareEvent{
		EventKey: eventID, MessageID: "msg2-" + eventID, ProjectCode: code,
		Title: "比价完成，请确认", FileURL: resultServer.URL + "/result.xlsx",
	})
	if err != nil || !duplicate {
		t.Fatalf("重复投递应返回 duplicate=true：duplicate=%v err=%v", duplicate, err)
	}
	if n := preparer.ProcessJobsOnce(ctx); n != 0 {
		t.Fatalf("重复投递不应再生成准备作业，实际处理 %d", n)
	}
	if assist2, _ := st.GetTaskAssist(ctx, taskID, store.TaskAssistKindProcurementReview); assist2 == nil ||
		assist2.SourceEventID != eventID {
		t.Fatalf("重复投递不应改写辅助任务：%+v", assist2)
	}
}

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

// TestPrepareProcurementAssist 需要真实测试库：设置 NWBD_TEST_DATABASE_URL 才执行。
// 使用测试库中任意一条任务挂载辅助任务，结束后删除测试数据。
func TestPrepareProcurementAssist(t *testing.T) {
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

	task, err := st.GetBoardTask(ctx, os.Getenv("NWBD_TEST_TASK_ID"))
	if err != nil || task == nil {
		var taskID string
		if err := pool.QueryRow(ctx, `SELECT id FROM task ORDER BY created_at LIMIT 1`).Scan(&taskID); err != nil {
			t.Skipf("测试库没有可挂载的任务：%v", err)
		}
		task, err = st.GetBoardTask(ctx, taskID)
		if err != nil || task == nil {
			t.Skipf("读取测试任务失败：%v", err)
		}
	}
	projectID := task.ProjectID
	kind := store.TaskAssistKindProcurementReview
	defer func() {
		_, _ = pool.Exec(context.Background(),
			`DELETE FROM task_assist_task WHERE task_id = $1 AND kind = $2`, task.ID, kind)
		_, _ = pool.Exec(context.Background(), `DELETE FROM project_plan WHERE project_id = $1`, projectID)
	}()

	planContent := []byte("PK\x03\x04plan-docx")
	if _, err := pool.Exec(ctx, `
		INSERT INTO project_plan (project_id, file_name, content_type, size_bytes, content, file_path)
		VALUES ($1, $2, $3, $4, $5, '')
		ON CONFLICT (project_id) DO UPDATE SET
			file_name = EXCLUDED.file_name, content_type = EXCLUDED.content_type,
			size_bytes = EXCLUDED.size_bytes, content = EXCLUDED.content, updated_at = now()`,
		projectID, "项目策划任务书.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		len(planContent), planContent); err != nil {
		t.Fatalf("保存测试策划书失败：%v", err)
	}

	resultServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="result.xlsx"`)
		_, _ = w.Write([]byte("PK\x03\x04xlsx"))
	}))
	defer resultServer.Close()
	contractServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="contract.pdf"`)
		_, _ = w.Write([]byte("%PDF-1.7 contract"))
	}))
	defer contractServer.Close()

	preparer := assistprep.New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	project := &store.Project{
		ID: projectID, Code: "ASSTEST-001", Name: "Assist Test Project",
		ContractDraftURL: contractServer.URL,
	}
	if err := preparer.Prepare(ctx, project, task, "event-integration", resultServer.URL+"/result"); err != nil {
		t.Fatalf("准备辅助任务失败：%v", err)
	}

	assist, err := st.GetTaskAssist(ctx, task.ID, kind)
	if err != nil || assist == nil {
		t.Fatalf("未生成辅助任务：%v", err)
	}
	if assist.Status != store.TaskAssistPending {
		t.Fatalf("状态 = %q，期望待执行；error=%s", assist.Status, assist.Error)
	}
	if assist.InputResultName != "result.xlsx" || len(assist.InputResult) == 0 {
		t.Fatalf("采购结果输入不正确：%q %d", assist.InputResultName, len(assist.InputResult))
	}
	if assist.InputContractName != "contract.pdf" || len(assist.InputContract) == 0 {
		t.Fatalf("合同输入不正确：%q %d", assist.InputContractName, len(assist.InputContract))
	}
	if assist.InputPlanName != "项目策划任务书.docx" || len(assist.InputPlan) == 0 {
		t.Fatalf("策划书输入不正确：%q %d", assist.InputPlanName, len(assist.InputPlan))
	}
	if assist.SourceEventID != "event-integration" {
		t.Fatalf("事件 ID = %q", assist.SourceEventID)
	}
}

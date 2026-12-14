package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/store"
)

// TestReceiveProcurementPriceCompareCreatesAssist 模拟采购比价入站，验证异步生成辅助任务。
// 需要 NWBD_TEST_DATABASE_URL，测试结束删除自建项目/任务/辅助任务。
func TestReceiveProcurementPriceCompareCreatesAssist(t *testing.T) {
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
	defer func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM task_assist_task WHERE task_id = $1`, taskID)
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

	a := &API{
		cfg: config.Config{
			ProcurementNotifyAppID: "assist-e2e-app", ProcurementNotifyAppSecret: "assist-e2e-secret",
		},
		store: st,
		log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	eventID := "assist-e2e-" + taskID
	payload, _ := json.Marshal(map[string]string{
		"appId": "assist-e2e-app", "appSecret": "assist-e2e-secret",
		"eventId": eventID, "projectCode": code,
		"title": "比价完成，请确认", "fileUrl": resultServer.URL + "/result.xlsx",
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/public/integrations/procurement/price-compare", bytes.NewReader(payload))
	a.receiveProcurementPriceCompare(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("入站接口返回 %d：%s", rec.Code, rec.Body.String())
	}

	var assist *store.TaskAssist
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		assist, err = st.GetTaskAssist(ctx, taskID, store.TaskAssistKindProcurementReview)
		if err == nil && assist != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if assist == nil {
		t.Fatalf("异步未生成辅助任务：%v", err)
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
	// 辅助任务不写 task_artifact：产出列表应为空。
	if artifacts, err := st.ListArtifacts(ctx, taskID); err != nil {
		t.Fatalf("读取产出失败：%v", err)
	} else if len(artifacts) != 0 {
		t.Fatalf("辅助任务不应写产出，实际 %d 条", len(artifacts))
	}

	// 同一 eventId 重复推送：inbound 去重，不覆盖辅助任务。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost,
		"/api/public/integrations/procurement/price-compare", bytes.NewReader(payload))
	a.receiveProcurementPriceCompare(rec, req)
	var envelope struct {
		Code string `json:"code"`
		Data struct {
			Duplicate bool `json:"duplicate"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &envelope)
	if !envelope.Data.Duplicate {
		t.Fatalf("同一 eventId 应返回 duplicate=true：%s", rec.Body.String())
	}
	if assist2, _ := st.GetTaskAssist(ctx, taskID, store.TaskAssistKindProcurementReview); assist2 == nil ||
		assist2.SourceEventID != eventID {
		t.Fatalf("重复推送不应改写辅助任务：%+v", assist2)
	}
}

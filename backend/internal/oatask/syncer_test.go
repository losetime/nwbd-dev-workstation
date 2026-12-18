package oatask

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	dbpkg "nwbd-dev-workstation/internal/db"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

func TestIsOATaskTypeEligible(t *testing.T) {
	for _, code := range []string{"TT01", "TT04", "TT18", "TT34"} {
		if !store.IsOATaskTypeEligible(code) {
			t.Fatalf("%s should be eligible", code)
		}
	}
	for _, code := range []string{"", "DT01", "DT04", "04", "TT00", "TT35", "TT1", "XT01"} {
		if store.IsOATaskTypeEligible(code) {
			t.Fatalf("%q should not be eligible", code)
		}
	}
}

func TestBuildCreateInputMapping(t *testing.T) {
	due := time.Date(2026, 12, 9, 0, 0, 0, 0, time.Local)
	data := &store.OATaskSyncData{
		TaskID: "TASK1", ProjectID: "P1", ProjectCode: "26HT112", ProjectName: "课程考核管理系统",
		TaskName: "项目策划", Description: "任务说明文本", TaskType: "项目策划", TaskTypeCode: "TT01",
		Stage: "项目策划", Priority: "P0", OwnerID: "u-owner", OwnerName: "负责人",
		OwnerStaffID: "U1011", OwnerDept: "研发部", OwnerStatus: "在职",
		CreatedBy: "u-creator", CreatorName: "创建人", CreatorStaffID: "U1000",
		CreatorDept: "研发部", CreatorStatus: "在职", PlanDue: &due, SubtaskTotal: 4, SubtaskDone: 1,
		Participants: []store.OASyncParticipant{
			{UserID: "u-owner", Name: "负责人", Dept: "研发部", StaffID: "U1011", Status: "在职"},
			{UserID: "u-creator", Name: "创建人", Dept: "研发部", StaffID: "U1000", Status: "在职"},
			{UserID: "u-member", Name: "成员", Dept: "研发部", StaffID: "U1015", Status: "在职"},
			{UserID: "u-member2", Name: "成员二", Dept: "研发部", StaffID: "U1015", Status: "在职"},
		},
	}
	input, skip, deferReason := buildCreateInput(data, "nwbd-task-create:TASK1")
	if skip != "" || deferReason != "" {
		t.Fatalf("unexpected skip=%q defer=%q", skip, deferReason)
	}
	if input.StaffID != "U1000" || input.OwnerStaffID != "U1011" {
		t.Fatalf("staff mapping wrong: %+v", input)
	}
	if input.Title != "[26HT112] 项目策划" {
		t.Fatalf("title=%q", input.Title)
	}
	if input.Prio != "URGENT" || input.Due != "2026-12-09" || input.Note != "由研发部工作台创建登记" {
		t.Fatalf("fields mapping wrong: %+v", input)
	}
	if input.Progress == nil || *input.Progress != 25 {
		t.Fatalf("progress mapping wrong: %v", input.Progress)
	}
	if len(input.MemberStaffIDs) != 1 || input.MemberStaffIDs[0] != "U1015" {
		t.Fatalf("members=%v", input.MemberStaffIDs)
	}
	if !strings.Contains(input.Description, "课程考核管理系统") || !strings.Contains(input.Description, "项目策划") {
		t.Fatalf("description=%q", input.Description)
	}
	if input.RequestID != "nwbd-task-create:TASK1" {
		t.Fatalf("requestId=%q", input.RequestID)
	}

	// P2 -> MID, no subtasks -> 10，creator 为空时回退 owner
	data.Priority = "P2"
	data.CreatedBy = ""
	data.CreatorStaffID = ""
	data.SubtaskTotal = 0
	data.SubtaskDone = 0
	input, skip, deferReason = buildCreateInput(data, "")
	if skip != "" || deferReason != "" || input.StaffID != "U1011" || input.Prio != "MID" || *input.Progress != 10 {
		t.Fatalf("fallback mapping wrong: input=%+v skip=%q defer=%q", input, skip, deferReason)
	}
}

func TestBuildCreateInputSkipsAndDefers(t *testing.T) {
	base := func() *store.OATaskSyncData {
		return &store.OATaskSyncData{
			TaskID: "T1", ProjectID: "P1", ProjectCode: "P", ProjectName: "项目", TaskName: "任务",
			TaskType: "任务", TaskTypeCode: "TT01", Priority: "P1",
			OwnerID: "o", OwnerStaffID: "U1", OwnerDept: "研发部", OwnerStatus: "在职", OwnerName: "负责人",
			CreatedBy: "c", CreatorStaffID: "U2", CreatorDept: "研发部", CreatorStatus: "在职", CreatorName: "创建人",
			Participants: []store.OASyncParticipant{
				{UserID: "o", Name: "负责人", Dept: "研发部", StaffID: "U1", Status: "在职"},
				{UserID: "c", Name: "创建人", Dept: "研发部", StaffID: "U2", Status: "在职"},
			},
		}
	}
	d := base()
	d.Participants = append(d.Participants, store.OASyncParticipant{UserID: "x", Name: "质量同事", Dept: "质量部", StaffID: "Q1", Status: "在职"})
	if _, skip, _ := buildCreateInput(d, "r"); !strings.Contains(skip, "非研发部") {
		t.Fatalf("expected non-dept skip, got %q", skip)
	}
	d = base()
	d.TaskTypeCode = "DT01"
	if _, skip, _ := buildCreateInput(d, "r"); !strings.Contains(skip, "TT01") {
		t.Fatalf("expected DT skip, got %q", skip)
	}
	d = base()
	d.TaskTypeCode = "04"
	if _, skip, _ := buildCreateInput(d, "r"); !strings.Contains(skip, "04") {
		t.Fatalf("expected 04 skip, got %q", skip)
	}
	d = base()
	d.Participants[1].StaffID = ""
	if _, skip, deferReason := buildCreateInput(d, "r"); skip != "" || !strings.Contains(deferReason, "staffId") {
		t.Fatalf("expected staffId defer, skip=%q defer=%q", skip, deferReason)
	}
}

type mockOA struct {
	mu            sync.Mutex
	createCalls   []map[string]any
	reportCalls   []map[string]any
	logCalls      []map[string]any
	deptCalls     []map[string]any
	staffCalls    []map[string]any
	createHandler func(call int, body map[string]any) (int, string)
	reportHandler func(call int, body map[string]any) (int, string)
	logsHandler   func(call int, body map[string]any) (int, string)
	deptHandler   func(body map[string]any) (int, string)
	staffHandler  func(body map[string]any) (int, string)
}

func (m *mockOA) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		m.mu.Lock()
		var status int
		var resp string
		switch r.URL.Path {
		case "/api/sso/tasks/create":
			call := len(m.createCalls)
			m.createCalls = append(m.createCalls, body)
			handler := m.createHandler
			m.mu.Unlock()
			if handler != nil {
				status, resp = handler(call, body)
			} else {
				status, resp = 200, `{"code":0,"message":"成功","data":{"id":1,"code":"D-1001","status":"IN_PROGRESS","progress":10}}`
			}
		case "/api/sso/tasks/report":
			call := len(m.reportCalls)
			m.reportCalls = append(m.reportCalls, body)
			handler := m.reportHandler
			m.mu.Unlock()
			if handler != nil {
				status, resp = handler(call, body)
			} else {
				status, resp = 200, `{"code":0,"message":"成功","data":{"code":"D-1001","status":"IN_PROGRESS","progress":10}}`
			}
		case "/api/sso/tasks/logs":
			call := len(m.logCalls)
			m.logCalls = append(m.logCalls, body)
			handler := m.logsHandler
			m.mu.Unlock()
			if handler != nil {
				status, resp = handler(call, body)
			} else {
				status, resp = 200, `{"code":0,"message":"成功","data":[{"id":2,"taskCode":"D-1001","event":"REJECTED","eventLabel":"非法回传被拒","toStatus":null,"progress":null,"note":"非法转移","loggedAt":"2026-12-18T15:35:00+08:00"}]}`
			}
		case "/api/sso/directory/depts":
			m.deptCalls = append(m.deptCalls, body)
			handler := m.deptHandler
			m.mu.Unlock()
			if handler != nil {
				status, resp = handler(body)
			} else {
				status, resp = 200, `{"code":0,"message":"成功","data":[{"deptName":"研发部","deptCode":"1","parentCode":"0","memberCount":1,"headStaffId":"U1","headName":"负责人"}]}`
			}
		case "/api/sso/directory/staff/query":
			m.staffCalls = append(m.staffCalls, body)
			handler := m.staffHandler
			m.mu.Unlock()
			if handler != nil {
				status, resp = handler(body)
			} else {
				status, resp = 200, `{"code":0,"message":"成功","data":[]}`
			}
		default:
			m.mu.Unlock()
			status, resp = 404, `{"code":40400,"message":"not found"}`
		}
		w.Header().Set("Content-Type", "application/json")
		if status == 0 {
			status = 200
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (m *mockOA) client(srv *httptest.Server) *oa.Client {
	return oa.NewClient(oa.Options{
		BaseURL: srv.URL, AppID: "wb_test", AppSecret: "secret",
		ConnectTimeout: time.Second, ReadTimeout: time.Second,
		Log: slog.New(slog.NewTextHandler(&strings.Builder{}, nil)),
	})
}

func lockDBTest(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect lock conn: %v", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(424242424)"); err != nil {
		t.Fatalf("advisory lock: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = conn.Exec(bg, "SELECT pg_advisory_unlock(424242424)")
		_ = conn.Close(bg)
	})
}

type dbEnv struct {
	pool    *pgxpool.Pool
	store   *store.Store
	prefix  string
	userIDs []string
	projSeq int
}

func setupDB(t *testing.T) *dbEnv {
	t.Helper()
	dsn := os.Getenv("NWBD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 NWBD_TEST_DATABASE_URL，跳过数据库集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)
	lockDBTest(t, ctx, dsn)
	if err := dbpkg.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}
	st := store.New(pool)
	st.SetOATaskSyncEnabled(true)
	return &dbEnv{pool: pool, store: st, prefix: fmt.Sprintf("oatask-%d", time.Now().UnixNano())}
}

func (e *dbEnv) cleanup(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	_, _ = e.pool.Exec(ctx, `DELETE FROM project WHERE code LIKE $1`, e.prefix+"%")
	_, _ = e.pool.Exec(ctx, `DELETE FROM app_user WHERE dingtalk_userid LIKE $1`, e.prefix+"%")
	_, _ = e.pool.Exec(ctx, `DELETE FROM app_user WHERE staff_id LIKE $1`, e.prefix+"%")
}

func (e *dbEnv) addUser(t *testing.T, key, name, dept, staffID string) string {
	t.Helper()
	id := store.NewID()
	ding := e.prefix + "-" + key
	var staff any
	if staffID != "" {
		staff = staffID
	}
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, staff_id, status)
		VALUES ($1, $2, $3, $4, $5, '在职')`, id, ding, name, dept, staff); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	e.userIDs = append(e.userIDs, id)
	return id
}

func (e *dbEnv) addProject(t *testing.T, managerID string) string {
	t.Helper()
	id := store.NewID()
	e.projSeq++
	code := e.prefix + "-P"
	if e.projSeq > 1 {
		code = fmt.Sprintf("%s-P%d", e.prefix, e.projSeq)
	}
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO project (id, code, name, type, contract_draft_url)
		VALUES ($1, $2, '总体对接测试项目', '自研项目', '')`, id, code); err != nil {
		t.Fatalf("insert project: %v", err)
	}
	if managerID != "" {
		if _, err := e.pool.Exec(context.Background(), `
			INSERT INTO project_member (id, project_id, user_id, project_role, status)
			VALUES ($1, $2, $3, '项目经理', '参与中')`, store.NewID(), id, managerID); err != nil {
			t.Fatalf("insert project member: %v", err)
		}
	}
	return id
}

func (e *dbEnv) addMember(t *testing.T, projectID, userID string) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO project_member (id, project_id, user_id, project_role, status)
		VALUES ($1, $2, $3, '研发', '参与中')
		ON CONFLICT (project_id, user_id) DO NOTHING`, store.NewID(), projectID, userID); err != nil {
		t.Fatalf("insert project member: %v", err)
	}
}

func newSyncer(e *dbEnv, srv *httptest.Server) *Syncer {
	return &Syncer{
		Store: e.store, Client: (&mockOA{}).client(srv),
		Log:       slog.New(slog.NewTextHandler(&strings.Builder{}, nil)),
		BaseDelay: time.Millisecond, MaxBackoff: 10 * time.Millisecond,
	}
}

func countOutbox(t *testing.T, e *dbEnv, taskID string) (total, pending int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `
		SELECT count(*), count(*) FILTER (WHERE status = 'pending')
		FROM oa_outbox WHERE task_id = $1`, taskID).Scan(&total, &pending); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	return total, pending
}

func TestDBTaskCreateSyncAndPayloadMapping(t *testing.T) {
	e := setupDB(t)
	t.Cleanup(func() { e.cleanup(t) })
	ctx := context.Background()
	owner := e.addUser(t, "owner", "负责人", "研发部", e.prefix+"-UO")
	creator := e.addUser(t, "creator", "创建人", "研发部", e.prefix+"-UC")
	member := e.addUser(t, "member", "成员", "研发部", e.prefix+"-UM")
	projectID := e.addProject(t, owner)
	e.addMember(t, projectID, creator)
	e.addMember(t, projectID, member)
	due := time.Date(2026, 12, 9, 0, 0, 0, 0, time.Local)

	mock := &mockOA{}
	srv := mock.server(t)
	taskID, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "项目策划", Description: "描述文本", Priority: "P1", Stage: "项目策划",
		OwnerID: owner, JobType: "项目经理", PlanDue: &due, CreatedBy: creator,
		TaskType: "项目策划", TaskTypeCode: "TT01", Source: "manual",
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	mirror, err := e.store.GetOATaskMirror(ctx, taskID)
	if err != nil || mirror == nil || mirror.SyncState != store.OAMirrorPending || mirror.OACode != "" {
		t.Fatalf("mirror after create=%+v err=%v", mirror, err)
	}
	total, pending := countOutbox(t, e, taskID)
	if total != 1 || pending != 1 {
		t.Fatalf("outbox total=%d pending=%d", total, pending)
	}
	syncer := newSyncer(e, srv)
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	if len(mock.createCalls) != 1 {
		t.Fatalf("create calls=%d", len(mock.createCalls))
	}
	body := mock.createCalls[0]
	if body["requestId"] != "nwbd-task-create:"+taskID {
		t.Fatalf("requestId=%v", body["requestId"])
	}
	if body["title"] != "["+e.prefix+"-P] 项目策划" {
		t.Fatalf("title=%v", body["title"])
	}
	if body["staffId"] != e.prefix+"-UC" || body["ownerStaffId"] != e.prefix+"-UO" {
		t.Fatalf("staff mapping wrong: %+v", body)
	}
	members, _ := body["memberStaffIds"].([]any)
	if len(members) != 1 || members[0] != e.prefix+"-UM" {
		t.Fatalf("memberStaffIds=%v", body["memberStaffIds"])
	}
	if body["prio"] != "HIGH" || body["due"] != "2026-12-09" || body["note"] != "由研发部工作台创建登记" {
		t.Fatalf("create body mapping wrong: %+v", body)
	}
	if progress, _ := body["progress"].(float64); progress != 10 {
		t.Fatalf("progress=%v", body["progress"])
	}
	desc, _ := body["description"].(string)
	for _, want := range []string{"总体对接测试项目", e.prefix + "-P", "项目策划", "TT01", "负责人"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("description missing %q: %s", want, desc)
		}
	}
	mirror, _ = e.store.GetOATaskMirror(ctx, taskID)
	if mirror.OACode != "D-1001" || mirror.SyncState != store.OAMirrorSynced || mirror.LastStatus != store.OAStatusInProgress {
		t.Fatalf("mirror after create send=%+v", mirror)
	}
	total, pending = countOutbox(t, e, taskID)
	if total != 1 || pending != 0 {
		t.Fatalf("outbox after create send total=%d pending=%d", total, pending)
	}
}

func TestDBCreateRetrySameRequestID(t *testing.T) {
	e := setupDB(t)
	t.Cleanup(func() { e.cleanup(t) })
	ctx := context.Background()
	owner := e.addUser(t, "owner", "负责人", "研发部", e.prefix+"-UO")
	projectID := e.addProject(t, owner)
	taskID, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "任务A", Priority: "P1", OwnerID: owner, CreatedBy: owner,
		TaskType: "编码", TaskTypeCode: "TT18", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	mock := &mockOA{
		createHandler: func(call int, body map[string]any) (int, string) {
			if call == 0 {
				return 500, `{"code":50000,"message":"系统繁忙","traceId":"t500"}`
			}
			return 200, `{"code":0,"message":"成功","data":{"id":2,"code":"D-2002","status":"IN_PROGRESS","progress":10}}`
		},
	}
	srv := mock.server(t)
	syncer := newSyncer(e, srv)
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	mirror, _ := e.store.GetOATaskMirror(ctx, taskID)
	if mirror.SyncState != store.OAMirrorPending || mirror.OACode != "" {
		t.Fatalf("mirror after retryable failure=%+v", mirror)
	}
	var status string
	var attempts int
	if err := e.pool.QueryRow(ctx, `SELECT status, attempts FROM oa_outbox WHERE task_id = $1`, taskID).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || attempts != 1 {
		t.Fatalf("outbox after failure status=%s attempts=%d", status, attempts)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE oa_outbox SET next_retry_at = now() - interval '1 second' WHERE task_id = $1`, taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(mock.createCalls) != 2 {
		t.Fatalf("create calls=%d", len(mock.createCalls))
	}
	if mock.createCalls[0]["requestId"] != mock.createCalls[1]["requestId"] {
		t.Fatalf("retry must reuse same requestId: %v vs %v", mock.createCalls[0]["requestId"], mock.createCalls[1]["requestId"])
	}
	mirror, _ = e.store.GetOATaskMirror(ctx, taskID)
	if mirror.OACode != "D-2002" || mirror.SyncState != store.OAMirrorSynced {
		t.Fatalf("mirror after eventual success=%+v", mirror)
	}
}

func TestDBReportNoCodeWaitsAndSentAfterCreate(t *testing.T) {
	e := setupDB(t)
	t.Cleanup(func() { e.cleanup(t) })
	ctx := context.Background()
	owner := e.addUser(t, "owner", "负责人", "研发部", e.prefix+"-UO")
	projectID := e.addProject(t, owner)
	taskID, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "任务B", Priority: "P1", OwnerID: owner, CreatedBy: owner,
		TaskType: "编码", TaskTypeCode: "TT18", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟 create 暂时 500：无 oa_code，状态变更入队的 report 不应发送。
	mock := &mockOA{
		createHandler: func(call int, body map[string]any) (int, string) {
			if call == 0 {
				return 500, `{"code":50000,"message":"系统繁忙"}`
			}
			return 200, `{"code":0,"message":"成功","data":{"id":3,"code":"D-3003","status":"IN_PROGRESS","progress":10}}`
		},
	}
	srv := mock.server(t)
	syncer := newSyncer(e, srv)
	if err := e.store.UpdateTaskStatus(ctx, taskID, "已延期", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(mock.reportCalls) != 0 {
		t.Fatalf("report must not be sent before create code: %d calls", len(mock.reportCalls))
	}
	if _, err := e.pool.Exec(ctx, `UPDATE oa_outbox SET next_retry_at = now() - interval '1 second' WHERE task_id = $1`, taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(mock.reportCalls) != 1 {
		t.Fatalf("expected 1 report after create success, got %d", len(mock.reportCalls))
	}
	if mock.reportCalls[0]["code"] != "D-3003" || mock.reportCalls[0]["event"] != "STATUS" || mock.reportCalls[0]["status"] != "SUSPENDED" {
		t.Fatalf("report body=%+v", mock.reportCalls[0])
	}
}

func TestDBReport409UsesLogsAndDoesNotRetry(t *testing.T) {
	e := setupDB(t)
	t.Cleanup(func() { e.cleanup(t) })
	ctx := context.Background()
	owner := e.addUser(t, "owner", "负责人", "研发部", e.prefix+"-UO")
	projectID := e.addProject(t, owner)
	taskID, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "任务C", Priority: "P1", OwnerID: owner, CreatedBy: owner,
		TaskType: "编码", TaskTypeCode: "TT18", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	mock := &mockOA{
		reportHandler: func(call int, body map[string]any) (int, string) {
			return 409, `{"code":40900,"message":"只有「进行中」的任务可回传进度（当前「已挂起」）","traceId":"t409"}`
		},
	}
	srv := mock.server(t)
	syncer := newSyncer(e, srv)
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpdateTaskStatus(ctx, taskID, "已延期", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(mock.reportCalls) != 1 || len(mock.logCalls) != 1 {
		t.Fatalf("report calls=%d logs calls=%d", len(mock.reportCalls), len(mock.logCalls))
	}
	if mock.logCalls[0]["code"] != "D-1001" {
		t.Fatalf("logs body=%+v", mock.logCalls[0])
	}
	var status string
	var lastErr string
	if err := e.pool.QueryRow(ctx, `SELECT status, last_error FROM oa_outbox WHERE task_id = $1 AND kind = 'report_status'`, taskID).Scan(&status, &lastErr); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || !strings.Contains(lastErr, "409") {
		t.Fatalf("outbox after 409 status=%s err=%s", status, lastErr)
	}
	mirror, _ := e.store.GetOATaskMirror(ctx, taskID)
	if !strings.Contains(mirror.LastError, "总体最新日志") {
		t.Fatalf("mirror last_error=%q", mirror.LastError)
	}
	// 再次处理不应重试 409
	if _, err := syncer.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(mock.reportCalls) != 1 {
		t.Fatalf("409 must not auto retry, calls=%d", len(mock.reportCalls))
	}
}

func TestDBStatusMappingEdges(t *testing.T) {
	e := setupDB(t)
	t.Cleanup(func() { e.cleanup(t) })
	ctx := context.Background()
	owner := e.addUser(t, "owner", "负责人", "研发部", e.prefix+"-UO")
	projectID := e.addProject(t, owner)
	codeSeq := 0
	createSynced := func(name string) string {
		taskID, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
			Name: name, Priority: "P1", OwnerID: owner, CreatedBy: owner,
			TaskType: "编码", TaskTypeCode: "TT18", Source: "manual",
		})
		if err != nil {
			t.Fatal(err)
		}
		codeSeq++
		code := fmt.Sprintf("D-%d", 7000+codeSeq)
		mock := &mockOA{
			createHandler: func(call int, body map[string]any) (int, string) {
				return 200, fmt.Sprintf(`{"code":0,"message":"成功","data":{"id":%d,"code":"%s","status":"IN_PROGRESS","progress":10}}`, codeSeq, code)
			},
		}
		srv := mock.server(t)
		if _, err := newSyncer(e, srv).ProcessOnce(ctx); err != nil {
			t.Fatal(err)
		}
		mirror, _ := e.store.GetOATaskMirror(ctx, taskID)
		if mirror.OACode == "" {
			t.Fatalf("task not synced: %+v", mirror)
		}
		return taskID
	}
	// 1) 延期：IN_PROGRESS -> SUSPENDED；重复延期不再回传
	task1 := createSynced("任务D")
	_, _ = e.pool.Exec(ctx, `DELETE FROM oa_outbox WHERE task_id = $1 AND kind <> 'create'`, task1)
	if err := e.store.UpdateTaskStatus(ctx, task1, "已延期", nil); err != nil {
		t.Fatal(err)
	}
	if total, _ := countOutbox(t, e, task1); total != 2 {
		t.Fatalf("expected create+status report, got %d", total)
	}
	if err := e.store.UpdateTaskStatus(ctx, task1, "已延期", nil); err != nil {
		t.Fatal(err)
	}
	if total, _ := countOutbox(t, e, task1); total != 2 {
		t.Fatalf("SUSPENDED->SUSPENDED must not enqueue, total=%d", total)
	}
	// 2) 已完成终态：COMPLETED 后不再回传任何事件
	if err := e.store.UpdateTaskStatus(ctx, task1, "进行中", nil); err != nil {
		t.Fatal(err)
	}
	if total, _ := countOutbox(t, e, task1); total != 3 {
		t.Fatalf("resume should enqueue STATUS IN_PROGRESS, total=%d", total)
	}
	if err := e.store.UpdateTaskStatus(ctx, task1, "已完成", nil); err != nil {
		t.Fatal(err)
	}
	if total, _ := countOutbox(t, e, task1); total != 4 {
		t.Fatalf("complete should enqueue COMPLETED, total=%d", total)
	}
	// 终态后再改状态不应入队
	if err := e.store.UpdateTaskStatus(ctx, task1, "已延期", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpdateTaskStatus(ctx, task1, "已完成", nil); err != nil {
		t.Fatal(err)
	}
	if total, _ := countOutbox(t, e, task1); total != 4 {
		t.Fatalf("COMPLETED is terminal, total=%d", total)
	}

	// 3) 取消仅当总体 IN_PROGRESS：已延期(总体 SUSPENDED)后取消不回传
	task2 := createSynced("任务E")
	_ = task2
	_, _ = e.pool.Exec(ctx, `DELETE FROM oa_outbox WHERE task_id = $1 AND kind <> 'create'`, task2)
	if err := e.store.UpdateTaskStatus(ctx, task2, "已延期", nil); err != nil {
		t.Fatal(err)
	}
	// 清空该 S US PENDED 报告模拟已发送，镜像已是 SUSPENDED
	_, _ = e.pool.Exec(ctx, `DELETE FROM oa_outbox WHERE task_id = $1 AND kind <> 'create'`, task2)
	if err := e.store.UpdateTaskStatus(ctx, task2, "已废弃", nil); err != nil {
		t.Fatal(err)
	}
	if total, _ := countOutbox(t, e, task2); total != 1 {
		t.Fatalf("cancel after SUSPENDED must not enqueue, total=%d", total)
	}

	// 4) 取消仅当 IN_PROGRESS：未开始/进行中直接取消 -> SUSPENDED + note 本地已取消
	task3 := createSynced("任务F")
	_, _ = e.pool.Exec(ctx, `DELETE FROM oa_outbox WHERE task_id = $1 AND kind <> 'create'`, task3)
	if err := e.store.UpdateTaskStatus(ctx, task3, "已废弃", nil); err != nil {
		t.Fatal(err)
	}
	var payloadText string
	if err := e.pool.QueryRow(ctx, `SELECT payload::text FROM oa_outbox WHERE task_id = $1 AND kind = 'report_status' ORDER BY created_at DESC LIMIT 1`, task3).Scan(&payloadText); err != nil {
		t.Fatal(err)
	}
	var payload store.OAReportPayload
	_ = json.Unmarshal([]byte(payloadText), &payload)
	if payload.Event != "STATUS" || payload.Status != "SUSPENDED" || !strings.Contains(payload.Note, "本地已取消") {
		t.Fatalf("cancel payload=%+v text=%s", payload, payloadText)
	}
}

func TestDBProgressMonotonicAndSkipped(t *testing.T) {
	e := setupDB(t)
	t.Cleanup(func() { e.cleanup(t) })
	ctx := context.Background()
	owner := e.addUser(t, "owner", "负责人", "研发部", e.prefix+"-UO")
	projectID := e.addProject(t, owner)
	taskID, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "任务G", Priority: "P1", OwnerID: owner, CreatedBy: owner,
		TaskType: "编码", TaskTypeCode: "TT18", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	mock := &mockOA{}
	srv := mock.server(t)
	if _, err := newSyncer(e, srv).ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	sub1, err := e.store.CreateSubtask(ctx, taskID, "子任务1", owner)
	if err != nil {
		t.Fatal(err)
	}
	sub2, err := e.store.CreateSubtask(ctx, taskID, "子任务2", owner)
	if err != nil {
		t.Fatal(err)
	}
	// 0/2 = 0 <= 初始 10，不产生 PROGRESS
	if n := countReports(t, e, taskID, "report_progress"); n != 0 {
		t.Fatalf("no progress report expected, got %d", n)
	}
	done := true
	if _, err := e.store.UpdateSubtask(ctx, taskID, sub1.ID, "", &done, owner); err != nil {
		t.Fatal(err)
	}
	if n := countReports(t, e, taskID, "report_progress"); n != 1 {
		t.Fatalf("expected progress 50 report, got %d", n)
	}
	if _, err := e.store.UpdateSubtask(ctx, taskID, sub2.ID, "", &done, owner); err != nil {
		t.Fatal(err)
	}
	if n := countReports(t, e, taskID, "report_progress"); n != 2 {
		t.Fatalf("expected progress 100 report, got %d", n)
	}
	// 回退到 50：非单调，不再入队
	undone := false
	if _, err := e.store.UpdateSubtask(ctx, taskID, sub2.ID, "", &undone, owner); err != nil {
		t.Fatal(err)
	}
	if n := countReports(t, e, taskID, "report_progress"); n != 2 {
		t.Fatalf("progress regression must not enqueue, got %d", n)
	}
	var firstPayload string
	if err := e.pool.QueryRow(ctx, `SELECT payload::text FROM oa_outbox WHERE task_id = $1 AND kind = 'report_progress' ORDER BY created_at ASC, request_id ASC LIMIT 1`, taskID).Scan(&firstPayload); err != nil {
		t.Fatal(err)
	}
	var payload store.OAReportPayload
	_ = json.Unmarshal([]byte(firstPayload), &payload)
	if payload.Event != "PROGRESS" || payload.Progress == nil || *payload.Progress != 50 {
		t.Fatalf("first progress payload=%s", firstPayload)
	}
	if !strings.Contains(payload.RequestID, ":PROGRESS:50") {
		t.Fatalf("progress requestId=%s", payload.RequestID)
	}
	// 完成后不再回传 PROGRESS
	if err := e.store.UpdateTaskStatus(ctx, taskID, "已完成", nil); err != nil {
		t.Fatal(err)
	}
	before := countReports(t, e, taskID, "report_progress")
	if _, err := e.store.UpdateSubtask(ctx, taskID, sub1.ID, "", &undone, owner); err != nil {
		t.Fatal(err)
	}
	if after := countReports(t, e, taskID, "report_progress"); after != before {
		t.Fatalf("no PROGRESS after completion, before=%d after=%d", before, after)
	}
}

func countReports(t *testing.T, e *dbEnv, taskID, kind string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM oa_outbox WHERE task_id = $1 AND kind = $2`, taskID, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDBSkippedNonRDAndDTAndMissingStaffDefer(t *testing.T) {
	e := setupDB(t)
	t.Cleanup(func() { e.cleanup(t) })
	ctx := context.Background()
	owner := e.addUser(t, "owner", "负责人", "研发部", e.prefix+"-UO")
	quality := e.addUser(t, "quality", "质量同事", "质量部", e.prefix+"-UQ")
	noStaff := e.addUser(t, "nostaff", "无工号成员", "研发部", "")
	projectID := e.addProject(t, owner)
	e.addMember(t, projectID, quality)
	e.addMember(t, projectID, noStaff)

	// 1) 含非研发部参与人 -> mirror skipped，无发件箱
	taskCross, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "跨部门任务", Priority: "P1", OwnerID: owner, CreatedBy: owner,
		TaskType: "编码", TaskTypeCode: "TT18", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	mirror, _ := e.store.GetOATaskMirror(ctx, taskCross)
	if mirror == nil || mirror.SyncState != store.OAMirrorSkipped || !strings.Contains(mirror.LastError, "质量部") {
		t.Fatalf("cross-dept mirror=%+v", mirror)
	}
	if total, _ := countOutbox(t, e, taskCross); total != 0 {
		t.Fatalf("cross-dept should not enqueue, total=%d", total)
	}

	// 2) DT01 日常任务不登记（无 mirror / outbox）
	taskDT, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "部门其他", Priority: "P1", OwnerID: owner, CreatedBy: owner,
		TaskType: "部门其他", TaskTypeCode: "DT01", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	if mirror, _ := e.store.GetOATaskMirror(ctx, taskDT); mirror != nil {
		t.Fatalf("DT task should not have mirror: %+v", mirror)
	}
	if total, _ := countOutbox(t, e, taskDT); total != 0 {
		t.Fatalf("DT task should not enqueue, total=%d", total)
	}

	// 3) 非标准 04 类型不登记
	task04, err := e.store.CreateTask(ctx, projectID, store.TaskInput{
		Name: "04 审批类", Priority: "P1", OwnerID: owner, CreatedBy: owner,
		TaskType: "审批", TaskTypeCode: "04", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	if mirror, _ := e.store.GetOATaskMirror(ctx, task04); mirror != nil {
		t.Fatalf("04 task should not have mirror")
	}

	// 4) 参与人缺少 staff_id：入队但 worker 延后重试，不调用总体
	project2 := e.addProject(t, noStaff)
	taskMissing, err := e.store.CreateTask(ctx, project2, store.TaskInput{
		Name: "缺工号任务", Priority: "P1", OwnerID: noStaff, CreatedBy: noStaff,
		TaskType: "编码", TaskTypeCode: "TT18", Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	mock := &mockOA{}
	srv := mock.server(t)
	if _, err := newSyncer(e, srv).ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(mock.createCalls) != 0 {
		t.Fatalf("missing staff_id should defer, got %d create calls", len(mock.createCalls))
	}
	var status, lastErr string
	if err := e.pool.QueryRow(ctx, `SELECT status, last_error FROM oa_outbox WHERE task_id = $1 AND kind = 'create'`, taskMissing).Scan(&status, &lastErr); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || !strings.Contains(lastErr, "staffId") {
		t.Fatalf("deferred outbox status=%s err=%s", status, lastErr)
	}
}

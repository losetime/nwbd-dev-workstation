package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

	"nwbd-dev-workstation/internal/config"
	dbpkg "nwbd-dev-workstation/internal/db"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

func TestMatchOACheckSpec(t *testing.T) {
	cases := []struct {
		method, path, body string
		domain, action     string
		secrecy            string
		kind, id           string
	}{
		{"POST", "/api/projects", "", "dtask", "CREATE", "CONFIDENTIAL", "none", ""},
		{"PATCH", "/api/projects/p1", "", "dtask", "EDIT", "CONFIDENTIAL", "project", "p1"},
		{"DELETE", "/api/projects/p1", "", "dtask", "DELETE", "INTERNAL", "project", "p1"},
		{"POST", "/api/projects/p1/tasks", "", "dtask", "CREATE", "INTERNAL", "project", "p1"},
		{"POST", "/api/projects/p1/risks", "", "dtask", "CREATE", "INTERNAL", "project", "p1"},
		{"POST", "/api/projects/p1/changes", "", "dtask", "CREATE", "INTERNAL", "project", "p1"},
		{"PATCH", "/api/risks/r1", "", "dtask", "EDIT", "INTERNAL", "risk", "r1"},
		{"POST", "/api/issues", "", "help", "CREATE", "INTERNAL", "none", ""},
		{"POST", "/api/issues/i1/archive", "", "help", "EDIT", "INTERNAL", "issue", "i1"},
		{"PATCH", "/api/todos/t1/done", "", "dtask", "APPROVE", "INTERNAL", "none", ""},
		{"PATCH", "/api/my/tasks/t1", `{"name":"x"}`, "dtask", "EDIT", "INTERNAL", "task", "t1"},
		{"PATCH", "/api/my/tasks/t1", `{"owner_id":"u2"}`, "dtask", "ASSIGN", "INTERNAL", "task", "t1"},
		{"PATCH", "/api/my/tasks/t1/status", "", "dtask", "EDIT", "INTERNAL", "task", "t1"},
		{"POST", "/api/my/tasks/t1/complete", "", "dtask", "EDIT", "INTERNAL", "task", "t1"},
		{"POST", "/api/my/tasks/t1/subtasks", "", "dtask", "EDIT", "INTERNAL", "task", "t1"},
		{"POST", "/api/task-types", "", "org", "CONFIGURE", "INTERNAL", "none", ""},
		{"PATCH", "/api/users/u1", "", "org", "CONFIGURE", "INTERNAL", "none", ""},
		{"PATCH", "/api/admin/agents/a1", "", "dtask", "CONFIGURE", "INTERNAL", "none", ""},
		{"PATCH", "/api/admin/decisions/d1", "", "dtask", "APPROVE", "INTERNAL", "none", ""},
		{"POST", "/api/projects/p1/decisions/d1", "", "dtask", "APPROVE", "INTERNAL", "project", "p1"},
		{"POST", "/api/inbound-notices/n1/confirm", "", "dtask", "APPROVE", "INTERNAL", "none", ""},
	}
	for _, tc := range cases {
		spec, ok := matchOACheckSpec(tc.method, tc.path, []byte(tc.body))
		if !ok {
			t.Fatalf("%s %s should be mapped", tc.method, tc.path)
		}
		if spec.Domain != tc.domain || spec.Action != tc.action || spec.Secrecy != tc.secrecy ||
			spec.ResourceKind != tc.kind || spec.ResourceID != tc.id {
			t.Fatalf("%s %s => %+v, want %s/%s/%s/%s/%s", tc.method, tc.path, spec,
				tc.domain, tc.action, tc.secrecy, tc.kind, tc.id)
		}
	}
	if _, ok := matchOACheckSpec("POST", "/api/unknown-write", nil); ok {
		t.Fatalf("unknown write route must not be mapped")
	}
	if !oaCheckExcluded("/api/auth/sso/exchange") || !oaCheckExcluded("/api/auth/oa-return") || !oaCheckExcluded("/api/notifications/read-all") {
		t.Fatalf("auth/notification paths should be excluded")
	}
}

type checkCapture struct {
	mu    sync.Mutex
	calls []map[string]any
}

func (c *checkCapture) handler(status int, resp string, delay time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sso/check" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.mu.Lock()
		c.calls = append(c.calls, body)
		c.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		w.Header().Set("Content-Type", "application/json")
		if status >= 400 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(resp))
	}
}

func (c *checkCapture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

func setupAPITest(t *testing.T) (*API, *store.Store, *pgxpool.Pool, string, string, string, func()) {
	t.Helper()
	dsn := os.Getenv("NWBD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 NWBD_TEST_DATABASE_URL，跳过数据库集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	lockConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect lock: %v", err)
	}
	if _, err := lockConn.Exec(ctx, "SELECT pg_advisory_lock(424242424)"); err != nil {
		t.Fatalf("advisory lock: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = lockConn.Exec(bg, "SELECT pg_advisory_unlock(424242424)")
		_ = lockConn.Close(bg)
	})
	if err := dbpkg.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st := store.New(pool)
	prefix := fmt.Sprintf("apitest-%d", time.Now().UnixNano())
	ownerID := store.NewID()
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM project WHERE code = $1`, prefix+"-P")
		_, _ = pool.Exec(bg, `DELETE FROM app_user WHERE dingtalk_userid = $1`, prefix+"-ding")
		pool.Close()
	})
	if _, err := pool.Exec(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, staff_id, status)
		VALUES ($1, $2, '测试用户', '研发部', $3, '在职')`, ownerID, prefix+"-ding", prefix+"-ST"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	projectID := store.NewID()
	if _, err := pool.Exec(ctx, `
		INSERT INTO project (id, code, name, type, contract_draft_url)
		VALUES ($1, $2, '接口权限测试项目', '自研项目', '')`, projectID, prefix+"-P"); err != nil {
		t.Fatalf("insert project: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO project_member (id, project_id, user_id, project_role, status)
		VALUES ($1, $2, $3, '项目经理', '参与中')`, store.NewID(), projectID, ownerID); err != nil {
		t.Fatalf("insert member: %v", err)
	}
	taskID := store.NewID()
	if _, err := pool.Exec(ctx, `
		INSERT INTO task (id, project_id, name, owner_id, task_type, task_type_code, status, created_by)
		VALUES ($1, $2, '接口权限测试任务', $3, '编码', 'TT18', '进行中', $3)`, taskID, projectID, ownerID); err != nil {
		t.Fatalf("insert task: %v", err)
	}
	api := &API{
		cfg:   config.Config{OAEnabled: true, OAWorkspace: "rd"},
		store: st,
		log:   slog.New(slog.NewTextHandler(&strings.Builder{}, nil)),
	}
	return api, st, pool, ownerID, projectID, taskID, nil
}

func callWithUser(api *API, method, path, body string, user store.Person, next *bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), authContextKey{}, user))
	rec := httptest.NewRecorder()
	handler := api.withOACheck(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if next != nil {
			*next = true
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":"OK"}`))
	}))
	handler.ServeHTTP(rec, req)
	return rec
}

func TestWithOACheckAllowDenyAndErrors(t *testing.T) {
	api, st, _, ownerID, projectID, taskID, _ := setupAPITest(t)
	owner, err := st.GetPerson(context.Background(), ownerID)
	if err != nil || owner == nil {
		t.Fatalf("load owner: %v", err)
	}
	// 1) 允许：项目创建（CONFIDENTIAL / dtask CREATE）
	cap := &checkCapture{}
	srv := httptest.NewServer(cap.handler(200, `{"code":0,"message":"成功","data":{"allowed":true,"reason":"","ruleId":"ALLOW","requestId":"r1","decidedAt":"now"}}`, 0))
	defer srv.Close()
	api.oa = oa.NewClient(oa.Options{BaseURL: srv.URL, AppID: "a", AppSecret: "b", Log: slog.Default()})
	next := false
	rec := callWithUser(api, "POST", "/api/projects", `{"code":"X"}`, *owner, &next)
	if rec.Code != http.StatusOK || !next {
		t.Fatalf("allow case rec=%d next=%v body=%s", rec.Code, next, rec.Body.String())
	}
	if cap.count() != 1 {
		t.Fatalf("check calls=%d", cap.count())
	}
	body := cap.calls[0]
	if body["staffId"] != owner.StaffID || body["domain"] != "dtask" || body["action"] != "CREATE" ||
		body["secrecy"] != "CONFIDENTIAL" || body["resourceDeptId"] != "研发部" {
		t.Fatalf("check body=%+v", body)
	}
	if body["taskRelatedToSubject"] != true {
		t.Fatalf("project create should be related to creator: %+v", body)
	}

	// 2) 拒绝：allowed=false -> 403 + 总体 reason
	srvDeny := httptest.NewServer(cap.handler(200, `{"code":0,"message":"成功","data":{"allowed":false,"reason":"员工缺少 EV 角色","ruleId":"NO_RULE","requestId":"r2","decidedAt":"now"}}`, 0))
	defer srvDeny.Close()
	api.oa = oa.NewClient(oa.Options{BaseURL: srvDeny.URL, AppID: "a", AppSecret: "b"})
	next = false
	rec = callWithUser(api, "PATCH", "/api/my/tasks/"+taskID+"/status", `{"status":"已完成"}`, *owner, &next)
	if rec.Code != http.StatusForbidden || next {
		t.Fatalf("deny case rec=%d next=%v", rec.Code, next)
	}
	var env struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Message != "员工缺少 EV 角色" || env.Code != "OA_DENIED" {
		t.Fatalf("deny envelope=%+v", env)
	}

	// 3) 服务 5xx -> 503 失败关闭
	srv500 := httptest.NewServer(cap.handler(500, `{"code":50000,"message":"系统内部错误"}`, 0))
	defer srv500.Close()
	api.oa = oa.NewClient(oa.Options{BaseURL: srv500.URL, AppID: "a", AppSecret: "b"})
	next = false
	rec = callWithUser(api, "PATCH", "/api/my/tasks/"+taskID+"/status", `{"status":"已完成"}`, *owner, &next)
	if rec.Code != http.StatusServiceUnavailable || next {
		t.Fatalf("5xx case rec=%d next=%v", rec.Code, next)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Message != "权限校验服务暂不可用，请稍后重试" {
		t.Fatalf("5xx message=%q", env.Message)
	}

	// 4) 超时 -> 503 失败关闭
	srvSlow := httptest.NewServer(cap.handler(200, `{"code":0,"message":"成功","data":{"allowed":true}}`, 250*time.Millisecond))
	defer srvSlow.Close()
	api.oa = oa.NewClient(oa.Options{BaseURL: srvSlow.URL, AppID: "a", AppSecret: "b", ConnectTimeout: 50 * time.Millisecond, ReadTimeout: 50 * time.Millisecond})
	next = false
	rec = callWithUser(api, "PATCH", "/api/my/tasks/"+taskID+"/status", `{"status":"已完成"}`, *owner, &next)
	if rec.Code != http.StatusServiceUnavailable || next {
		t.Fatalf("timeout case rec=%d next=%v", rec.Code, next)
	}

	// 5) 任务转派 PATCH owner_id -> ASSIGN，且资源归属/相关性正确
	cap2 := &checkCapture{}
	srv2 := httptest.NewServer(cap2.handler(200, `{"code":0,"message":"成功","data":{"allowed":true}}`, 0))
	defer srv2.Close()
	api.oa = oa.NewClient(oa.Options{BaseURL: srv2.URL, AppID: "a", AppSecret: "b"})
	next = false
	rec = callWithUser(api, "PATCH", "/api/my/tasks/"+taskID, `{"owner_id":"u-other"}`, *owner, &next)
	if rec.Code != http.StatusOK || !next || len(cap2.calls) != 1 {
		t.Fatalf("assign case rec=%d next=%v calls=%d", rec.Code, next, len(cap2.calls))
	}
	if cap2.calls[0]["action"] != "ASSIGN" || cap2.calls[0]["resourceOwnerId"] != owner.StaffID || cap2.calls[0]["taskRelatedToSubject"] != true {
		t.Fatalf("assign check body=%+v", cap2.calls[0])
	}

	// 6) GET 不调用 check
	before := cap2.count()
	next = false
	rec = callWithUser(api, "GET", "/api/projects/"+projectID, "", *owner, &next)
	if rec.Code != http.StatusOK || !next || cap2.count() != before {
		t.Fatalf("GET must skip check")
	}

	// 7) 未绑定 staffId -> 403 且不调用总体
	noStaff := *owner
	noStaff.StaffID = ""
	before = cap2.count()
	next = false
	rec = callWithUser(api, "PATCH", "/api/my/tasks/"+taskID+"/status", `{"status":"已完成"}`, noStaff, &next)
	if rec.Code != http.StatusForbidden || next || cap2.count() != before {
		t.Fatalf("no staffId case rec=%d next=%v calls=%d", rec.Code, next, cap2.count())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Code != "OA_STAFF_MISSING" {
		t.Fatalf("no staff code=%q", env.Code)
	}

	// 8) 4xx（如 403）透传总体 message 为 403
	srv403 := httptest.NewServer(cap2.handler(403, `{"code":40300,"message":"工作台凭据无效或已停用"}`, 0))
	defer srv403.Close()
	api.oa = oa.NewClient(oa.Options{BaseURL: srv403.URL, AppID: "a", AppSecret: "b"})
	next = false
	rec = callWithUser(api, "POST", "/api/projects/"+projectID+"/risks", `{}`, *owner, &next)
	if rec.Code != http.StatusForbidden || next {
		t.Fatalf("403 case rec=%d next=%v", rec.Code, next)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Message != "工作台凭据无效或已停用" {
		t.Fatalf("403 message=%q", env.Message)
	}
}

func TestWithOACheckDisabledSkips(t *testing.T) {
	api, st, _, ownerID, _, _, _ := setupAPITest(t)
	api.cfg.OAEnabled = false
	owner, _ := st.GetPerson(context.Background(), ownerID)
	next := false
	rec := callWithUser(api, "PATCH", "/api/my/tasks/any/status", `{}`, *owner, &next)
	if rec.Code != http.StatusOK || !next {
		t.Fatalf("disabled flag must skip check: rec=%d next=%v", rec.Code, next)
	}
}

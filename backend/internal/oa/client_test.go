package oa

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mockClient(t *testing.T, handler http.HandlerFunc, logBuf *bytes.Buffer) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	var logger *slog.Logger
	if logBuf != nil {
		logger = slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	} else {
		logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	}
	return NewClient(Options{
		BaseURL:        srv.URL,
		AppID:          "wb_test_app",
		AppSecret:      "super-secret-value",
		Workspace:      "rd",
		ConnectTimeout: 200 * time.Millisecond,
		ReadTimeout:    200 * time.Millisecond,
		Log:            logger,
	})
}

func TestExchangeSuccessAndTraceHeaders(t *testing.T) {
	var logs bytes.Buffer
	var gotTrace string
	var gotBody map[string]any
	client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/sso/exchange" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotTrace = r.Header.Get("X-Trace-Id")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Trace-Id", "header-trace")
		_, _ = w.Write([]byte(`{
			"code":0,"message":"成功","traceId":"body-trace","timestamp":1766028000000,
			"data":{
				"staffId":"U1011","name":"朱凯亮","deptId":"研发部","subUnitId":null,
				"roleIds":["R_STAFF"],"workspace":"rd",
				"capabilities":[{"capabilityCode":"task-board","name":"任务列表/详情","menu":"/tasks","domain":"dtask","actions":["VIEW","CREATE","EDIT"],"version":"1"}],
				"dingtalkUserId":null
			}
		}`))
	}, &logs)

	identity, err := client.Exchange(context.Background(), "ticket-abc-123")
	if err != nil {
		t.Fatalf("Exchange error: %v", err)
	}
	if identity.StaffID != "U1011" || identity.DeptID != "研发部" || identity.Workspace != "rd" {
		t.Fatalf("unexpected identity: %+v", identity)
	}
	if identity.DingtalkID() != "" || identity.SubUnit() != "" {
		t.Fatalf("expected empty nullable fields")
	}
	if len(identity.Capabilities) != 1 || identity.Capabilities[0].Version.String() != "1" {
		t.Fatalf("unexpected capabilities: %+v", identity.Capabilities)
	}
	if len(gotTrace) != 16 || strings.ContainsAny(gotTrace, "ghijklmnopqrstuvwxyz") {
		t.Fatalf("expected 16-hex trace id, got %q", gotTrace)
	}
	if gotBody["appId"] != "wb_test_app" || gotBody["appSecret"] != "super-secret-value" || gotBody["ticket"] != "ticket-abc-123" {
		t.Fatalf("unexpected request body: %+v", gotBody)
	}
	if strings.Contains(logs.String(), "super-secret-value") || strings.Contains(logs.String(), "ticket-abc-123") {
		t.Fatalf("logs must not contain secret or ticket: %s", logs.String())
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name        string
		httpStatus  int
		body        string
		wantStatus  int
		wantCode    int
		wantMessage string
		retryable   bool
	}{
		{"400", 400, `{"code":40000,"message":"参数不合法","data":null,"traceId":"t400"}`, 400, 40000, "参数不合法", false},
		{"401", 401, `{"code":40100,"message":"票据无效、已过期或已被使用","data":null,"traceId":"t401"}`, 401, 40100, "票据无效、已过期或已被使用", false},
		{"403", 403, `{"code":40300,"message":"无权限","data":null,"traceId":"t403"}`, 403, 40300, "无权限", false},
		{"404", 404, `{"code":40400,"message":"未找到在职人员","data":null,"traceId":"t404"}`, 404, 40400, "未找到在职人员", false},
		{"409", 409, `{"code":40900,"message":"状态冲突","data":null,"traceId":""}`, 409, 40900, "状态冲突", false},
		{"500", 500, `{"code":50000,"message":"系统内部错误","data":null,"traceId":"t500"}`, 500, 50000, "系统内部错误", true},
		{"http500-no-envelope", 502, `<html>bad gateway</html>`, 502, 0, "总体工作台返回错误（HTTP 502）", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tc.httpStatus >= 400 {
					w.WriteHeader(tc.httpStatus)
				}
				_, _ = w.Write([]byte(tc.body))
			}, nil)
			_, err := client.Check(context.Background(), CheckInput{StaffID: "U1", Domain: "dtask", Action: "EDIT", Secrecy: "INTERNAL"})
			if err == nil {
				t.Fatalf("expected error")
			}
			apiErr, ok := AsAPIError(err)
			if !ok {
				t.Fatalf("expected APIError, got %T: %v", err, err)
			}
			if apiErr.HTTPStatus != tc.wantStatus || apiErr.Code != tc.wantCode || apiErr.Message != tc.wantMessage {
				t.Fatalf("got status=%d code=%d msg=%q, want %d/%d/%q",
					apiErr.HTTPStatus, apiErr.Code, apiErr.Message, tc.wantStatus, tc.wantCode, tc.wantMessage)
			}
			if apiErr.IsRetryable() != tc.retryable {
				t.Fatalf("retryable=%v, want %v", apiErr.IsRetryable(), tc.retryable)
			}
		})
	}
}

func TestCheckAllowedFalseIsSuccessEnvelope(t *testing.T) {
	client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"allowed":false,"reason":"员工缺少 EV 角色","ruleId":"NO_RULE","requestId":"chk-1","decidedAt":"2026-12-18T11:20:00+08:00"},"traceId":"t","timestamp":1}`))
	}, nil)
	result, err := client.Check(context.Background(), CheckInput{
		StaffID: "U1", Domain: "dtask", Action: "EDIT", Secrecy: "INTERNAL",
		ResourceDeptID: "研发部", TaskRelatedToSubject: true,
	})
	if err != nil {
		t.Fatalf("Check error: %v", err)
	}
	if result.Allowed || result.Reason != "员工缺少 EV 角色" || result.RuleID != "NO_RULE" {
		t.Fatalf("unexpected check result: %+v", result)
	}
}

func TestMalformedSuccessAndTimeout(t *testing.T) {
	client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	}, nil)
	_, err := client.Check(context.Background(), CheckInput{})
	apiErr, ok := AsAPIError(err)
	if !ok || !apiErr.Malformed || apiErr.IsRetryable() {
		t.Fatalf("expected non-retryable malformed error, got %#v", apiErr)
	}

	slow := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(400 * time.Millisecond)
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}, nil)
	_, err = slow.Check(context.Background(), CheckInput{})
	apiErr, ok = AsAPIError(err)
	if !ok || !apiErr.Network || !apiErr.IsRetryable() {
		t.Fatalf("expected retryable network/timeout error, got %#v", apiErr)
	}
}

func TestNetworkErrorRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	client := NewClient(Options{BaseURL: url, AppID: "a", AppSecret: "b", ConnectTimeout: 100 * time.Millisecond, ReadTimeout: 100 * time.Millisecond})
	_, err := client.TasksCreate(context.Background(), TaskCreateInput{StaffID: "U1", Title: "x", RequestID: "r1"})
	apiErr, ok := AsAPIError(err)
	if !ok || !apiErr.IsRetryable() || !apiErr.Network {
		t.Fatalf("expected retryable network error, got %#v", apiErr)
	}
}

func TestCapabilitiesRegistryAndReport(t *testing.T) {
	caps := RegistryCapabilities()
	if len(caps) != 9 {
		t.Fatalf("expected 9 capabilities, got %d", len(caps))
	}
	want := map[string]string{
		"project-board": "dtask", "task-board": "dtask", "todo-center": "dtask",
		"resource-view": "dtask", "risk-board": "dtask", "change-board": "dtask",
		"help-center": "help", "admin-console": "org", "agent-center": "dtask",
	}
	for code, domain := range want {
		cap, ok := CapabilityByCode(code)
		if !ok {
			t.Fatalf("missing capability %s", code)
		}
		if cap.Domain != domain || cap.Version != 1 || len(cap.Actions) == 0 {
			t.Fatalf("capability %s invalid: %+v", code, cap)
		}
	}
	if _, ok := CapabilityByCode("missing"); ok {
		t.Fatalf("unexpected capability")
	}

	var body map[string]any
	client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sso/capabilities/report" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"registered":0,"added":["project-board"],"changed":[],"unchanged":[],"drift":[]}}`))
	}, nil)
	result, err := client.ReportCapabilities(context.Background(), caps)
	if err != nil {
		t.Fatalf("ReportCapabilities error: %v", err)
	}
	if result.Registered != 0 || len(result.Added) != 1 || result.Added[0] != "project-board" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, hasWorkspace := body["workspace"]; hasWorkspace {
		t.Fatalf("capabilities/report request must not include workspace")
	}
	rawCaps, _ := body["capabilities"].([]any)
	if len(rawCaps) != 9 {
		t.Fatalf("expected 9 capabilities in request, got %d", len(rawCaps))
	}
	first := rawCaps[0].(map[string]any)
	if v, ok := first["version"].(float64); !ok || v != 1 {
		t.Fatalf("version must be positive integer, got %#v", first["version"])
	}
}

func TestDirectoryEndpointsAndFieldShape(t *testing.T) {
	var deptBody, staffBody map[string]any
	var calls atomic.Int32
	client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/api/sso/directory/depts":
			_ = json.NewDecoder(r.Body).Decode(&deptBody)
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":[{"deptName":"研发部","deptCode":"40210122","parentCode":"1","memberCount":27,"headStaffId":"U1013","headName":"李强"}]}`))
		case "/api/sso/directory/staff/query":
			_ = json.NewDecoder(r.Body).Decode(&staffBody)
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":[{"staffId":"U1013","name":"李强","deptId":"研发部","subUnitId":null,"phone":"should-be-ignored"}]}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}, nil)
	depts, err := client.DirectoryDepts(context.Background())
	if err != nil || len(depts) != 1 || depts[0].DeptName != "研发部" || depts[0].HeadStaffID != "U1013" {
		t.Fatalf("depts=%+v err=%v", depts, err)
	}
	if deptBody["appId"] != "wb_test_app" || deptBody["appSecret"] != "super-secret-value" {
		t.Fatalf("dept request missing credentials: %+v", deptBody)
	}
	staff, err := client.DirectoryStaffQuery(context.Background(), "研发部", "")
	if err != nil || len(staff) != 1 || staff[0].StaffID != "U1013" || staff[0].SubUnit() != "" {
		t.Fatalf("staff=%+v err=%v", staff, err)
	}
	if staffBody["deptName"] != "研发部" {
		t.Fatalf("staff query body=%+v", staffBody)
	}
	if _, ok := staffBody["keyword"]; ok {
		t.Fatalf("empty keyword should be omitted")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls, got %d", calls.Load())
	}
}

func TestTasksEndpointsPayloadAndLogs(t *testing.T) {
	var createBody, reportBody, logsBody map[string]any
	client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sso/tasks/create":
			_ = json.NewDecoder(r.Body).Decode(&createBody)
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"id":1024,"code":"D-1024","status":"IN_PROGRESS","progress":10}}`))
		case "/api/sso/tasks/report":
			_ = json.NewDecoder(r.Body).Decode(&reportBody)
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"id":1024,"code":"D-1024","status":"COMPLETED","progress":100}}`))
		case "/api/sso/tasks/logs":
			_ = json.NewDecoder(r.Body).Decode(&logsBody)
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":[{"id":102,"taskCode":"D-1024","event":"REJECTED","eventLabel":"非法回传被拒","fromStatus":null,"fromStatusLabel":null,"toStatus":null,"toStatusLabel":null,"progress":null,"actorType":"WORKBENCH","actorId":"rd","actorName":"研发部工作台","note":"已挂起不可回传进度","loggedAt":"2026-12-18T15:35:00+08:00"}]}`))
		}
	}, nil)
	progress := 10
	vo, err := client.TasksCreate(context.Background(), TaskCreateInput{
		StaffID: "U1", Title: "[P1] 任务", OwnerStaffID: "U1", Prio: "HIGH",
		Due: "2026-12-09", Progress: &progress, Note: "由研发部工作台创建登记", RequestID: "nwbd-task-create:T1",
	})
	if err != nil || vo.Code != "D-1024" {
		t.Fatalf("create vo=%+v err=%v", vo, err)
	}
	if createBody["due"] != "2026-12-09" || createBody["requestId"] != "nwbd-task-create:T1" {
		t.Fatalf("create body=%+v", createBody)
	}
	p := 60
	vo, err = client.TasksReport(context.Background(), TaskReportInput{
		Code: "D-1024", Event: "PROGRESS", Progress: &p, RequestID: "nwbd-task:T1:PROGRESS:60",
	})
	if err != nil || vo.Status != "COMPLETED" {
		t.Fatalf("report vo=%+v err=%v", vo, err)
	}
	if reportBody["code"] != "D-1024" || reportBody["event"] != "PROGRESS" {
		t.Fatalf("report body=%+v", reportBody)
	}
	logs, err := client.TasksLogs(context.Background(), "D-1024")
	if err != nil || len(logs) != 1 || logs[0].Event != "REJECTED" {
		t.Fatalf("logs=%+v err=%v", logs, err)
	}
	if logsBody["code"] != "D-1024" {
		t.Fatalf("logs body=%+v", logsBody)
	}
}

func TestIssueTicketAndIdentityResolve(t *testing.T) {
	var resolveBody, issueBody map[string]any
	client := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sso/identity/resolve":
			_ = json.NewDecoder(r.Body).Decode(&resolveBody)
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"staffId":"U1011","name":"张三","deptId":"研发部","subUnitId":"硬件组","roleIds":["R_STAFF"],"workspace":"rd","capabilities":[],"dingtalkUserId":"ding-1"}}`))
		case "/api/sso/tickets/issue":
			_ = json.NewDecoder(r.Body).Decode(&issueBody)
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"ticket":"secret-ticket","targetUrl":"https://workbench.nwbd.net/sso-return?ticket=secret-ticket","workspace":"rd","expiresAt":"2026-12-18T11:20:30+08:00"}}`))
		}
	}, nil)
	id, err := client.IdentityResolve(context.Background(), "ding-1")
	if err != nil || id.StaffID != "U1011" || id.SubUnit() != "硬件组" || id.DingtalkID() != "ding-1" {
		t.Fatalf("resolve=%+v err=%v", id, err)
	}
	if resolveBody["dingtalkUserId"] != "ding-1" {
		t.Fatalf("resolve body=%+v", resolveBody)
	}
	ticket, err := client.IssueTicket(context.Background(), "U1011")
	if err != nil || ticket.TargetURL == "" || ticket.Workspace != "rd" {
		t.Fatalf("ticket=%+v err=%v", ticket, err)
	}
	if issueBody["staffId"] != "U1011" {
		t.Fatalf("issue body=%+v", issueBody)
	}
}

package auth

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
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/config"
	dbpkg "nwbd-dev-workstation/internal/db"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

type authTestEnv struct {
	pool   *pgxpool.Pool
	store  *store.Store
	prefix string
	cfg    config.Config
}

func setupAuthEnv(t *testing.T) *authTestEnv {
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
	t.Cleanup(pool.Close)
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
	prefix := fmt.Sprintf("authtest-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM app_user WHERE dingtalk_userid LIKE $1 OR staff_id LIKE $1`, prefix+"%")
	})
	return &authTestEnv{pool: pool, store: store.New(pool), prefix: prefix}
}

func (e *authTestEnv) config() config.Config {
	return config.Config{
		OAEnabled: true, OABaseURL: "http://127.0.0.1", OAAppID: "wb_test", OAAppSecret: "secret",
		OAWorkspace: "rd", OASSOSessionHours: 2, OADingTalkSessionDays: 30,
		TokenTTLDays: 30,
	}
}

func (e *authTestEnv) service(t *testing.T, handler http.HandlerFunc) (*Service, *[]string) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := oa.NewClient(oa.Options{
		BaseURL: srv.URL, AppID: "wb_test", AppSecret: "secret", Workspace: "rd",
		ConnectTimeout: time.Second, ReadTimeout: time.Second,
		Log: slog.New(slog.NewTextHandler(&strings.Builder{}, nil)),
	})
	cfg := e.config()
	svc := NewService(cfg, e.store, dingtalk.NewClient(cfg), slog.New(slog.NewTextHandler(&strings.Builder{}, nil)))
	svc.SetOAClient(client)
	return svc, nil
}

func identityResponse(staffID, name, dept, subUnit, dingID string) string {
	sub := "null"
	if subUnit != "" {
		sub = `"` + subUnit + `"`
	}
	ding := "null"
	if dingID != "" {
		ding = `"` + dingID + `"`
	}
	return fmt.Sprintf(`{"code":0,"message":"成功","traceId":"t1","data":{
		"staffId":"%s","name":"%s","deptId":"%s","subUnitId":%s,
		"roleIds":["R_STAFF"],"workspace":"rd",
		"capabilities":[{"capabilityCode":"task-board","name":"任务列表/详情","menu":"/tasks","domain":"dtask","actions":["VIEW","CREATE","EDIT"],"version":"1"}],
		"dingtalkUserId":%s}}`, staffID, name, dept, sub, ding)
}

func TestSSOExchangeSuccessAndSessionSource(t *testing.T) {
	e := setupAuthEnv(t)
	var gotBody map[string]any
	svc, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sso/exchange" {
			w.WriteHeader(404)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = w.Write([]byte(identityResponse(e.prefix+"-U1011", "朱凯亮", "研发部", "软件组", "")))
	})
	user, token, expiresAt, err := svc.SSOExchange(context.Background(), "ticket-xyz")
	if err != nil {
		t.Fatalf("SSOExchange: %v", err)
	}
	if user.StaffID != e.prefix+"-U1011" || user.Dept != "研发部" || user.SubUnitID != "软件组" || user.DingTalkUserID != "" {
		t.Fatalf("unexpected user: %+v", user)
	}
	if len(user.RoleIDs) != 1 || user.RoleIDs[0] != "R_STAFF" || user.OASyncedAt == nil {
		t.Fatalf("role/sync fields missing: %+v", user)
	}
	if len(oa.ParseCapabilities(user.OACapabilities)) != 1 {
		t.Fatalf("capabilities snapshot missing: %s", user.OACapabilities)
	}
	if gotBody["ticket"] != "ticket-xyz" || gotBody["appId"] != "wb_test" || gotBody["appSecret"] != "secret" {
		t.Fatalf("exchange body=%+v", gotBody)
	}
	ttl := time.Until(expiresAt)
	if ttl < 110*time.Minute || ttl > 125*time.Minute {
		t.Fatalf("SSO session TTL should be ~2h, got %v", ttl)
	}
	info, err := svc.Authenticate(context.Background(), "Bearer "+token)
	if err != nil || info == nil {
		t.Fatalf("Authenticate: %+v err=%v", info, err)
	}
	if info.Source != "sso" {
		t.Fatalf("token source=%q, want sso", info.Source)
	}
	var storedSource string
	if err := e.pool.QueryRow(context.Background(), `
		SELECT source FROM auth_token WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1`, user.ID).Scan(&storedSource); err != nil {
		t.Fatal(err)
	}
	if storedSource != "sso" {
		t.Fatalf("stored token source=%q", storedSource)
	}
}

func TestSSOExchangeErrors(t *testing.T) {
	e := setupAuthEnv(t)
	// 401 票据无效/过期：保留总体 message
	svc, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"code":40100,"message":"票据无效、已过期或已被使用（票据 30 秒有效、只可消费一次），请重新发起跳转"}`))
	})
	_, _, _, err := svc.SSOExchange(context.Background(), "bad-ticket")
	ue, ok := AsUserError(err)
	if !ok || ue.Status != 401 || !strings.Contains(ue.Message, "票据无效") {
		t.Fatalf("expected 401 user error, got %#v", err)
	}
	// 403 非 ACTIVE / 跨部门
	svc2, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"code":40300,"message":"票据携带的用户不属于工作台归属部门「研发部」"}`))
	})
	_, _, _, err = svc2.SSOExchange(context.Background(), "t2")
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 403 || !strings.Contains(ue.Message, "不属于") {
		t.Fatalf("expected 403 user error, got %#v", err)
	}
	// workspace 不一致
	svc3, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"staffId":"S1","name":"X","deptId":"研发部","subUnitId":null,"roleIds":[],"workspace":"other","capabilities":[],"dingtalkUserId":null}}`))
	})
	_, _, _, err = svc3.SSOExchange(context.Background(), "t3")
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 403 || !strings.Contains(ue.Message, "标识不一致") {
		t.Fatalf("expected workspace mismatch 403, got %#v", err)
	}
	// 5xx/超时失败关闭 -> 503
	svc4, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"code":50000,"message":"系统繁忙"}`))
	})
	_, _, _, err = svc4.SSOExchange(context.Background(), "t4")
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 503 || ue.Message != oaUnavailableMessage {
		t.Fatalf("expected 503 unavailable, got %#v", err)
	}
	// 缺少 ticket
	_, _, _, err = svc4.SSOExchange(context.Background(), "  ")
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 400 {
		t.Fatalf("expected 400 missing ticket, got %#v", err)
	}
}

func TestSSOExistingUserLinkingAndConflict(t *testing.T) {
	e := setupAuthEnv(t)
	ctx := context.Background()
	// 1) 存量钉钉账号（dingtalk_userid 有值，staff_id 为空）按 dingtalkUserId 绑定 staff_id，保留本地岗位字段
	var legacyID string
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, job_type, level, title, status)
		VALUES ($1, $2, '旧名字', '旧部门', '开发', '高级', '工程师', '在职')
		RETURNING id`, store.NewID(), e.prefix+"-D1").Scan(&legacyID); err != nil {
		t.Fatal(err)
	}
	svc, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(identityResponse(e.prefix+"-S1", "新名字", "研发部", "硬件组", e.prefix+"-D1")))
	})
	user, _, _, err := svc.SSOExchange(ctx, "t")
	if err != nil {
		t.Fatalf("SSOExchange: %v", err)
	}
	if user.ID != legacyID || user.StaffID != e.prefix+"-S1" || user.Name != "新名字" || user.Dept != "研发部" ||
		user.SubUnitID != "硬件组" || user.JobType != "开发" || user.Level != "高级" || user.Title != "工程师" {
		t.Fatalf("legacy linking wrong: %+v", user)
	}
	// 2) 冲突：staff_id 已绑定本地 A，dingtalk_userid 已绑定本地 B -> 403 拒绝且不合并
	var aID, bID string
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, staff_id, status)
		VALUES ($1, $2, '账号A', '研发部', $3, '在职') RETURNING id`,
		store.NewID(), e.prefix+"-DA", e.prefix+"-S2").Scan(&aID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO app_user (id, dingtalk_userid, name, dept, status)
		VALUES ($1, $2, '账号B', '研发部', '在职') RETURNING id`,
		store.NewID(), e.prefix+"-DB").Scan(&bID); err != nil {
		t.Fatal(err)
	}
	svcConflict, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(identityResponse(e.prefix+"-S2", "冲突人", "研发部", "", e.prefix+"-DB")))
	})
	_, _, _, err = svcConflict.SSOExchange(ctx, "t")
	ue, ok := AsUserError(err)
	if !ok || ue.Status != 403 || !strings.Contains(ue.Message, "冲突") {
		t.Fatalf("expected conflict error, got %#v", err)
	}
	var count int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM app_user WHERE id = ANY($1::text[]) AND staff_id = $2`, []string{aID, bID}, e.prefix+"-S2").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("conflict must not rebind/merge, count=%d", count)
	}
}

func TestLoginViaOAResolve(t *testing.T) {
	e := setupAuthEnv(t)
	ctx := context.Background()
	// 成功 + 钉钉 userid 回填
	svc, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sso/identity/resolve" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		if body["dingtalkUserId"] != "ding-scan-1" {
			t.Errorf("resolve must use scanned userid: %+v", body)
		}
		_, _ = w.Write([]byte(identityResponse(e.prefix+"-SR1", "研发员工", "研发部", "", "ding-scan-1")))
	})
	login := &dingtalk.LoginUser{UserID: "ding-scan-1", Name: "钉钉名", Title: "开发工程师"}
	user, err := svc.loginViaOA(ctx, login)
	if err != nil {
		t.Fatalf("loginViaOA: %v", err)
	}
	if user.StaffID != e.prefix+"-SR1" || user.DingTalkUserID != "ding-scan-1" || user.Dept != "研发部" {
		t.Fatalf("user=%+v", user)
	}
	if svc.cfg.OADingTalkSessionTTL() != 30*24*time.Hour {
		t.Fatalf("dingtalk session ttl wrong: %v", svc.cfg.OADingTalkSessionTTL())
	}
	// 响应 dingtalkUserId 为 null 时使用扫码 userid 本地回填
	svcNull, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(identityResponse(e.prefix+"-SR2", "未绑定钉钉", "研发部", "", "")))
	})
	user, err = svcNull.loginViaOA(ctx, &dingtalk.LoginUser{UserID: "ding-scan-2", Title: "工程师"})
	if err != nil {
		t.Fatalf("loginViaOA null ding: %v", err)
	}
	if user.DingTalkUserID != "ding-scan-2" {
		t.Fatalf("expected fallback scanned userid, got %q", user.DingTalkUserID)
	}
	// 非研发部拒绝
	svcDept, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(identityResponse(e.prefix+"-SR3", "质量问题", "质量部", "", "ding-3")))
	})
	_, err = svcDept.loginViaOA(ctx, &dingtalk.LoginUser{UserID: "ding-3"})
	ue, ok := AsUserError(err)
	if !ok || ue.Status != 403 || !strings.Contains(ue.Message, "仅研发部") {
		t.Fatalf("expected dept 403, got %#v", err)
	}
	var cnt int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM app_user WHERE staff_id = $1`, e.prefix+"-SR3").Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 0 {
		t.Fatalf("non-RD user must not be created")
	}
	// 404 原样展示总体 message
	svc404, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"code":40400,"message":"钉钉 userid「x」在总体档案里没有对应在职人员 —— 三选一处理：绑定/同步/确认离职"}`))
	})
	_, err = svc404.loginViaOA(ctx, &dingtalk.LoginUser{UserID: "ding-x"})
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 404 || !strings.Contains(ue.Message, "三选一") {
		t.Fatalf("expected 404 message passthrough, got %#v", err)
	}
	// 超时/5xx 失败关闭 503
	svc503, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"code":50001,"message":"系统内部错误"}`))
	})
	_, err = svc503.loginViaOA(ctx, &dingtalk.LoginUser{UserID: "ding-y"})
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 503 {
		t.Fatalf("expected 503 fail-closed, got %#v", err)
	}
	// resolve 404 不影响已存在用户状态检查（业务层不创建）
}

func TestOAReturn(t *testing.T) {
	e := setupAuthEnv(t)
	ctx := context.Background()
	var issueBody map[string]any
	svc, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sso/tickets/issue" {
			w.WriteHeader(404)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &issueBody)
		_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":{"ticket":"reverse-ticket","targetUrl":"https://workbench.nwbd.net/sso-return?ticket=reverse-ticket","workspace":"rd","expiresAt":"2026-12-18T11:20:30+08:00"}}`))
	})
	ticket, err := svc.OAReturn(ctx, e.prefix+"-U1")
	if err != nil {
		t.Fatalf("OAReturn: %v", err)
	}
	if ticket.TargetURL != "https://workbench.nwbd.net/sso-return?ticket=reverse-ticket" || ticket.Workspace != "rd" {
		t.Fatalf("ticket=%+v", ticket)
	}
	if issueBody["staffId"] != e.prefix+"-U1" || issueBody["appId"] != "wb_test" {
		t.Fatalf("issue body=%+v", issueBody)
	}
	// 空 staffId -> 400
	_, err = svc.OAReturn(ctx, " ")
	ue, ok := AsUserError(err)
	if !ok || ue.Status != 400 || !strings.Contains(ue.Message, "staffId") {
		t.Fatalf("expected 400 staffId, got %#v", err)
	}
	// 403 关系闸透传总体 message
	svc403, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"code":40300,"message":"工作台「rd」只能为本部门（研发部）成员或总体管理员签发回跳票据"}`))
	})
	_, err = svc403.OAReturn(ctx, e.prefix+"-U2")
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 403 || !strings.Contains(ue.Message, "只能为本部门") {
		t.Fatalf("expected 403 passthrough, got %#v", err)
	}
	// 400 非 ACTIVE
	svc400, _ := e.service(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"code":40000,"message":"账号状态不是 ACTIVE，不能为其签发回跳票据"}`))
	})
	_, err = svc400.OAReturn(ctx, e.prefix+"-U3")
	ue, ok = AsUserError(err)
	if !ok || ue.Status != 400 || !strings.Contains(ue.Message, "不能为其签发") {
		t.Fatalf("expected 400 passthrough, got %#v", err)
	}
}

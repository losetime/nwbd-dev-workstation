package oasync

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

	dbpkg "nwbd-dev-workstation/internal/db"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

func TestReconcileOnceWithMockDirectory(t *testing.T) {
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
	defer pool.Close()
	lockConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect lock: %v", err)
	}
	if _, err := lockConn.Exec(ctx, "SELECT pg_advisory_lock(424242424)"); err != nil {
		t.Fatalf("advisory lock: %v", err)
	}
	defer func() {
		bg := context.Background()
		_, _ = lockConn.Exec(bg, "SELECT pg_advisory_unlock(424242424)")
		_ = lockConn.Close(bg)
	}()
	if err := dbpkg.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st := store.New(pool)
	prefix := fmt.Sprintf("oasync-%d", time.Now().UnixNano())
	defer func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, `DELETE FROM app_user WHERE dingtalk_userid LIKE $1 OR staff_id LIKE $1`, prefix+"%")
	}()

	insertUser := func(key, name, dept, subUnit, staffID, status string) {
		var sub any
		if subUnit != "" {
			sub = subUnit
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO app_user (id, dingtalk_userid, name, dept, sub_unit_id, staff_id, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			store.NewID(), prefix+"-"+key, name, dept, sub, staffID, status); err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	insertUser("match", "旧姓名", "旧部门", "旧组", prefix+"-U1", "在职")
	insertUser("left", "离职人员", "研发部", "", prefix+"-U2", "在职")
	insertUser("otherdept", "调岗人员", "研发部", "", prefix+"-U3", "在职")
	insertUser("localonly", "本地旧账号", "研发部", "", "", "在职")
	// 已离线的旧账号保持
	insertUser("already", "已禁用", "研发部", "", prefix+"-U4", "离职")

	var deptBody, staffBody map[string]any
	var deptCalled, staffCalled int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/sso/directory/depts":
			deptCalled++
			deptBody = body
			_, _ = w.Write([]byte(`{"code":0,"message":"成功","data":[{"deptName":"研发部","deptCode":"40210122","parentCode":"1","memberCount":3,"headStaffId":"U1","headName":"李强"},{"deptName":"质量部","deptCode":"40210123","parentCode":"1","memberCount":10,"headStaffId":"Q1","headName":"王五"}]}`))
		case "/api/sso/directory/staff/query":
			staffCalled++
			staffBody = body
			_, _ = w.Write([]byte(fmt.Sprintf(`{"code":0,"message":"成功","data":[
				{"staffId":"%s-U1","name":"新姓名","deptId":"研发部","subUnitId":"新组"},
				{"staffId":"%s-NEW","name":"新同事","deptId":"研发部","subUnitId":"软件组"}
			]}`, prefix, prefix)))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	client := oa.NewClient(oa.Options{BaseURL: srv.URL, AppID: "wb_test", AppSecret: "secret", ConnectTimeout: time.Second, ReadTimeout: time.Second,
		Log: slog.New(slog.NewTextHandler(&strings.Builder{}, nil))})
	reconciler := &Reconciler{Store: st, Client: client, Log: slog.New(slog.NewTextHandler(&strings.Builder{}, nil))}
	result, err := reconciler.ReconcileOnce(ctx)
	if err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	if deptCalled != 1 || staffCalled != 1 {
		t.Fatalf("expected both directory endpoints called once, dept=%d staff=%d", deptCalled, staffCalled)
	}
	if deptBody["appId"] != "wb_test" || deptBody["appSecret"] != "secret" {
		t.Fatalf("dept request body=%+v", deptBody)
	}
	if staffBody["deptName"] != "研发部" {
		t.Fatalf("staff request body=%+v", staffBody)
	}
	if _, hasKeyword := staffBody["keyword"]; hasKeyword {
		t.Fatalf("staff query must not send keyword: %+v", staffBody)
	}
	if result.LocalTotal != 4 { // 有 staff_id 的本地账号（localonly 无 staff_id 不计）
		t.Fatalf("local_total=%d result=%+v", result.LocalTotal, result)
	}
	if result.Matched != 1 || result.Updated != 1 || result.Disabled != 2 || result.AlreadyDisabled != 1 || result.RosterNotLocal != 1 {
		t.Fatalf("unexpected result=%+v", result)
	}

	// 匹配的更新姓名/子单元，保留本地部门之外字段（job_type 等不动）
	var name, dept, sub, status, jobType string
	if err := pool.QueryRow(ctx, `SELECT name, dept, COALESCE(sub_unit_id,''), status, job_type FROM app_user WHERE staff_id = $1`, prefix+"-U1").
		Scan(&name, &dept, &sub, &status, &jobType); err != nil {
		t.Fatal(err)
	}
	if name != "新姓名" || dept != "研发部" || sub != "新组" || status != "在职" || jobType != "其他" {
		t.Fatalf("matched user after reconcile: name=%s dept=%s sub=%s status=%s job=%s", name, dept, sub, status, jobType)
	}
	// 花名册缺失的本地在职账号软禁用
	for _, staff := range []string{prefix + "-U2", prefix + "-U3"} {
		var s string
		if err := pool.QueryRow(ctx, `SELECT status FROM app_user WHERE staff_id = $1`, staff).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if s != "离职" {
			t.Fatalf("%s should be disabled, got %s", staff, s)
		}
	}
	// 无 staff_id 的旧账号不受影响
	var localOnlyStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM app_user WHERE dingtalk_userid = $1`, prefix+"-localonly").Scan(&localOnlyStatus); err != nil {
		t.Fatal(err)
	}
	if localOnlyStatus != "在职" {
		t.Fatalf("legacy user without staff_id must not be disabled")
	}

	// 花名册接口失败时不崩溃且不改本地数据
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"code":50000,"message":"系统内部错误"}`))
	}))
	defer failSrv.Close()
	failClient := oa.NewClient(oa.Options{BaseURL: failSrv.URL, AppID: "wb_test", AppSecret: "secret", ConnectTimeout: time.Second, ReadTimeout: time.Second,
		Log: slog.New(slog.NewTextHandler(&strings.Builder{}, nil))})
	if _, err := (&Reconciler{Store: st, Client: failClient, Log: slog.Default()}).ReconcileOnce(ctx); err == nil {
		t.Fatalf("expected error when directory fails")
	}
}

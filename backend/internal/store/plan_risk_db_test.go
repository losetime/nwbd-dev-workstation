package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestApplyProjectPlanImportsRisksIdempotently(t *testing.T) {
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
	st := New(pool)

	projectID := NewID()
	code := "PLANRISK-" + projectID[len(projectID)-6:]
	if _, err := pool.Exec(ctx, `
		INSERT INTO project (id, code, name, type) VALUES ($1, $2, 'Plan Risk E2E', '自研项目')`,
		projectID, code); err != nil {
		t.Fatalf("创建测试项目失败：%v", err)
	}
	defer func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM risk WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM project_plan WHERE project_id = $1`, projectID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM project WHERE id = $1`, projectID)
	}()

	// 人工风险应保留，不被导入影响。
	if _, err := st.CreateRisk(ctx, projectID, RiskInput{Title: "人工风险", Type: "其他", Level: "低"}, ""); err != nil {
		t.Fatalf("创建人工风险失败：%v", err)
	}

	apply := ProjectPlanApply{
		Milestones: map[string]time.Time{},
		Risks: []PlanRisk{
			{Title: "合同工期紧张", Description: "合同工期紧张", Type: "进度", Level: "中", Action: "提前启动采购"},
			{Title: "国产化适配风险", Description: "国产化适配风险", Type: "技术", Level: "中", Action: "提前验证环境"},
		},
	}
	for i := 0; i < 2; i++ {
		if _, err := st.ApplyProjectPlan(ctx, projectID, apply); err != nil {
			t.Fatalf("第 %d 次回填失败：%v", i+1, err)
		}
	}

	var total, planCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM risk WHERE project_id = $1`, projectID).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM risk WHERE project_id = $1 AND source = 'plan'`, projectID).Scan(&planCount); err != nil {
		t.Fatal(err)
	}
	if total != 3 || planCount != 2 {
		t.Fatalf("风险行数 total=%d plan=%d，期望 total=3 plan=2", total, planCount)
	}
	var typ, status, action string
	if err := pool.QueryRow(ctx, `
		SELECT type, status, COALESCE(action, '') FROM risk
		WHERE project_id = $1 AND title = '合同工期紧张'`, projectID).Scan(&typ, &status, &action); err != nil {
		t.Fatal(err)
	}
	if typ != "进度" || status != "监控中" || action != "提前启动采购" {
		t.Fatalf("导入风险字段错误: type=%s status=%s action=%s", typ, status, action)
	}
}

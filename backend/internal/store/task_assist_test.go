package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestTaskAssistUpsertClaimFinish 需要真实测试库：设置 NWBD_TEST_DATABASE_URL 才执行。
// 默认测试环境没有数据库时跳过，不对生产数据产生任何写入。
func TestTaskAssistUpsertClaimFinish(t *testing.T) {
	dsn := os.Getenv("NWBD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 NWBD_TEST_DATABASE_URL，跳过数据库集成测试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("连接测试库失败：%v", err)
	}
	defer pool.Close()

	var taskID string
	if err := pool.QueryRow(ctx, `SELECT id FROM task ORDER BY created_at LIMIT 1`).Scan(&taskID); err != nil {
		t.Skipf("测试库没有可挂载的任务：%v", err)
	}
	kind := "storetest_procurement_review"
	defer func() {
		_, _ = pool.Exec(context.Background(),
			`DELETE FROM task_assist_task WHERE task_id = $1 AND kind = $2`, taskID, kind)
	}()

	st := New(pool)
	first, err := st.UpsertTaskAssist(ctx, TaskAssistInput{
		TaskID: taskID, Kind: kind, SkillName: "hardware-procurement-review",
		SourceType: "procurement_price_compare", SourceEventID: "event-1",
		InputResultName: "结果.xlsx", InputResult: []byte("PK\x03\x04"),
	})
	if err != nil {
		t.Fatalf("upsert 失败：%v", err)
	}
	if first.Status != TaskAssistPending || first.SourceEventID != "event-1" {
		t.Fatalf("新记录状态不正确：%+v", first)
	}
	claimedFirst, err := st.ClaimTaskAssist(ctx)
	if err != nil || claimedFirst == nil || claimedFirst.ID != first.ID {
		t.Fatalf("claim 失败：%v %+v", err, claimedFirst)
	}
	if err := st.FinishTaskAssist(ctx, first.ID, TaskAssistDone, "结果-核对.xlsx",
		[]byte("PK\x03\x04result"), []byte(`{"status":"已完成"}`), ""); err != nil {
		t.Fatalf("finish 失败：%v", err)
	}

	second, err := st.UpsertTaskAssist(ctx, TaskAssistInput{
		TaskID: taskID, Kind: kind, SkillName: "hardware-procurement-review",
		SourceType: "procurement_price_compare", SourceEventID: "event-2",
	})
	if err != nil {
		t.Fatalf("覆盖 upsert 失败：%v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("同一 task_id + kind 应覆盖旧记录，id %s != %s", second.ID, first.ID)
	}
	if second.SourceEventID != "event-2" || second.ResultFileName != "" ||
		len(second.ResultContent) != 0 || second.FinishedAt != nil || second.Error != "" {
		t.Fatalf("覆盖后应清空旧结果：%+v", second)
	}
	if err := st.FinishTaskAssist(ctx, first.ID, TaskAssistDone, "旧结果.xlsx",
		[]byte("old"), []byte(`{"status":"已完成"}`), ""); !errors.Is(err, ErrTaskAssistStale) {
		t.Fatalf("新事件覆盖后旧执行结果应被丢弃，实际 err=%v", err)
	}

	claimed, err := st.ClaimTaskAssist(ctx)
	if err != nil {
		t.Fatalf("claim 失败：%v", err)
	}
	if claimed == nil || claimed.ID != first.ID || claimed.Status != TaskAssistRunning {
		t.Fatalf("claim 结果不正确：%+v", claimed)
	}
	if again, err := st.ClaimTaskAssist(ctx); err != nil {
		t.Fatalf("再次 claim 失败：%v", err)
	} else if again != nil && again.ID == first.ID {
		t.Fatal("同一任务不应被重复认领")
	}

	if err := st.FailTaskAssist(ctx, first.ID, "测试失败", []byte(`{"status":"失败"}`)); err != nil {
		t.Fatalf("fail 失败：%v", err)
	}
	got, err := st.GetTaskAssist(ctx, taskID, kind)
	if err != nil || got == nil {
		t.Fatalf("读取辅助任务失败：%v", err)
	}
	if got.Status != TaskAssistFailed || got.Error != "测试失败" || got.FinishedAt == nil {
		t.Fatalf("失败状态未落库：%+v", got)
	}
}

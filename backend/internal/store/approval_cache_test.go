package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nwbd-dev-workstation/internal/db"
)

func TestApprovalCacheFormValue(t *testing.T) {
	var empty *ApprovalCache
	if got := empty.FormValue("项目代号"); got != "" {
		t.Fatalf("nil 缓存应返回空串，实际 %q", got)
	}
	if _, ok := empty.FormField("项目代号"); ok {
		t.Fatal("nil 缓存不应找到表单字段")
	}

	a := &ApprovalCache{FormValues: []ApprovalFormValue{
		{Name: "项目代号", Value: "26HT112"},
		{Name: "项目经理", Value: "张三", ExtValue: `[{"emplId":"u1"}]`},
	}}
	if got := a.FormValue("项目代号"); got != "26HT112" {
		t.Fatalf("FormValue 不正确：%q", got)
	}
	if got := a.FormValue("不存在"); got != "" {
		t.Fatalf("不存在的字段应返回空串，实际 %q", got)
	}
	field, ok := a.FormField("项目经理")
	if !ok || field.ExtValue != `[{"emplId":"u1"}]` {
		t.Fatalf("FormField 未保留扩展值：%+v ok=%v", field, ok)
	}
}

// TestApprovalCacheStore 需要真实测试库：设置 NWBD_TEST_DATABASE_URL 才执行。
func TestApprovalCacheStore(t *testing.T) {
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
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("执行测试库迁移失败：%v", err)
	}

	st := New(pool)
	prefix := fmt.Sprintf("storetest_approval_%d", time.Now().UnixNano())
	planID := prefix + "_plan"
	contractID := prefix + "_contract"
	contractNoCodeID := prefix + "_contract_nocode"
	syncKey := prefix + "_state"
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM approval_cache WHERE instance_id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM approval_sync_state WHERE key = $1`, syncKey)
	}()

	now := time.Now().UTC().Truncate(time.Second)
	started, err := st.SaveApprovalStarted(ctx, ApprovalSaveInput{
		InstanceID:       planID,
		ProcessCode:      "PROC-PLAN",
		BizType:          ApprovalBizProjectPlan,
		Title:            "项目策划审批",
		OriginatorUserID: "u-origin",
		OriginatorDeptID: "dept-1",
		FormValues:       []ApprovalFormValue{{Name: "项目名称", Value: "测试项目"}},
	})
	if err != nil {
		t.Fatalf("SaveApprovalStarted 失败：%v", err)
	}
	if started.Status != ApprovalStatusRunning || started.DetailsFetchedAt != nil || started.FetchedAt != nil {
		t.Fatalf("占位快照状态不正确：%+v", started)
	}
	if started.FetchSource != ApprovalFetchStart || started.FormValue("项目名称") != "测试项目" {
		t.Fatalf("占位快照来源或表单不正确：%+v", started)
	}
	if started.RefreshLeaseUntil != nil || started.RefreshOwner != "" {
		t.Fatalf("新占位快照不应带刷新租约：%+v", started)
	}

	ev, err := st.RecordApprovalEvent(ctx, ApprovalEventInput{
		InstanceID:  planID,
		ProcessCode: "PROC-PLAN",
		BizType:     ApprovalBizProjectPlan,
		EventID:     "evt-1",
		EventType:   "bpms_instance_change",
		EventAt:     now,
		Status:      ApprovalStatusCompleted,
		Result:      "agree",
	})
	if err != nil {
		t.Fatalf("RecordApprovalEvent 失败：%v", err)
	}
	if ev.Status != ApprovalStatusCompleted || ev.Result != "agree" ||
		ev.LastEventID != "evt-1" || ev.LastEventType != "bpms_instance_change" || ev.LastEventAt == nil {
		t.Fatalf("事件状态未正确写入：%+v", ev)
	}
	if ev.DetailsFetchedAt != nil || ev.FormValue("项目名称") != "测试项目" {
		t.Fatalf("事件更新不应覆盖已有表单或伪造详情时间：%+v", ev)
	}

	claimed, err := st.ClaimApprovalRefresh(ctx, planID, "worker-a", 30*time.Second)
	if err != nil || !claimed {
		t.Fatalf("首次抢占租约应成功：claimed=%v err=%v", claimed, err)
	}
	if claimed2, err := st.ClaimApprovalRefresh(ctx, planID, "worker-b", 30*time.Second); err != nil || claimed2 {
		t.Fatalf("租约持有期间其他进程不应抢占：claimed=%v err=%v", claimed2, err)
	}
	if err := st.ReleaseApprovalRefresh(ctx, planID, "worker-b"); err != nil {
		t.Fatalf("非持有者释放租约失败：%v", err)
	}
	gotLease, err := st.GetApprovalCache(ctx, planID)
	if err != nil || gotLease == nil || gotLease.RefreshOwner != "worker-a" {
		t.Fatalf("非持有者不应释放租约：%+v err=%v", gotLease, err)
	}
	if err := st.ReleaseApprovalRefresh(ctx, planID, "worker-a"); err != nil {
		t.Fatalf("释放租约失败：%v", err)
	}
	if claimed3, err := st.ClaimApprovalRefresh(ctx, planID, "worker-b", 30*time.Second); err != nil || !claimed3 {
		t.Fatalf("释放后应可重新抢占：claimed=%v err=%v", claimed3, err)
	}
	if err := st.ReleaseApprovalRefresh(ctx, planID, "worker-b"); err != nil {
		t.Fatalf("清理租约失败：%v", err)
	}

	snap, err := st.SaveApprovalSnapshot(ctx, ApprovalSaveInput{
		InstanceID:       contractID,
		ProcessCode:      "PROC-CONTRACT",
		BizType:          ApprovalBizContract,
		Title:            "销售合同审批",
		Status:           ApprovalStatusCompleted,
		Result:           "agree",
		BusinessID:       "BIZ-1",
		OriginatorUserID: "u-origin",
		OriginatorDeptID: "dept-1",
		ProjectCode:      "26HT999",
		CurrentNodeName:  "审批结束",
		FormValues: []ApprovalFormValue{
			{Name: "项目代号", Value: "26HT999"},
			{Name: "合同名称", Value: "测试合同"},
		},
		Tasks: []ApprovalTask{
			{TaskID: "t1", UserID: "u1", Status: "COMPLETED", Result: "agree"},
		},
		Operations: []ApprovalOperation{
			{UserID: "u1", Date: &now, Type: "FINISH", Result: "agree", ShowName: "审批结束"},
		},
		DingCreatedAt:  &now,
		DingFinishedAt: &now,
		FetchSource:    ApprovalFetchStream,
	})
	if err != nil {
		t.Fatalf("SaveApprovalSnapshot 失败：%v", err)
	}
	if snap.DetailsFetchedAt == nil || snap.FetchedAt == nil || snap.FetchSource != ApprovalFetchStream {
		t.Fatalf("完整快照的拉取时间或来源不正确：%+v", snap)
	}
	if snap.FormValue("项目代号") != "26HT999" || len(snap.Tasks) != 1 || len(snap.Operations) != 1 {
		t.Fatalf("完整快照内容不完整：%+v", snap)
	}
	if snap.Tasks[0].TaskID != "t1" || snap.Operations[0].ShowName != "审批结束" ||
		snap.Operations[0].Date == nil || snap.DingFinishedAt == nil {
		t.Fatalf("JSONB 时间或字段往返失败：%+v", snap)
	}

	// 没有项目代号的合同不进下拉。
	if _, err := st.SaveApprovalSnapshot(ctx, ApprovalSaveInput{
		InstanceID:  contractNoCodeID,
		ProcessCode: "PROC-CONTRACT",
		BizType:     ApprovalBizContract,
		Title:       "无代号合同",
		Status:      ApprovalStatusRunning,
		FetchSource: ApprovalFetchBackfill,
	}); err != nil {
		t.Fatalf("保存无代号合同快照失败：%v", err)
	}

	since := now.Add(-time.Hour)
	list, err := st.ListContractApprovals(ctx, ApprovalContractFilter{ProcessCode: "PROC-CONTRACT", Since: &since})
	if err != nil {
		t.Fatalf("ListContractApprovals 失败：%v", err)
	}
	if len(list) != 1 || list[0].InstanceID != contractID || list[0].ProjectCode != "26HT999" {
		t.Fatalf("合同下拉缓存结果不正确：%+v", list)
	}
	future := now.Add(time.Hour)
	if listFuture, err := st.ListContractApprovals(ctx, ApprovalContractFilter{ProcessCode: "PROC-CONTRACT", Since: &future}); err != nil || len(listFuture) != 0 {
		t.Fatalf("Since 过滤未生效：len=%d err=%v", len(listFuture), err)
	}

	if err := st.MarkApprovalApplyError(ctx, contractID, "nextcloud 暂不可用", 30*time.Second); err != nil {
		t.Fatalf("MarkApprovalApplyError 失败：%v", err)
	}
	errored, err := st.GetApprovalCache(ctx, contractID)
	if err != nil || errored == nil {
		t.Fatalf("读取失败记录失败：%v", err)
	}
	if errored.ApplyError != "nextcloud 暂不可用" || errored.ApplyRetryCount != 1 || errored.NextRetryAt == nil {
		t.Fatalf("应用失败状态未落库：%+v", errored)
	}
	if err := st.MarkApprovalApplied(ctx, contractID); err != nil {
		t.Fatalf("MarkApprovalApplied 失败：%v", err)
	}
	applied, err := st.GetApprovalCache(ctx, contractID)
	if err != nil || applied == nil {
		t.Fatalf("读取已应用记录失败：%v", err)
	}
	if applied.AppliedAt == nil || applied.ApplyError != "" || applied.ApplyRetryCount != 0 || applied.NextRetryAt != nil {
		t.Fatalf("应用成功状态未清理失败信息：%+v", applied)
	}

	if err := st.SetApprovalSyncState(ctx, syncKey, map[string]any{"cursor": "2026-12-17T00:00:00Z"}); err != nil {
		t.Fatalf("SetApprovalSyncState 失败：%v", err)
	}
	state, err := st.GetApprovalSyncState(ctx, syncKey)
	if err != nil || state == nil {
		t.Fatalf("GetApprovalSyncState 失败：%v", err)
	}
	var parsed map[string]string
	if err := json.Unmarshal(state.Value, &parsed); err != nil || parsed["cursor"] != "2026-12-17T00:00:00Z" {
		t.Fatalf("同步状态内容不正确：%s err=%v", string(state.Value), err)
	}
	if missing, err := st.GetApprovalSyncState(ctx, prefix+"_missing"); err != nil || missing != nil {
		t.Fatalf("不存在的同步状态应返回 nil：%+v err=%v", missing, err)
	}
	if missingCache, err := st.GetApprovalCache(ctx, prefix+"_missing"); err != nil || missingCache != nil {
		t.Fatalf("不存在的缓存应返回 nil：%+v err=%v", missingCache, err)
	}
}

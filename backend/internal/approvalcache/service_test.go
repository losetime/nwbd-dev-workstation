package approvalcache

import (
	"testing"
	"time"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/store"
)

func TestSnapshotInputAndConversion(t *testing.T) {
	created := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	finished := created.Add(time.Hour)
	inst := &dingtalk.ProcessInstance{
		ID:              "inst-1",
		Title:           "销售合同审批",
		Status:          store.ApprovalStatusCompleted,
		Result:          "agree",
		BusinessID:      "BIZ-1",
		OriginatorID:    "u-origin",
		CreateTime:      created,
		FinishTime:      &finished,
		CurrentNodeName: "完成",
		FormValues: []dingtalk.FormValue{
			{Name: "项目代号", Value: "26HT112"},
			{Name: "项目经理", Value: "张三", ExtValue: `[{"emplId":"u1"}]`},
		},
		Tasks: []dingtalk.InstanceTask{
			{TaskID: "t1", UserID: "u1", Status: "COMPLETED", Result: "agree", Activity: "a1", GroupName: "审批"},
		},
		Operations: []dingtalk.InstanceOperation{
			{UserID: "u1", Date: created, Type: "FINISH", Result: "agree", ShowName: "同意"},
		},
	}

	contractInput := snapshotInputFromInstance(inst, "PROC-CONTRACT", store.ApprovalBizContract, store.ApprovalFetchStream)
	if contractInput.ProjectCode != "26HT112" {
		t.Fatalf("合同审批应提取项目代号，实际 %q", contractInput.ProjectCode)
	}
	if contractInput.FetchSource != store.ApprovalFetchStream || len(contractInput.FormValues) != 2 ||
		len(contractInput.Tasks) != 1 || len(contractInput.Operations) != 1 {
		t.Fatalf("快照转换不完整：%+v", contractInput)
	}
	if contractInput.DingCreatedAt == nil || contractInput.DingFinishedAt == nil {
		t.Fatalf("时间转换不正确：%+v", contractInput)
	}

	planInput := snapshotInputFromInstance(inst, "PROC-PLAN", store.ApprovalBizProjectPlan, store.ApprovalFetchStream)
	if planInput.ProjectCode != "" {
		t.Fatalf("非合同审批不应提取项目代号，实际 %q", planInput.ProjectCode)
	}

	row := &store.ApprovalCache{
		InstanceID:       "inst-1",
		Status:           store.ApprovalStatusCompleted,
		Result:           "agree",
		Title:            "销售合同审批",
		BusinessID:       "BIZ-1",
		OriginatorUserID: "u-origin",
		FormValues: []store.ApprovalFormValue{
			{Name: "项目代号", Value: "26HT112"},
		},
		Tasks: []store.ApprovalTask{{TaskID: "t1", ActivityID: "a1"}},
		Operations: []store.ApprovalOperation{{
			UserID: "u1", Date: &created, Type: "FINISH", Result: "agree", ShowName: "同意",
		}},
		DingCreatedAt:  &created,
		DingFinishedAt: &finished,
	}
	back := ToProcessInstance(row)
	if back == nil || back.ID != "inst-1" || back.FormValueByName("项目代号") != "26HT112" ||
		len(back.Tasks) != 1 || back.Tasks[0].Activity != "a1" ||
		len(back.Operations) != 1 || !back.Operations[0].Date.Equal(created) ||
		back.FinishTime == nil || !back.FinishTime.Equal(finished) {
		t.Fatalf("还原审批实例不正确：%+v", back)
	}
	if ToProcessInstance(nil) != nil {
		t.Fatal("nil 缓存应返回 nil")
	}
}

func TestApplyRetryDelay(t *testing.T) {
	cases := []struct {
		count int
		want  time.Duration
	}{
		{-1, 30 * time.Second},
		{0, 30 * time.Second},
		{1, 60 * time.Second},
		{2, 120 * time.Second},
		{4, 480 * time.Second},
		{5, 10 * time.Minute},
		{100, 10 * time.Minute},
	}
	for _, tc := range cases {
		if got := applyRetryDelay(tc.count); got != tc.want {
			t.Fatalf("applyRetryDelay(%d) = %v, want %v", tc.count, got, tc.want)
		}
	}
}

func TestBizTypeAndTerminalHelpers(t *testing.T) {
	svc := &Service{}
	if got := svc.BizTypeForProcessCode("UNKNOWN"); got != store.ApprovalBizUnknown {
		t.Fatalf("未知流程应返回 unknown，实际 %q", got)
	}
	if !IsTerminalStatus(store.ApprovalStatusCompleted) || !IsTerminalStatus(store.ApprovalStatusTerminated) {
		t.Fatal("完成/终止应为终态")
	}
	if IsTerminalStatus(store.ApprovalStatusRunning) || IsTerminalStatus("") {
		t.Fatal("运行中/空状态不应为终态")
	}
}

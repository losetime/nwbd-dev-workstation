package contractsync

import (
	"testing"

	"nwbd-dev-workstation/internal/dingtalk"
)

func TestManagerAssigned(t *testing.T) {
	inst := &dingtalk.ProcessInstance{
		Operations: []dingtalk.InstanceOperation{
			{ShowName: "01 核对发号·建档·起草初稿（合同专员）", Result: "AGREE"},
			{ShowName: "01 项目部经理指派项目经理（必选·空着提交后面会断）", Result: "AGREE"},
		},
	}
	if !managerAssigned(inst, "项目部经理指派项目经理") {
		t.Fatal("节点已完成应识别为 true")
	}
	if !managerAssigned(inst, "") {
		t.Fatal("空配置应使用默认节点名")
	}

	refused := &dingtalk.ProcessInstance{
		Operations: []dingtalk.InstanceOperation{
			{ShowName: "01 项目部经理指派项目经理（必选·空着提交后面会断）", Result: "REFUSE"},
		},
	}
	if managerAssigned(refused, "") {
		t.Fatal("节点被拒绝不应识别为完成")
	}

	other := &dingtalk.ProcessInstance{
		Operations: []dingtalk.InstanceOperation{
			{ShowName: "03 甲方确认登记（改稿→退回「01 三方前置意见会签」，勿拒绝）", Result: "AGREE"},
		},
	}
	if managerAssigned(other, "") {
		t.Fatal("其他节点不应误判")
	}
}

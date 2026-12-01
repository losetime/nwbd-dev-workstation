// Package planapproval 封装 04 项目策划审批：发起与状态映射。
//
// API 里由部门经理手工下发任务时发起；流程管家生成项目策划任务后，
// 通过一条 L3 提议由部门经理批准，也用这里的逻辑发起。
package planapproval

import (
	"context"
	"fmt"
	"strings"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/store"
)

// StartInput 是发起 04 项目策划审批的参数。
type StartInput struct {
	ProcessCode        string
	AgentID            int64
	User               *store.Person
	Project            *store.Project
	Owner              *store.Person
	Source             string
	ContractInstanceID string
	DeptID             int64
}

// Start 以 User 的钉钉身份发起 04 项目策划审批，返回实例 ID。
func Start(ctx context.Context, approval *dingtalk.ApprovalClient, in StartInput) (string, error) {
	if approval == nil || !approval.Enabled() {
		return "", fmt.Errorf("未配置审批应用，无法发起钉钉审批")
	}
	if in.User == nil || in.Project == nil || in.Owner == nil {
		return "", fmt.Errorf("审批参数不完整")
	}
	instanceID := strings.TrimSpace(in.ContractInstanceID)
	if instanceID == "" {
		instanceID = strings.TrimSpace(in.Project.ContractInstanceID)
	}
	if instanceID == "" {
		return "", fmt.Errorf("请选择项目代号（合同签订单）")
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "中标合同"
	}
	if !domain.IsValid([]string{"中标合同", "公司内部立项", "顾客直接委托", "其他"}, source) {
		return "", fmt.Errorf("请选择项目来源")
	}
	if strings.TrimSpace(in.Owner.DingTalkUserID) == "" {
		return "", fmt.Errorf("负责人缺少钉钉账号，无法发起审批")
	}
	if strings.TrimSpace(in.User.DingTalkUserID) == "" {
		return "", fmt.Errorf("发起人缺少钉钉账号，无法发起审批")
	}
	if in.DeptID == 0 {
		return "", fmt.Errorf("无法确定发起人的部门，无法发起审批")
	}

	contract, err := approval.GetInstance(ctx, instanceID)
	if err != nil {
		return "", fmt.Errorf("读取合同签订单失败: %w", err)
	}
	if strings.TrimSpace(contract.FormValueByName("项目代号")) == "" {
		return "", fmt.Errorf("所选合同签订单还没有填写项目代号，请先补合同单")
	}

	values := []dingtalk.FormValue{
		{ID: "TextField_QSQO7H1M8VORC", Name: "项目名称", Value: in.Project.Name},
		{ID: "FormRelateField_PRJCODE01", Name: "项目代号", Value: instanceID},
		{ID: "DDSelectField_00PFDBI1H2K6V", Name: "项目来源", Value: source},
		{ID: "TextField_38IYET7WMQ247", Name: "客户单位", Value: in.Project.Customer},
		{ID: "InnerContactField_DVTNEYU0B6SYC", Name: "项目经理", Value: `["` + in.Owner.DingTalkUserID + `"]`},
	}
	return approval.StartProcess(ctx, dingtalk.StartInput{
		ProcessCode:  in.ProcessCode,
		OriginatorID: in.User.DingTalkUserID,
		DeptID:       in.DeptID,
		AgentID:      in.AgentID,
		FormValues:   values,
	})
}

// StatusText 把钉钉实例状态映射成本地展示状态。
func StatusText(inst *dingtalk.ProcessInstance) string {
	if inst == nil {
		return ""
	}
	switch strings.ToUpper(inst.Status) {
	case "RUNNING":
		return "审批中"
	case "COMPLETED":
		if strings.EqualFold(inst.Result, "refuse") {
			return "已拒绝"
		}
		return "已通过"
	case "TERMINATED":
		return "已撤销"
	default:
		return inst.Status
	}
}

// Package planapproval 封装 04 项目策划审批的输入结构与状态映射。
package planapproval

import (
	"strings"

	"nwbd-dev-workstation/internal/dingtalk"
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

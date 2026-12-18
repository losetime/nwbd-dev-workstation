package oa

// CapabilityVersion 是当前能力清单版本。domain/actions 语义变化时递增。
const CapabilityVersion = 1

// 能力码常量（跨版本稳定）。
const (
	CapProjectBoard = "project-board"
	CapTaskBoard    = "task-board"
	CapTodoCenter   = "todo-center"
	CapResourceView = "resource-view"
	CapRiskBoard    = "risk-board"
	CapChangeBoard  = "change-board"
	CapHelpCenter   = "help-center"
	CapAdminConsole = "admin-console"
	CapAgentCenter  = "agent-center"
)

// capabilityRegistry 是唯一能力注册表（与总体最终口径 9 条完全一致）。
var capabilityRegistry = []Capability{
	{
		CapabilityCode: CapProjectBoard,
		Name:           "项目列表/详情",
		Menu:           "/",
		Domain:         "dtask",
		Actions:        []string{"VIEW", "CREATE", "EDIT", "DELETE", "EXPORT"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapTaskBoard,
		Name:           "任务列表/详情",
		Menu:           "/tasks",
		Domain:         "dtask",
		Actions:        []string{"VIEW", "CREATE", "EDIT", "ASSIGN", "DISPATCH"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapTodoCenter,
		Name:           "我的待办",
		Menu:           "/todos",
		Domain:         "dtask",
		Actions:        []string{"VIEW", "APPROVE"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapResourceView,
		Name:           "资源视图",
		Menu:           "/resources",
		Domain:         "dtask",
		Actions:        []string{"VIEW"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapRiskBoard,
		Name:           "风险管理",
		Menu:           "/risks",
		Domain:         "dtask",
		Actions:        []string{"VIEW", "CREATE", "EDIT"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapChangeBoard,
		Name:           "变更管理",
		Menu:           "/changes",
		Domain:         "dtask",
		Actions:        []string{"VIEW", "CREATE", "APPROVE"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapHelpCenter,
		Name:           "困难上报",
		Menu:           "/help",
		Domain:         "help",
		Actions:        []string{"VIEW", "CREATE", "EDIT"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapAdminConsole,
		Name:           "系统管理",
		Menu:           "/admin",
		Domain:         "org",
		Actions:        []string{"VIEW", "CONFIGURE", "GRANT"},
		Version:        CapabilityVersion,
	},
	{
		CapabilityCode: CapAgentCenter,
		Name:           "智能体中心",
		Menu:           "/agents",
		Domain:         "dtask",
		Actions:        []string{"VIEW", "CONFIGURE"},
		Version:        CapabilityVersion,
	},
}

// RegistryCapabilities 返回能力清单的深拷贝，供上报与测试使用。
func RegistryCapabilities() []Capability {
	out := make([]Capability, 0, len(capabilityRegistry))
	for _, cap := range capabilityRegistry {
		copyCap := cap
		copyCap.Actions = append([]string(nil), cap.Actions...)
		out = append(out, copyCap)
	}
	return out
}

// CapabilityByCode 按能力码返回注册表条目。
func CapabilityByCode(code string) (Capability, bool) {
	for _, cap := range capabilityRegistry {
		if cap.CapabilityCode == code {
			copyCap := cap
			copyCap.Actions = append([]string(nil), cap.Actions...)
			return copyCap, true
		}
	}
	return Capability{}, false
}

// HasAction 判断能力视图条目是否包含指定动作；action 为空时仅要求 actions 非空。
func (c IdentityCapability) HasAction(action string) bool {
	if len(c.Actions) == 0 {
		return false
	}
	if action == "" {
		return true
	}
	for _, a := range c.Actions {
		if a == action {
			return true
		}
	}
	return false
}

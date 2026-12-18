// Package oa 是总体工作台（$OA）服务端 API 的类型化客户端与能力注册表。
//
// 所有凭据（appId / appSecret）只通过服务端环境变量配置；客户端不打印请求体，
// 也不在错误信息或日志里输出 appSecret / ticket / targetUrl 中的票据。
package oa

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// FlexVersion 兼容总体 exchange/resolve 返回的字符串版本（"1"）与数字版本（1）。
type FlexVersion string

func (v *FlexVersion) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		*v = ""
		return nil
	}
	if len(raw) >= 2 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*v = FlexVersion(strings.TrimSpace(s))
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(data, &n); err == nil {
		*v = FlexVersion(n.String())
		return nil
	}
	return fmt.Errorf("无法解析能力版本：%s", raw)
}

func (v FlexVersion) String() string { return string(v) }

// IdentityCapability 是 exchange / identity/resolve 返回的能力视图条目。
type IdentityCapability struct {
	CapabilityCode string      `json:"capabilityCode"`
	Name           string      `json:"name"`
	Menu           string      `json:"menu,omitempty"`
	Domain         string      `json:"domain"`
	Actions        []string    `json:"actions"`
	Version        FlexVersion `json:"version"`
}

// SsoIdentityVo 是 POST /api/sso/exchange 与 /api/sso/identity/resolve 返回的 data。
type SsoIdentityVo struct {
	StaffID        string               `json:"staffId"`
	Name           string               `json:"name"`
	DeptID         string               `json:"deptId"`
	SubUnitID      *string              `json:"subUnitId"`
	RoleIDs        []string             `json:"roleIds"`
	Workspace      string               `json:"workspace"`
	Capabilities   []IdentityCapability `json:"capabilities"`
	DingtalkUserID *string              `json:"dingtalkUserId"`
}

// SubUnit 返回去空白的子单元名称。
func (s *SsoIdentityVo) SubUnit() string {
	if s == nil || s.SubUnitID == nil {
		return ""
	}
	return strings.TrimSpace(*s.SubUnitID)
}

// DingtalkID 返回去空白的钉钉 userid。
func (s *SsoIdentityVo) DingtalkID() string {
	if s == nil || s.DingtalkUserID == nil {
		return ""
	}
	return strings.TrimSpace(*s.DingtalkUserID)
}

// SsoTicketVo 是 POST /api/sso/tickets/issue 返回的 data。
type SsoTicketVo struct {
	Ticket    string `json:"ticket"`
	TargetURL string `json:"targetUrl"`
	Workspace string `json:"workspace"`
	ExpiresAt string `json:"expiresAt"`
}

// Capability 是能力上报条目（version 为正整数）。
type Capability struct {
	CapabilityCode string   `json:"capabilityCode"`
	Name           string   `json:"name"`
	Menu           string   `json:"menu,omitempty"`
	Domain         string   `json:"domain"`
	Actions        []string `json:"actions"`
	Version        int      `json:"version"`
}

// CapabilityDrift 是能力上报时已登记版本与本次上报版本不一致的条目。
type CapabilityDrift struct {
	CapabilityCode    string `json:"capabilityCode"`
	RegisteredVersion int    `json:"registeredVersion"`
	ReportedVersion   int    `json:"reportedVersion"`
}

// CapabilityReportVo 是 POST /api/sso/capabilities/report 返回的 data。
type CapabilityReportVo struct {
	Registered int               `json:"registered"`
	Added      []string          `json:"added"`
	Changed    []string          `json:"changed"`
	Unchanged  []string          `json:"unchanged"`
	Drift      []CapabilityDrift `json:"drift"`
}

// CheckInput 是实时权限判定入参（不含凭据，由客户端补充 appId/appSecret）。
type CheckInput struct {
	StaffID              string  `json:"staffId"`
	Domain               string  `json:"domain"`
	Action               string  `json:"action"`
	Secrecy              string  `json:"secrecy"`
	ResourceDeptID       string  `json:"resourceDeptId"`
	ResourceSubUnitID    *string `json:"resourceSubUnitId"`
	ResourceOwnerID      string  `json:"resourceOwnerId"`
	TaskRelatedToSubject bool    `json:"taskRelatedToSubject"`
	GrantedToSubject     bool    `json:"grantedToSubject"`
}

// CheckResult 是 POST /api/sso/check 返回的 data。
type CheckResult struct {
	Allowed   bool   `json:"allowed"`
	Reason    string `json:"reason"`
	RuleID    string `json:"ruleId"`
	RequestID string `json:"requestId"`
	DecidedAt string `json:"decidedAt"`
}

// TaskCreateInput 是 POST /api/sso/tasks/create 的业务入参。
type TaskCreateInput struct {
	StaffID        string   `json:"staffId"`
	Title          string   `json:"title"`
	Description    string   `json:"description,omitempty"`
	OwnerStaffID   string   `json:"ownerStaffId,omitempty"`
	MemberStaffIDs []string `json:"memberStaffIds,omitempty"`
	Prio           string   `json:"prio,omitempty"`
	Due            string   `json:"due,omitempty"`
	Progress       *int     `json:"progress,omitempty"`
	Note           string   `json:"note,omitempty"`
	RequestID      string   `json:"requestId"`
}

// TaskReportInput 是 POST /api/sso/tasks/report 的业务入参。
type TaskReportInput struct {
	Code      string `json:"code"`
	Event     string `json:"event"`
	Progress  *int   `json:"progress,omitempty"`
	Status    string `json:"status,omitempty"`
	Note      string `json:"note,omitempty"`
	RequestID string `json:"requestId"`
}

// TaskMemberVo 是 TaskVo.members 的元素。
type TaskMemberVo struct {
	StaffID string  `json:"staffId"`
	Name    string  `json:"name"`
	Dept    string  `json:"dept"`
	SubUnit *string `json:"subUnit"`
}

// TaskVo 是总体任务快照（客户端只依赖 code/status/progress 等少量字段）。
type TaskVo struct {
	ID               int64          `json:"id"`
	Code             string         `json:"code"`
	Title            string         `json:"title"`
	Type             string         `json:"type"`
	Dept             string         `json:"dept"`
	InitiatorStaffID string         `json:"initiatorStaffId"`
	OwnerStaffID     string         `json:"ownerStaffId"`
	Members          []TaskMemberVo `json:"members"`
	Status           string         `json:"status"`
	Progress         int            `json:"progress"`
	Due              string         `json:"due"`
	Source           string         `json:"source"`
	Description      string         `json:"description"`
	RejectReason     *string        `json:"rejectReason"`
	Origin           string         `json:"origin"`
	Readonly         bool           `json:"readonly"`
	CreatedAt        string         `json:"createdAt"`
	UpdatedAt        string         `json:"updatedAt"`
}

// TaskLogVo 是 POST /api/sso/tasks/logs 返回的 data 元素。
type TaskLogVo struct {
	ID              int64   `json:"id"`
	TaskCode        string  `json:"taskCode"`
	Event           string  `json:"event"`
	EventLabel      string  `json:"eventLabel"`
	FromStatus      *string `json:"fromStatus"`
	FromStatusLabel *string `json:"fromStatusLabel"`
	ToStatus        *string `json:"toStatus"`
	ToStatusLabel   *string `json:"toStatusLabel"`
	Progress        *int    `json:"progress"`
	ActorType       string  `json:"actorType"`
	ActorID         string  `json:"actorId"`
	ActorName       string  `json:"actorName"`
	Note            *string `json:"note"`
	LoggedAt        string  `json:"loggedAt"`
}

// DirectoryDept 是 POST /api/sso/directory/depts 返回的部门条目。
type DirectoryDept struct {
	DeptName    string `json:"deptName"`
	DeptCode    string `json:"deptCode"`
	ParentCode  string `json:"parentCode"`
	MemberCount int    `json:"memberCount"`
	HeadStaffID string `json:"headStaffId"`
	HeadName    string `json:"headName"`
}

// DirectoryStaff 是 POST /api/sso/directory/staff/query 返回的人员条目（字段白名单 4 个）。
type DirectoryStaff struct {
	StaffID   string  `json:"staffId"`
	Name      string  `json:"name"`
	DeptID    string  `json:"deptId"`
	SubUnitID *string `json:"subUnitId"`
}

// SubUnit 返回去空白的子单元名称。
func (d DirectoryStaff) SubUnit() string {
	if d.SubUnitID == nil {
		return ""
	}
	return strings.TrimSpace(*d.SubUnitID)
}

// TruncateRunes 按字符数安全截断文本。
func TruncateRunes(text string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max])
}

// ParseCapabilities 解析本地保存的能力快照 JSON。
func ParseCapabilities(raw []byte) []IdentityCapability {
	if len(raw) == 0 {
		return []IdentityCapability{}
	}
	var out []IdentityCapability
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []IdentityCapability{}
	}
	return out
}

// VersionInt 尝试把字符串版本转成整数（仅用于诊断/比对，不用于上报）。
func VersionInt(v FlexVersion) int {
	n, _ := strconv.Atoi(strings.TrimSpace(string(v)))
	return n
}

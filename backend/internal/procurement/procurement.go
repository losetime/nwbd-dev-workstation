// Package procurement 组装并发起钉钉「采购审批」。
//
// 采购生产阶段完成「项目硬件采购清单」任务后，流程管家给项目经理一条 L2 提议；
// 批准后由这里按钉钉模板的控件 label 填值并发起审批实例。
//
// 钉钉发起审批实例的 formComponentValues 里 id 是选填、name 必须等于控件 label，
// 所以这里只按 label 传值，不依赖控件 ID，模板改版时用 NWBD_WS_PROCUREMENT_FIELDS 覆盖即可。
package procurement

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

// 逻辑字段名，配置 JSON 的 key。
const (
	KeyCompany    = "company"
	KeyApplicant  = "applicant"
	KeyDepartment = "department"
	KeyProjectNo  = "project_no"
	KeyType       = "type"
	KeyReason     = "reason"
	KeyAmount     = "amount"
	KeyList       = "list"
	KeyRemark     = "remark"
)

// DefaultLabels 是钉钉「采购」模板默认的控件 label，按截图对齐。
var DefaultLabels = map[string]string{
	KeyCompany:    "所属公司",
	KeyApplicant:  "申请人",
	KeyDepartment: "部门",
	KeyProjectNo:  "项目编号",
	KeyType:       "采购类型",
	KeyReason:     "申请事由",
	KeyAmount:     "金额（元）",
	KeyList:       "采购清单",
	KeyRemark:     "备注",
}

// Labels 合并默认 label 与配置覆盖。
func Labels(raw string) map[string]string {
	out := make(map[string]string, len(DefaultLabels))
	for k, v := range DefaultLabels {
		out[k] = v
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	var override map[string]string
	if err := json.Unmarshal([]byte(raw), &override); err != nil {
		return out
	}
	for k, v := range override {
		if strings.TrimSpace(v) != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// Input 是组装表单需要的上下文。
type Input struct {
	ProcessCode string
	AgentID     int64
	// DeptID 是发起人（项目经理）的钉钉部门 ID。
	DeptID int64
	// Manager 是批准并发起审批的人，通常是项目经理。
	Manager *store.Person
	Project *store.Project
	// Plan 是已解析的项目策划书，用来取硬件清单与硬件费用预算。
	Plan *plandoc.Document
	// Link 是采购清单的下载/查看地址。
	Link string
	// Company、Type、ProjectNoMode 来自配置。
	Company       string
	Type          string
	ProjectNoMode string
	Labels        map[string]string
}

// BuildFormValues 按 label 组装钉钉表单值；缺关键信息时返回可读错误。
func BuildFormValues(in Input) ([]dingtalk.FormValue, error) {
	if in.Manager == nil || strings.TrimSpace(in.Manager.DingTalkUserID) == "" {
		return nil, fmt.Errorf("项目经理缺少钉钉账号，无法发起采购审批")
	}
	if in.DeptID == 0 {
		return nil, fmt.Errorf("无法确定发起人的部门，无法发起采购审批")
	}
	if in.Project == nil {
		return nil, fmt.Errorf("项目不存在")
	}
	labels := in.Labels
	if len(labels) == 0 {
		labels = DefaultLabels
	}

	projectNo, err := projectNoValue(in)
	if err != nil {
		return nil, err
	}

	amount := hardwareBudget(in.Plan)
	items := 0
	if in.Plan != nil {
		items = len(in.Plan.Hardware)
	}
	reason := procurementReason(in.Project, items, amount)
	link := strings.TrimSpace(in.Link)
	remark := "采购清单见链接"
	if link != "" {
		remark = "采购清单：" + link
	}

	company := strings.TrimSpace(in.Company)
	if company == "" {
		company = "诺维北斗"
	}
	procureType := strings.TrimSpace(in.Type)
	if procureType == "" {
		procureType = "项目采购"
	}

	values := []dingtalk.FormValue{
		{Name: labels[KeyCompany], Value: company},
		{Name: labels[KeyApplicant], Value: `["` + in.Manager.DingTalkUserID + `"]`},
		{Name: labels[KeyDepartment], Value: strconv.FormatInt(in.DeptID, 10)},
		{Name: labels[KeyProjectNo], Value: projectNo},
		{Name: labels[KeyType], Value: procureType},
		{Name: labels[KeyReason], Value: reason},
		{Name: labels[KeyAmount], Value: amount},
		{Name: labels[KeyList], Value: link},
		{Name: labels[KeyRemark], Value: remark},
	}
	for _, v := range values {
		if strings.TrimSpace(v.Name) == "" {
			return nil, fmt.Errorf("采购审批表单控件 label 为空，请检查 NWBD_WS_PROCUREMENT_FIELDS")
		}
	}
	return values, nil
}

// Start 组装表单并发起审批实例，返回实例 ID。
func Start(ctx context.Context, client *dingtalk.ApprovalClient, in Input) (string, error) {
	if client == nil || !client.Enabled() {
		return "", fmt.Errorf("未配置审批应用，无法发起钉钉审批")
	}
	values, err := BuildFormValues(in)
	if err != nil {
		return "", err
	}
	instanceID, err := client.StartProcess(ctx, dingtalk.StartInput{
		ProcessCode:  in.ProcessCode,
		OriginatorID: in.Manager.DingTalkUserID,
		DeptID:       in.DeptID,
		AgentID:      in.AgentID,
		FormValues:   values,
	})
	if err != nil {
		return "", fmt.Errorf("发起采购审批失败：%w", err)
	}
	return instanceID, nil
}

// Summary 返回策划书里的硬件清单项数与硬件费用金额（元）。
func Summary(doc *plandoc.Document) (items int, amount string) {
	if doc != nil {
		items = len(doc.Hardware)
	}
	return items, hardwareBudget(doc)
}

// projectNoValue 取「项目编号」控件值。
//   - relate：关联审批单，默认关联当前项目的 03 合同审批实例；
//   - code：直接填项目代号。
func projectNoValue(in Input) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(in.ProjectNoMode))
	if mode == "code" {
		if code := strings.TrimSpace(in.Project.Code); code != "" {
			return code, nil
		}
		return "", fmt.Errorf("项目缺少项目代号，无法填写「项目编号」")
	}
	if instance := strings.TrimSpace(in.Project.ContractInstanceID); instance != "" {
		return instance, nil
	}
	return "", fmt.Errorf("项目还没有关联的审批单（03 合同/04 项目策划），无法填写「项目编号」")
}

// hardwareBudget 取策划书预算里的「硬件费用」（元）。
func hardwareBudget(doc *plandoc.Document) string {
	if doc == nil {
		return "0"
	}
	for _, row := range doc.Budget {
		if !strings.Contains(row.Item, "硬件") {
			continue
		}
		if value, ok := parseAmount(row.Amount); ok {
			return strconv.FormatFloat(value, 'f', 2, 64)
		}
	}
	return "0"
}

// procurementReason 生成「申请事由」。
func procurementReason(project *store.Project, items int, amount string) string {
	name := ""
	if project != nil {
		name = strings.TrimSpace(project.Name)
	}
	if name == "" {
		name = "本项目"
	}
	reason := "按《项目策划书》采购" + name + "所需物资"
	if items > 0 {
		reason += fmt.Sprintf("，共 %d 项", items)
	}
	reason += "，金额 " + amount + " 元，用于「采购生产」阶段交付。"
	return reason
}

// parseAmount 认「530000」「530,000」「53 万」「53.5万元」这类写法，统一换算成元。
func parseAmount(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "*") {
		return 0, false
	}
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "，", "")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.TrimSuffix(s, "元")
	multiplier := 1.0
	if strings.HasSuffix(s, "万") {
		multiplier = 10000
		s = strings.TrimSuffix(s, "万")
	}
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v * multiplier, true
}

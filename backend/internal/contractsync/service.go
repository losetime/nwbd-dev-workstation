// Package contractsync 把 03 销售合同签订的审批结果落到项目台账。
package contractsync

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/store"
)

// Apply 处理一条合同签订审批实例：通过则建项目，撤销/拒绝则打标。
//
// 幂等：同一实例或同一项目编号只会建一次；重复调用只补关联。
func Apply(ctx context.Context, st *store.Store, approval *dingtalk.ApprovalClient, log *slog.Logger, instanceID string) error {
	inst, err := approval.GetInstance(ctx, instanceID)
	if err != nil {
		return fmt.Errorf("拉取合同审批详情失败: %w", err)
	}
	status := strings.ToUpper(inst.Status)

	switch status {
	case "TERMINATED":
		if id, err := st.MarkContractStatus(ctx, instanceID, "已撤销"); err != nil {
			return err
		} else if id != "" {
			log.Info("合同已撤销，项目已打标", "project", id, "instance", instanceID)
		}
		return nil
	case "COMPLETED":
		if strings.EqualFold(inst.Result, "refuse") {
			if id, err := st.MarkContractStatus(ctx, instanceID, "已拒绝"); err != nil {
				return err
			} else if id != "" {
				log.Info("合同被拒绝，项目已打标", "project", id, "instance", instanceID)
			}
			return nil
		}
	default:
		return nil
	}

	return createProjectIfAbsent(ctx, st, inst, log, "合同审批通过")
}

// ApplyAssigned 在「项目部经理指派项目经理」节点完成时提前建项目。
//
// 只处理该节点已完成且项目经理已填写的实例；最终通过时 Apply 仍会兜底。
func ApplyAssigned(
	ctx context.Context, st *store.Store, approval *dingtalk.ApprovalClient, log *slog.Logger,
	instanceID, nodeName string,
) error {
	inst, err := approval.GetInstance(ctx, instanceID)
	if err != nil {
		return fmt.Errorf("拉取合同审批详情失败: %w", err)
	}
	status := strings.ToUpper(inst.Status)
	if status == "TERMINATED" || (status == "COMPLETED" && strings.EqualFold(inst.Result, "refuse")) {
		return nil
	}
	if !managerAssigned(inst, nodeName) {
		return nil
	}
	if strings.TrimSpace(contractManagerID(inst)) == "" {
		log.Info("项目经理尚未填写，暂不建项目", "instance", instanceID)
		return nil
	}
	return createProjectIfAbsent(ctx, st, inst, log, "项目经理指派节点完成")
}

// managerAssigned 判断指定节点是否已完成并同意。
func managerAssigned(inst *dingtalk.ProcessInstance, nodeName string) bool {
	nodeName = strings.TrimSpace(nodeName)
	if nodeName == "" {
		nodeName = "项目部经理指派项目经理"
	}
	for _, op := range inst.Operations {
		if strings.Contains(op.ShowName, nodeName) && strings.EqualFold(op.Result, "agree") {
			return true
		}
	}
	return false
}

// createProjectIfAbsent 按审批表单建项目；已存在或已关联时跳过。
func createProjectIfAbsent(
	ctx context.Context, st *store.Store, inst *dingtalk.ProcessInstance, log *slog.Logger, trigger string,
) error {
	if existing, err := st.ProjectByContractInstance(ctx, inst.ID); err != nil {
		return err
	} else if existing != nil {
		return nil
	}

	code := strings.TrimSpace(inst.FormValueByName("项目代号"))
	name := strings.TrimSpace(inst.FormValueByName("合同名称"))
	customer := strings.TrimSpace(inst.FormValueByName("甲方单位"))
	amount := parseMoney(inst.FormValueByName("合同金额（元）"))
	managerID := contractManagerID(inst)

	if code != "" {
		if existing, err := st.ProjectByCode(ctx, code); err == nil && existing != nil {
			if err := st.LinkContract(ctx, existing.ID, inst.ID, inst.BusinessID); err != nil {
				return err
			}
			log.Info("合同已关联到已有项目", "project", existing.ID, "code", code)
			return nil
		}
	}
	if name == "" {
		name = "未命名合同-" + shortID(inst.BusinessID, inst.ID)
	}

	managers := []string{}
	createdBy := ""
	if managerID != "" {
		if person, err := st.GetPersonByDingID(ctx, managerID); err == nil && person != nil {
			managers = append(managers, person.ID)
			createdBy = person.ID
		}
	}

	project, err := st.CreateProject(ctx, store.ProjectInput{
		Code: code, Name: name, Type: "合同实施项目", Customer: customer,
		ContractAmount: amount, ManagerIDs: managers, CreatedBy: createdBy,
		ContractInstanceID: inst.ID, ContractBusinessID: inst.BusinessID,
		ContractDraftURL: contractDraftURL(inst),
		Source:           "钉钉审批",
	}, domain.StageTemplates["合同实施项目"])
	if err != nil {
		return err
	}
	log.Info(trigger+"，已自动创建项目", "project", project.ID, "code", code, "name", name)
	payload, _ := json.Marshal(map[string]any{
		"code": code, "name": name, "type": "合同实施项目", "source": "钉钉审批", "trigger": trigger,
	})
	if err := st.EmitEvent(ctx, store.EventInput{
		Type: "project.created", AggregateType: "project", AggregateID: project.ID,
		ProjectID: project.ID, ActorType: "system", Payload: payload,
	}); err != nil {
		log.Warn("写入项目创建事件失败", "project", project.ID, "error", err)
	}
	// 首阶段任务（含项目策划）由流程管家在 project.created 事件里自动生成，
	// 这里不再单独给部门经理建「创建项目策划任务」待办。
	return nil
}

// contractDraftURL 取合同初稿的直链下载地址。
//
// 03 表单里「合同初稿文件存放位置」现在约定填直链；如果只是文件夹页面，
// 这里也先存下来，由 runner 下载时判断是否真的能拿到文件。
func contractDraftURL(inst *dingtalk.ProcessInstance) string {
	first := ""
	for _, f := range inst.FormValues {
		value := strings.TrimSpace(f.Value)
		if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
			continue
		}
		if strings.Contains(f.Name, "初稿") {
			return value
		}
		if first == "" && looksLikeFileURL(value) {
			first = value
		}
	}
	return first
}

// looksLikeFileURL 判断 URL 是否像文件地址，避免把普通链接误当合同初稿。
func looksLikeFileURL(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{".pdf", ".doc", ".docx", ".zip", "download", "/files/"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func contractManagerID(inst *dingtalk.ProcessInstance) string {
	for _, f := range inst.FormValues {
		if !strings.Contains(f.Name, "项目经理") || f.ExtValue == "" {
			continue
		}
		var items []struct {
			EmplID string `json:"emplId"`
			Name   string `json:"name"`
		}
		if err := json.Unmarshal([]byte(f.ExtValue), &items); err == nil && len(items) > 0 {
			return items[0].EmplID
		}
	}
	return ""
}

func parseMoney(raw string) *float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil
	}
	return &value
}

func shortID(values ...string) string {
	for _, v := range values {
		if v != "" {
			if len(v) > 6 {
				return v[len(v)-6:]
			}
			return v
		}
	}
	return "unknown"
}

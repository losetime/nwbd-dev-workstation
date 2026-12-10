// Package contractsync 把 03 销售合同签订的审批结果落到项目台账，
// 并在 Nextcloud 上创建/维护项目文件目录。
package contractsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/filedir"
	"nwbd-dev-workstation/internal/nextcloud"
	"nwbd-dev-workstation/internal/store"
)

// FileSync 是项目目录同步所需的依赖。
//
// 未装配时（例如只跑单元测试）建目录与评论都会被跳过，
// 项目台账逻辑不受影响。
type FileSync struct {
	Store    *store.Store
	DAV      *nextcloud.Client
	Approval *dingtalk.ApprovalClient
	Cfg      config.Config
	Log      *slog.Logger
}

var activeFiles *FileSync

// ConfigureFiles 装配项目目录同步；应在进程启动时调用一次。
func ConfigureFiles(f *FileSync) { activeFiles = f }

func active() *FileSync {
	if activeFiles == nil || activeFiles.Store == nil || activeFiles.DAV == nil || !activeFiles.DAV.Enabled() {
		return nil
	}
	return activeFiles
}

// Start 处理「合同审批发起」：建项目台账 + 建 14 个目录 + 回写评论。
//
// 与旧 file-manage 一致：发起即建，代号为空时用「待定-」占位。
func Start(ctx context.Context, st *store.Store, approval *dingtalk.ApprovalClient, log *slog.Logger, instanceID string) error {
	inst, err := approval.GetInstance(ctx, instanceID)
	if err != nil {
		return fmt.Errorf("拉取合同审批详情失败: %w", err)
	}
	return StartInstance(ctx, st, log, inst)
}

// StartInstance 与 Start 相同，但复用已取到的审批详情，避免重复调用钉钉接口。
func StartInstance(ctx context.Context, st *store.Store, log *slog.Logger, inst *dingtalk.ProcessInstance) error {
	if isRejected(inst) {
		return nil
	}
	project, err := createProjectIfAbsent(ctx, st, inst, log, "合同审批发起")
	if err != nil {
		return err
	}
	return syncFiles(ctx, project, inst, log)
}

// Apply 处理一条合同签订审批实例：通过则建项目，撤销/拒绝则打标。
//
// 幂等：同一实例或同一项目编号只会建一次；重复调用只补关联。
func Apply(ctx context.Context, st *store.Store, approval *dingtalk.ApprovalClient, log *slog.Logger, instanceID string) error {
	inst, err := approval.GetInstance(ctx, instanceID)
	if err != nil {
		return fmt.Errorf("拉取合同审批详情失败: %w", err)
	}
	return ApplyInstance(ctx, st, log, inst)
}

// ApplyInstance 与 Apply 相同，但复用已取到的审批详情。
func ApplyInstance(ctx context.Context, st *store.Store, log *slog.Logger, inst *dingtalk.ProcessInstance) error {
	status := strings.ToUpper(inst.Status)

	switch status {
	case "TERMINATED":
		if id, err := st.MarkContractStatus(ctx, inst.ID, "已撤销"); err != nil {
			return err
		} else if id != "" {
			log.Info("合同已撤销，项目已打标", "project", id, "instance", inst.ID)
		}
		return nil
	case "COMPLETED":
		if strings.EqualFold(inst.Result, "refuse") {
			if id, err := st.MarkContractStatus(ctx, inst.ID, "已拒绝"); err != nil {
				return err
			} else if id != "" {
				log.Info("合同被拒绝，项目已打标", "project", id, "instance", inst.ID)
			}
			return nil
		}
	default:
		return nil
	}

	project, err := createProjectIfAbsent(ctx, st, inst, log, "合同审批通过")
	if err != nil {
		return err
	}
	return syncFiles(ctx, project, inst, log)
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
	if isRejected(inst) {
		return nil
	}
	if !managerAssigned(inst, nodeName) {
		return nil
	}
	if strings.TrimSpace(contractManagerID(inst)) == "" {
		log.Info("项目经理尚未填写，暂不建项目", "instance", instanceID)
		return nil
	}

	project, err := createProjectIfAbsent(ctx, st, inst, log, "项目经理指派节点完成")
	if err != nil {
		return err
	}
	return syncFiles(ctx, project, inst, log)
}

// Rebuild 按当前审批状态补建/修复项目目录：已完成走 Apply，进行中走 Start。
func Rebuild(ctx context.Context, st *store.Store, approval *dingtalk.ApprovalClient, log *slog.Logger, instanceID string) error {
	inst, err := approval.GetInstance(ctx, instanceID)
	if err != nil {
		return fmt.Errorf("拉取审批详情失败: %w", err)
	}
	return RebuildInstance(ctx, st, log, inst)
}

// RebuildInstance 与 Rebuild 相同，但复用已取到的审批详情。
func RebuildInstance(ctx context.Context, st *store.Store, log *slog.Logger, inst *dingtalk.ProcessInstance) error {
	if isRejected(inst) {
		return fmt.Errorf("审批已撤销或被拒绝，不能建目录")
	}
	if strings.EqualFold(inst.Status, "COMPLETED") {
		return ApplyInstance(ctx, st, log, inst)
	}
	return StartInstance(ctx, st, log, inst)
}

// isRejected 判断审批是否已撤销或被拒绝。
func isRejected(inst *dingtalk.ProcessInstance) bool {
	status := strings.ToUpper(inst.Status)
	if status == "TERMINATED" {
		return true
	}
	return status == "COMPLETED" && strings.EqualFold(inst.Result, "refuse")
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

// createProjectIfAbsent 按审批表单建项目；已存在或已关联时直接返回。
func createProjectIfAbsent(
	ctx context.Context, st *store.Store, inst *dingtalk.ProcessInstance, log *slog.Logger, trigger string,
) (*store.Project, error) {
	if existing, err := st.ProjectByContractInstance(ctx, inst.ID); err != nil {
		return nil, err
	} else if existing != nil {
		return existing, nil
	}

	code := strings.TrimSpace(inst.FormValueByName("项目代号"))
	name := strings.TrimSpace(inst.FormValueByName("合同名称"))
	customer := strings.TrimSpace(inst.FormValueByName("甲方单位"))
	amount := parseMoney(inst.FormValueByName("合同金额（元）"))
	managerID := contractManagerID(inst)

	if code != "" {
		if existing, err := st.ProjectByCode(ctx, code); err == nil && existing != nil {
			if err := st.LinkContract(ctx, existing.ID, inst.ID, inst.BusinessID); err != nil {
				return nil, err
			}
			log.Info("合同已关联到已有项目", "project", existing.ID, "code", code)
			return existing, nil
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
		return nil, err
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
	return project, nil
}

// syncFiles 建目录、按需改名、回写评论；失败会返回错误让事件重投。
func syncFiles(
	ctx context.Context, project *store.Project, inst *dingtalk.ProcessInstance, log *slog.Logger,
) error {
	fs := active()
	if fs == nil {
		return nil
	}

	code := strings.TrimSpace(inst.FormValueByName("项目代号"))
	dirName, _ := filedir.BuildDirectoryName(code, strings.TrimSpace(inst.FormValueByName("合同名称")))

	prev, err := fs.Store.FileDir(ctx, project.ID)
	if err != nil {
		return err
	}
	prevName := ""
	if prev != nil {
		prevName = prev.DirName
	}

	renamed := prevName != "" && prevName != dirName
	if renamed {
		if err := filedir.Rename(ctx, fs.DAV, prevName, dirName); err != nil {
			if !nextcloud.IsNotFound(err) {
				_ = fs.Store.UpsertFileDir(ctx, project.ID, prevName, "failed", err.Error())
				return fmt.Errorf("重命名项目目录失败: %w", err)
			}
			// 旧目录已被人工改名或删除：不阻断，直接按新名字重建。
			log.Warn("旧目录不存在，按新名字重建", "project", project.ID, "from", prevName, "to", dirName)
		}
		if err := fs.Store.SetProjectCodeIfEmpty(ctx, project.ID, code); err != nil {
			log.Warn("补写项目代号失败", "project", project.ID, "error", err)
		}
	}

	if err := fs.Store.UpsertFileDir(ctx, project.ID, dirName, "creating", ""); err != nil {
		return err
	}
	if _, err := filedir.Ensure(ctx, fs.DAV, dirName); err != nil {
		_ = fs.Store.UpsertFileDir(ctx, project.ID, dirName, "failed", err.Error())
		return fmt.Errorf("创建项目目录失败: %w", err)
	}
	if err := fs.Store.UpsertFileDir(ctx, project.ID, dirName, "ready", ""); err != nil {
		return err
	}

	if fs.Cfg.FileCommentEnabled {
		if err := fs.comment(ctx, project, inst, dirName, renamed); err != nil {
			log.Warn("回写审批评论失败", "project", project.ID, "error", err)
		}
	}
	return nil
}

// comment 把目录地址写到审批单；同一目录只写一次。
func (f *FileSync) comment(
	ctx context.Context, project *store.Project, inst *dingtalk.ProcessInstance, dirName string, renamed bool,
) error {
	if f.Approval == nil {
		return errors.New("审批客户端不可用")
	}

	cur, err := f.Store.FileDir(ctx, project.ID)
	if err != nil {
		return err
	}
	if cur != nil && cur.CommentedDir == dirName {
		return nil
	}

	userID := strings.TrimSpace(f.Cfg.FileCommentUser)
	if userID == "" {
		userID = strings.TrimSpace(inst.OriginatorID)
	}
	if userID == "" {
		return errors.New("缺少评论人 userId")
	}

	verb := "已创建"
	if renamed {
		verb = "已更新为"
	}
	text := fmt.Sprintf("【系统通知】项目目录%s：%s\n打开：%s", verb, dirName, f.DAV.Link(dirName))

	if err := f.Approval.AddComment(ctx, inst.ID, userID, text); err != nil {
		return err
	}
	if err := f.Store.SetFileDirComment(ctx, project.ID, dirName); err != nil {
		f.Log.Warn("记录评论状态失败", "project", project.ID, "error", err)
	}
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

// Package approvalcache 封装钉钉审批实例的本地快照读取、事件刷新与业务应用。
package approvalcache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"nwbd-dev-workstation/internal/approvalsync"
	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/contractsync"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/planapproval"
	"nwbd-dev-workstation/internal/procurement"
	"nwbd-dev-workstation/internal/store"
)

const (
	contractCatalogStateKey = "contract_catalog"
	approvalCatchUpStateKey = "approval_catchup"
)

const (
	catchUpOverlap       = 5 * time.Minute
	initialCatchUpWindow = 24 * time.Hour
	maxCatchUpWindow     = 119 * 24 * time.Hour
)

// ErrDisabled 表示审批应用未配置凭据。
var ErrDisabled = errors.New("未配置审批应用凭据")

// Service 统一管理审批缓存快照：读缓存、按需刷新、应用到业务表。
type Service struct {
	st          *store.Store
	approval    *dingtalk.ApprovalClient
	cfg         config.Config
	log         *slog.Logger
	catchUpMu   sync.Mutex
	catalogMu   sync.Mutex
	retryMu     sync.Mutex
	retryTimers map[string]*time.Timer
}

const (
	applyRetryBaseDelay = 30 * time.Second
	applyRetryMaxDelay  = 10 * time.Minute
)

func applyRetryDelay(retryCount int) time.Duration {
	if retryCount < 0 {
		retryCount = 0
	}
	delay := applyRetryBaseDelay << retryCount
	if delay > applyRetryMaxDelay || delay <= 0 {
		return applyRetryMaxDelay
	}
	return delay
}

// ChangeStartInput 是发起 05 项目变更审批所需上下文。
type ChangeStartInput struct {
	Project      *store.Project
	User         *store.Person
	Type         string
	Source       string
	Content      string
	Reason       string
	Impact       string
	BudgetBefore *float64
	BudgetAfter  *float64
	PlanDueAfter string
	MaterialPath string
	DeptID       int64
}

type approvalCatchUpState struct {
	Cursor         string `json:"cursor,omitempty"`
	LastFinishedAt string `json:"last_finished_at,omitempty"`
}

type timeWindow struct {
	start time.Time
	end   time.Time
}

// New 构造审批缓存服务。
func New(st *store.Store, approval *dingtalk.ApprovalClient, cfg config.Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{st: st, approval: approval, cfg: cfg, log: log}
}

// Enabled 表示是否可访问钉钉审批接口。
func (s *Service) Enabled() bool {
	return s != nil && s.approval != nil && s.approval.Enabled()
}

// BizTypeForProcessCode 根据流程编码判断审批业务类型。
func (s *Service) BizTypeForProcessCode(processCode string) string {
	code := strings.TrimSpace(processCode)
	switch {
	case code != "" && code == strings.TrimSpace(s.cfg.ContractProcessCode):
		return store.ApprovalBizContract
	case code != "" && code == strings.TrimSpace(s.cfg.ApprovalProcessCode):
		return store.ApprovalBizProjectPlan
	case code != "" && code == strings.TrimSpace(s.cfg.ProcurementProcessCode):
		return store.ApprovalBizProcurement
	case code != "" && code == strings.TrimSpace(s.cfg.ChangeProcessCode):
		return store.ApprovalBizChange
	default:
		return store.ApprovalBizUnknown
	}
}

// ProcessCodeForTaskType 返回任务类型关联的审批流程编码。
func (s *Service) ProcessCodeForTaskType(taskTypeCode string) string {
	switch strings.TrimSpace(taskTypeCode) {
	case store.TaskTypeProjectPlanCode:
		return s.cfg.ApprovalProcessCode
	case store.TaskTypeProcurementListCode:
		return s.cfg.ProcurementProcessCode
	default:
		return ""
	}
}

// ProcessCodeForBizType 返回业务类型对应的流程编码。
func (s *Service) ProcessCodeForBizType(bizType string) string {
	switch strings.TrimSpace(bizType) {
	case store.ApprovalBizContract:
		return s.cfg.ContractProcessCode
	case store.ApprovalBizProjectPlan:
		return s.cfg.ApprovalProcessCode
	case store.ApprovalBizProcurement:
		return s.cfg.ProcurementProcessCode
	case store.ApprovalBizChange:
		return s.cfg.ChangeProcessCode
	default:
		return ""
	}
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	v := t
	return &v
}

func timePtrCopy(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	v := *t
	return &v
}

func snapshotInputFromInstance(
	inst *dingtalk.ProcessInstance, processCode, bizType, source string,
) store.ApprovalSaveInput {
	if inst == nil {
		return store.ApprovalSaveInput{}
	}
	if strings.TrimSpace(bizType) == "" {
		bizType = store.ApprovalBizUnknown
	}
	projectCode := ""
	if bizType == store.ApprovalBizContract {
		projectCode = strings.TrimSpace(inst.FormValueByName("项目代号"))
	}
	formValues := make([]store.ApprovalFormValue, 0, len(inst.FormValues))
	for _, f := range inst.FormValues {
		formValues = append(formValues, store.ApprovalFormValue{
			ID: f.ID, Name: f.Name, Value: f.Value, ExtValue: f.ExtValue,
		})
	}
	tasks := make([]store.ApprovalTask, 0, len(inst.Tasks))
	for _, t := range inst.Tasks {
		tasks = append(tasks, store.ApprovalTask{
			TaskID: t.TaskID, UserID: t.UserID, Status: t.Status, Result: t.Result,
			ActivityID: t.Activity, GroupName: t.GroupName,
			CreatedAt: timePtrCopy(t.CreatedAt), FinishedAt: timePtrCopy(t.FinishedAt),
		})
	}
	ops := make([]store.ApprovalOperation, 0, len(inst.Operations))
	for _, op := range inst.Operations {
		ops = append(ops, store.ApprovalOperation{
			UserID: op.UserID, Date: timePtr(op.Date), Type: op.Type, Result: op.Result,
			Remark: op.Remark, ShowName: op.ShowName,
		})
	}
	return store.ApprovalSaveInput{
		InstanceID:       inst.ID,
		ProcessCode:      processCode,
		BizType:          bizType,
		Title:            inst.Title,
		Status:           inst.Status,
		Result:           inst.Result,
		BusinessID:       inst.BusinessID,
		OriginatorUserID: inst.OriginatorID,
		ProjectCode:      projectCode,
		CurrentNode:      inst.CurrentNode,
		CurrentNodeName:  inst.CurrentNodeName,
		FormValues:       formValues,
		Tasks:            tasks,
		Operations:       ops,
		DingCreatedAt:    timePtr(inst.CreateTime),
		DingFinishedAt:   timePtrCopy(inst.FinishTime),
		FetchSource:      source,
	}
}

// ToProcessInstance 把本地缓存快照还原成审批实例结构，供业务应用逻辑复用。
func ToProcessInstance(a *store.ApprovalCache) *dingtalk.ProcessInstance {
	if a == nil {
		return nil
	}
	inst := &dingtalk.ProcessInstance{
		ID:              a.InstanceID,
		Title:           a.Title,
		Status:          a.Status,
		Result:          a.Result,
		BusinessID:      a.BusinessID,
		OriginatorID:    a.OriginatorUserID,
		FormValues:      make([]dingtalk.FormValue, 0, len(a.FormValues)),
		Tasks:           make([]dingtalk.InstanceTask, 0, len(a.Tasks)),
		Operations:      make([]dingtalk.InstanceOperation, 0, len(a.Operations)),
		CurrentNode:     a.CurrentNode,
		CurrentNodeName: a.CurrentNodeName,
	}
	if a.DingCreatedAt != nil {
		inst.CreateTime = *a.DingCreatedAt
	}
	if a.DingFinishedAt != nil {
		finish := *a.DingFinishedAt
		inst.FinishTime = &finish
	}
	for _, f := range a.FormValues {
		inst.FormValues = append(inst.FormValues, dingtalk.FormValue{
			ID: f.ID, Name: f.Name, Value: f.Value, ExtValue: f.ExtValue,
		})
	}
	for _, t := range a.Tasks {
		inst.Tasks = append(inst.Tasks, dingtalk.InstanceTask{
			TaskID: t.TaskID, UserID: t.UserID, Status: t.Status, Result: t.Result,
			Activity: t.ActivityID, GroupName: t.GroupName,
			CreatedAt: timePtrCopy(t.CreatedAt), FinishedAt: timePtrCopy(t.FinishedAt),
		})
	}
	for _, op := range a.Operations {
		var date time.Time
		if op.Date != nil {
			date = *op.Date
		}
		inst.Operations = append(inst.Operations, dingtalk.InstanceOperation{
			UserID: op.UserID, Date: date, Type: op.Type, Result: op.Result,
			Remark: op.Remark, ShowName: op.ShowName,
		})
	}
	return inst
}

// RecordStarted 记录本地发起审批后的占位缓存（不访问钉钉）。
func (s *Service) RecordStarted(ctx context.Context, in store.ApprovalSaveInput) (*store.ApprovalCache, error) {
	if strings.TrimSpace(in.BizType) == "" || in.BizType == store.ApprovalBizUnknown {
		in.BizType = s.BizTypeForProcessCode(in.ProcessCode)
	}
	if strings.TrimSpace(in.FetchSource) == "" {
		in.FetchSource = store.ApprovalFetchStart
	}
	return s.st.SaveApprovalStarted(ctx, in)
}

// RecordEvent 记录 Stream 事件元数据。
func (s *Service) RecordEvent(ctx context.Context, in store.ApprovalEventInput) (*store.ApprovalCache, error) {
	if strings.TrimSpace(in.BizType) == "" || in.BizType == store.ApprovalBizUnknown {
		in.BizType = s.BizTypeForProcessCode(in.ProcessCode)
	}
	return s.st.RecordApprovalEvent(ctx, in)
}

// Refresh 调用一次钉钉 GetInstance 并保存完整快照；同一实例通过租约避免并发重复拉取。
func (s *Service) Refresh(ctx context.Context, instanceID, processCode, source string) (*store.ApprovalCache, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return nil, fmt.Errorf("缺少审批实例 ID")
	}
	existing, err := s.st.GetApprovalCache(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		_, err = s.st.SaveApprovalStarted(ctx, store.ApprovalSaveInput{
			InstanceID:  instanceID,
			ProcessCode: strings.TrimSpace(processCode),
			BizType:     s.BizTypeForProcessCode(processCode),
			Status:      store.ApprovalStatusRunning,
			FetchSource: store.ApprovalFetchOnDemand,
		})
		if err != nil {
			return nil, err
		}
		existing, err = s.st.GetApprovalCache(ctx, instanceID)
		if err != nil {
			return nil, err
		}
	}
	if existing == nil {
		return nil, fmt.Errorf("审批缓存占位记录创建失败")
	}

	processCode = strings.TrimSpace(processCode)
	if processCode == "" {
		processCode = existing.ProcessCode
	}
	bizType := s.BizTypeForProcessCode(processCode)
	if bizType == store.ApprovalBizUnknown && existing.BizType != "" && existing.BizType != store.ApprovalBizUnknown {
		bizType = existing.BizType
	}

	owner := "refresh-" + store.NewID()
	claimed, err := s.st.ClaimApprovalRefresh(ctx, instanceID, owner, 45*time.Second)
	if err != nil {
		return nil, err
	}
	if !claimed {
		cur, err := s.st.GetApprovalCache(ctx, instanceID)
		if err != nil {
			return nil, err
		}
		if cur != nil && cur.DetailsFetchedAt != nil {
			return cur, nil
		}
		return nil, fmt.Errorf("审批实例 %s 正在刷新", instanceID)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.st.ReleaseApprovalRefresh(cleanupCtx, instanceID, owner)
	}()

	inst, err := s.approval.GetInstance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(source) == "" {
		source = store.ApprovalFetchOnDemand
	}
	input := snapshotInputFromInstance(inst, processCode, bizType, source)
	return s.st.SaveApprovalSnapshot(ctx, input)
}

// GetOrRefresh 优先读本地完整快照；缓存缺失或只有占位记录时才拉一次钉钉。
func (s *Service) GetOrRefresh(ctx context.Context, instanceID, processCode, source string) (*store.ApprovalCache, error) {
	row, err := s.st.GetApprovalCache(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	if row != nil && row.DetailsFetchedAt != nil && strings.TrimSpace(row.Status) != "" {
		return row, nil
	}
	return s.Refresh(ctx, instanceID, processCode, source)
}

// Applied 判断当前快照是否已成功应用到业务表。
func (s *Service) Applied(row *store.ApprovalCache) bool {
	if row == nil || row.AppliedAt == nil || row.FetchedAt == nil {
		return false
	}
	if strings.TrimSpace(row.ApplyError) != "" {
		return false
	}
	return !row.AppliedAt.Before(*row.FetchedAt)
}

// IsTerminalStatus 判断审批状态是否为终态。
func IsTerminalStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case store.ApprovalStatusCompleted, store.ApprovalStatusTerminated:
		return true
	default:
		return false
	}
}

func parseDeptID(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func formValuesToStore(values []dingtalk.FormValue) []store.ApprovalFormValue {
	out := make([]store.ApprovalFormValue, 0, len(values))
	for _, v := range values {
		out = append(out, store.ApprovalFormValue{
			ID: v.ID, Name: v.Name, Value: v.Value, ExtValue: v.ExtValue,
		})
	}
	return out
}

// StartProjectPlan 以缓存中的合同快照校验项目并盖章发起 04 项目策划审批。
func (s *Service) StartProjectPlan(ctx context.Context, in planapproval.StartInput) (string, error) {
	if !s.Enabled() {
		return "", ErrDisabled
	}
	if in.User == nil || in.Project == nil || in.Owner == nil {
		return "", fmt.Errorf("审批参数不完整")
	}
	contractID := strings.TrimSpace(in.ContractInstanceID)
	if contractID == "" {
		contractID = strings.TrimSpace(in.Project.ContractInstanceID)
	}
	if contractID == "" {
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
	deptID := in.DeptID
	if deptID == 0 {
		deptID = parseDeptID(in.User.DeptID)
	}
	if deptID == 0 {
		return "", fmt.Errorf("无法确定发起人的部门，无法发起审批")
	}

	contract, err := s.GetOrRefresh(ctx, contractID, s.cfg.ContractProcessCode, store.ApprovalFetchOnDemand)
	if err != nil {
		return "", fmt.Errorf("读取合同签订单失败: %w", err)
	}
	if contract == nil || strings.TrimSpace(contract.FormValue("项目代号")) == "" {
		return "", fmt.Errorf("所选合同签订单还没有填写项目代号，请先补合同单")
	}

	values := []dingtalk.FormValue{
		{ID: "TextField_QSQO7H1M8VORC", Name: "项目名称", Value: in.Project.Name},
		{ID: "FormRelateField_PRJCODE01", Name: "项目代号", Value: contractID},
		{ID: "DDSelectField_00PFDBI1H2K6V", Name: "项目来源", Value: source},
		{ID: "TextField_38IYET7WMQ247", Name: "客户单位", Value: in.Project.Customer},
		{ID: "InnerContactField_DVTNEYU0B6SYC", Name: "项目经理", Value: `["` + in.Owner.DingTalkUserID + `"]`},
	}
	instanceID, err := s.approval.StartProcess(ctx, dingtalk.StartInput{
		ProcessCode:  in.ProcessCode,
		OriginatorID: in.User.DingTalkUserID,
		DeptID:       deptID,
		AgentID:      in.AgentID,
		FormValues:   values,
	})
	if err != nil {
		return "", fmt.Errorf("发起项目策划审批失败：%w", err)
	}
	if _, cacheErr := s.RecordStarted(ctx, store.ApprovalSaveInput{
		InstanceID:       instanceID,
		ProcessCode:      in.ProcessCode,
		BizType:          store.ApprovalBizProjectPlan,
		Title:            in.Project.Name,
		Status:           store.ApprovalStatusRunning,
		OriginatorUserID: in.User.DingTalkUserID,
		OriginatorDeptID: strconv.FormatInt(deptID, 10),
		FormValues:       formValuesToStore(values),
	}); cacheErr != nil {
		s.log.Warn("记录项目策划审批缓存占位失败", "instance", instanceID, "error", cacheErr)
	}
	return instanceID, nil
}

// StartProcurement 组装并发起采购审批，同时写入缓存占位。
func (s *Service) StartProcurement(ctx context.Context, in procurement.Input) (string, error) {
	if !s.Enabled() {
		return "", ErrDisabled
	}
	values, err := procurement.BuildFormValues(in)
	if err != nil {
		return "", err
	}
	processCode := strings.TrimSpace(in.ProcessCode)
	if processCode == "" {
		processCode = s.cfg.ProcurementProcessCode
	}
	instanceID, err := s.approval.StartProcess(ctx, dingtalk.StartInput{
		ProcessCode:  processCode,
		OriginatorID: in.Manager.DingTalkUserID,
		DeptID:       in.DeptID,
		AgentID:      in.AgentID,
		FormValues:   values,
	})
	if err != nil {
		return "", fmt.Errorf("发起采购审批失败：%w", err)
	}
	title := "采购审批"
	if in.Project != nil {
		title = in.Project.Name + " 采购审批"
	}
	if _, cacheErr := s.RecordStarted(ctx, store.ApprovalSaveInput{
		InstanceID:       instanceID,
		ProcessCode:      processCode,
		BizType:          store.ApprovalBizProcurement,
		Title:            title,
		Status:           store.ApprovalStatusRunning,
		OriginatorUserID: in.Manager.DingTalkUserID,
		OriginatorDeptID: strconv.FormatInt(in.DeptID, 10),
		FormValues:       formValuesToStore(values),
	}); cacheErr != nil {
		s.log.Warn("记录采购审批缓存占位失败", "instance", instanceID, "error", cacheErr)
	}
	return instanceID, nil
}

// StartChange 组装并发起 05 项目变更审批，同时写入缓存占位。
func (s *Service) StartChange(ctx context.Context, in ChangeStartInput) (string, error) {
	if !s.Enabled() {
		return "", ErrDisabled
	}
	if in.Project == nil || in.User == nil {
		return "", fmt.Errorf("审批参数不完整")
	}
	if strings.TrimSpace(in.User.DingTalkUserID) == "" {
		return "", fmt.Errorf("发起人缺少钉钉账号，无法发起审批")
	}
	deptID := in.DeptID
	if deptID == 0 {
		deptID = parseDeptID(in.User.DeptID)
	}
	if deptID == 0 {
		return "", fmt.Errorf("无法确定发起人的部门")
	}
	values := []dingtalk.FormValue{
		{ID: "FormRelateField_6VDER1RE3FOQ0", Name: "项目代号", Value: in.Project.ContractInstanceID},
		{ID: "DDSelectField_6G5BUG02CE74F", Name: "变更来源", Value: in.Source},
		{ID: "DDSelectField_XOJ388ETW1SEV", Name: "变更类型", Value: in.Type},
		{ID: "TextareaField_AJISTB8KKYFZ7", Name: "变更内容", Value: strings.TrimSpace(in.Content)},
		{ID: "TextareaField_UJZA98O3ZRPAH", Name: "变更原因", Value: strings.TrimSpace(in.Reason)},
		{ID: "TextareaField_KEC6SDHD6S8QY", Name: "影响范围", Value: strings.TrimSpace(in.Impact)},
	}
	if in.BudgetBefore != nil {
		values = append(values, dingtalk.FormValue{ID: "MoneyField_WDWF5PG1974P4", Name: "项目实施预算（万元）", Value: fmt.Sprintf("%g", *in.BudgetBefore)})
	}
	if in.BudgetAfter != nil {
		values = append(values, dingtalk.FormValue{ID: "MoneyField_22K5P6SPAO9GM", Name: "变更后项目实施预算（万元）", Value: fmt.Sprintf("%g", *in.BudgetAfter)})
	}
	if in.PlanDueAfter != "" {
		values = append(values, dingtalk.FormValue{ID: "DDDateField_P9Y9XZNU34SUI", Name: "变更后计划交付日期", Value: in.PlanDueAfter})
	}
	if in.MaterialPath != "" {
		values = append(values, dingtalk.FormValue{ID: "TextField_6UOOT0UDNLFSE", Name: "变更材料存放位置（服务器路径）", Value: strings.TrimSpace(in.MaterialPath)})
	}
	instanceID, err := s.approval.StartProcess(ctx, dingtalk.StartInput{
		ProcessCode:  s.cfg.ChangeProcessCode,
		OriginatorID: in.User.DingTalkUserID,
		DeptID:       deptID,
		AgentID:      s.cfg.ApprovalAgentID,
		FormValues:   values,
	})
	if err != nil {
		return "", err
	}
	if _, cacheErr := s.RecordStarted(ctx, store.ApprovalSaveInput{
		InstanceID:       instanceID,
		ProcessCode:      s.cfg.ChangeProcessCode,
		BizType:          store.ApprovalBizChange,
		Title:            in.Project.Name + " 变更审批",
		Status:           store.ApprovalStatusRunning,
		OriginatorUserID: in.User.DingTalkUserID,
		OriginatorDeptID: strconv.FormatInt(deptID, 10),
		FormValues:       formValuesToStore(values),
	}); cacheErr != nil {
		s.log.Warn("记录变更审批缓存占位失败", "instance", instanceID, "error", cacheErr)
	}
	return instanceID, nil
}

// TerminateApproval 撤销审批；成功后顺手把本地缓存事件标记为已撤销。
func (s *Service) TerminateApproval(ctx context.Context, instanceID, remark string) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return fmt.Errorf("缺少审批实例 ID")
	}
	if err := s.approval.TerminateProcess(ctx, instanceID, remark); err != nil {
		return err
	}
	row, err := s.st.GetApprovalCache(ctx, instanceID)
	if err == nil && row != nil {
		_, _ = s.st.RecordApprovalEvent(ctx, store.ApprovalEventInput{
			InstanceID:  instanceID,
			ProcessCode: row.ProcessCode,
			BizType:     row.BizType,
			EventID:     "local-terminate-" + store.NewID(),
			EventType:   "local_terminate",
			EventAt:     time.Now(),
			Status:      store.ApprovalStatusTerminated,
		})
	}
	return nil
}

// AddApprovalComment 向钉钉审批实例回写评论。
func (s *Service) AddApprovalComment(ctx context.Context, instanceID, userID, text string) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	return s.approval.AddComment(ctx, instanceID, userID, text)
}

// CatchUp 在 Stream 连接建立/重连时补账；由连接事件触发，不做定时轮询。
func (s *Service) CatchUp(ctx context.Context) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	s.catchUpMu.Lock()
	defer s.catchUpMu.Unlock()

	now := time.Now()
	stateRow, err := s.st.GetApprovalSyncState(ctx, approvalCatchUpStateKey)
	if err != nil {
		return err
	}
	var state approvalCatchUpState
	cursor := time.Time{}
	if stateRow != nil && len(stateRow.Value) > 0 {
		_ = json.Unmarshal(stateRow.Value, &state)
		if strings.TrimSpace(state.Cursor) != "" {
			cursor, _ = time.Parse(time.RFC3339, strings.TrimSpace(state.Cursor))
		}
	}
	firstRun := cursor.IsZero()

	runStart := time.Now()
	processed := map[string]bool{}
	s.catchUpLocalRefs(ctx, processed)

	if firstRun {
		if _, err := s.EnsureContractCatalog(ctx); err != nil {
			return err
		}
	}

	start := now.Add(-initialCatchUpWindow)
	if !cursor.IsZero() {
		start = cursor.Add(-catchUpOverlap)
	}
	if start.After(now) {
		start = now.Add(-catchUpOverlap)
	}
	if err := s.catchUpWindow(ctx, start, now, processed, runStart); err != nil {
		return err
	}
	return s.st.SetApprovalSyncState(ctx, approvalCatchUpStateKey, approvalCatchUpState{
		Cursor:         now.UTC().Format(time.RFC3339),
		LastFinishedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Service) catchUpLocalRefs(ctx context.Context, processed map[string]bool) {
	refs, err := s.st.ListApprovalRefs(ctx)
	if err != nil {
		s.log.Warn("读取本地审批实例引用失败", "error", err)
		return
	}
	for _, ref := range refs {
		instanceID := strings.TrimSpace(ref.InstanceID)
		if instanceID == "" || processed[instanceID] {
			continue
		}
		processCode := s.ProcessCodeForBizType(ref.BizType)
		if processCode == "" {
			continue
		}
		row, err := s.st.GetApprovalCache(ctx, instanceID)
		if err != nil {
			s.log.Warn("读取审批缓存失败", "instance", instanceID, "error", err)
			continue
		}
		if row != nil && IsTerminalStatus(row.Status) && row.DetailsFetchedAt != nil {
			if s.Applied(row) {
				processed[instanceID] = true
				continue
			}
			if err := s.Apply(ctx, row, false); err != nil {
				s.log.Warn("补账应用审批缓存失败", "instance", instanceID, "error", err)
				continue
			}
			processed[instanceID] = true
			continue
		}
		refreshed, err := s.Refresh(ctx, instanceID, processCode, store.ApprovalFetchCatchUp)
		if err != nil {
			s.log.Warn("补账刷新审批失败", "instance", instanceID, "error", err)
			continue
		}
		if err := s.Apply(ctx, refreshed, false); err != nil {
			s.log.Warn("补账应用审批缓存失败", "instance", instanceID, "error", err)
			continue
		}
		processed[instanceID] = true
	}
}

func (s *Service) catchUpWindow(
	ctx context.Context, start, end time.Time, processed map[string]bool, runStart time.Time,
) error {
	codes := make([]string, 0, 4)
	seenCode := map[string]bool{}
	for _, code := range []string{
		s.cfg.ContractProcessCode, s.cfg.ApprovalProcessCode,
		s.cfg.ProcurementProcessCode, s.cfg.ChangeProcessCode,
	} {
		code = strings.TrimSpace(code)
		if code != "" && !seenCode[code] {
			seenCode[code] = true
			codes = append(codes, code)
		}
	}
	for _, window := range splitCatchUpWindows(start, end) {
		for _, processCode := range codes {
			ids, err := s.approval.ListInstanceIDs(ctx, processCode, window.start, window.end)
			if err != nil {
				return fmt.Errorf("枚举流程 %s 审批实例失败: %w", processCode, err)
			}
			for _, id := range ids {
				instanceID := strings.TrimSpace(id)
				if instanceID == "" || processed[instanceID] {
					continue
				}
				row, err := s.st.GetApprovalCache(ctx, instanceID)
				if err != nil {
					return err
				}
				if row != nil && IsTerminalStatus(row.Status) && row.DetailsFetchedAt != nil {
					processed[instanceID] = true
					if s.Applied(row) {
						continue
					}
					if err := s.Apply(ctx, row, false); err != nil {
						return fmt.Errorf("补账应用审批 %s 失败: %w", instanceID, err)
					}
					continue
				}
				if row != nil && fetchedAfter(row, runStart) {
					processed[instanceID] = true
					if err := s.Apply(ctx, row, false); err != nil {
						return fmt.Errorf("补账应用审批 %s 失败: %w", instanceID, err)
					}
					continue
				}
				refreshed, err := s.Refresh(ctx, instanceID, processCode, store.ApprovalFetchCatchUp)
				if err != nil {
					return fmt.Errorf("补账刷新审批 %s 失败: %w", instanceID, err)
				}
				if err := s.Apply(ctx, refreshed, false); err != nil {
					return fmt.Errorf("补账应用审批 %s 失败: %w", instanceID, err)
				}
				processed[instanceID] = true
			}
		}
	}
	return nil
}

func fetchedAfter(row *store.ApprovalCache, since time.Time) bool {
	if row == nil || row.DetailsFetchedAt == nil || row.FetchedAt == nil {
		return false
	}
	return !row.FetchedAt.Before(since)
}

func splitCatchUpWindows(start, end time.Time) []timeWindow {
	if !end.After(start) {
		return nil
	}
	out := make([]timeWindow, 0, 1)
	for start.Before(end) {
		next := start.Add(maxCatchUpWindow)
		if next.After(end) {
			next = end
		}
		out = append(out, timeWindow{start: start, end: next})
		start = next
	}
	return out
}

// EnsureContractCatalog 首次使用时回填近 119 天合同审批快照，之后只读本地缓存。
func (s *Service) EnsureContractCatalog(ctx context.Context) ([]store.ApprovalCache, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	state, err := s.st.GetApprovalSyncState(ctx, contractCatalogStateKey)
	if err != nil {
		return nil, err
	}
	if state == nil {
		if err := s.bootstrapContractCatalog(ctx); err != nil {
			return nil, err
		}
		if err := s.st.SetApprovalSyncState(ctx, contractCatalogStateKey, map[string]any{
			"synced_at": time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			return nil, err
		}
	}
	since := time.Now().AddDate(0, 0, -119)
	return s.st.ListContractApprovals(ctx, store.ApprovalContractFilter{
		ProcessCode: s.cfg.ContractProcessCode,
		Since:       &since,
	})
}

func (s *Service) bootstrapContractCatalog(ctx context.Context) error {
	now := time.Now()
	ids, err := s.approval.ListInstanceIDs(ctx, s.cfg.ContractProcessCode, now.AddDate(0, 0, -119), now)
	if err != nil {
		return err
	}
	for _, id := range ids {
		row, err := s.st.GetApprovalCache(ctx, id)
		if err != nil {
			return err
		}
		if row != nil && row.DetailsFetchedAt != nil {
			continue
		}
		if _, err := s.Refresh(ctx, id, s.cfg.ContractProcessCode, store.ApprovalFetchBackfill); err != nil {
			s.log.Warn("回填合同审批快照失败", "instance", id, "error", err)
			return fmt.Errorf("回填合同审批 %s 失败: %w", id, err)
		}
	}
	return nil
}

// Apply 把缓存快照应用到对应业务表（合同项目、任务审批状态、变更状态）。
func (s *Service) Apply(ctx context.Context, row *store.ApprovalCache, force bool) error {
	if row == nil {
		return nil
	}
	var err error
	switch row.BizType {
	case store.ApprovalBizContract:
		err = s.applyContract(ctx, row)
	case store.ApprovalBizProjectPlan, store.ApprovalBizProcurement:
		err = s.applyTask(ctx, row, force)
	case store.ApprovalBizChange:
		err = s.applyChange(ctx, row)
	default:
		return nil
	}
	return s.finishApply(ctx, row, err)
}

// ApplyContractAssigned 处理合同审批「项目经理指派」节点事件。
func (s *Service) ApplyContractAssigned(ctx context.Context, row *store.ApprovalCache, nodeName string) error {
	if row == nil {
		return nil
	}
	inst := ToProcessInstance(row)
	err := contractsync.ApplyAssignedInstance(ctx, s.st, s.log, inst, nodeName)
	return s.finishApply(ctx, row, err)
}

func (s *Service) finishApply(ctx context.Context, row *store.ApprovalCache, applyErr error) error {
	if row == nil {
		return nil
	}
	instanceID := row.InstanceID
	if applyErr != nil {
		delay := applyRetryDelay(row.ApplyRetryCount)
		markCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.st.MarkApprovalApplyError(markCtx, instanceID, applyErr.Error(), delay); err != nil {
			s.log.Warn("记录审批应用失败状态失败", "instance", instanceID, "error", err)
		}
		s.scheduleApplyRetry(instanceID, delay)
		return applyErr
	}
	if err := s.st.MarkApprovalApplied(ctx, instanceID); err != nil {
		return err
	}
	s.cancelApplyRetry(instanceID)
	return nil
}

// scheduleApplyRetry 在业务应用失败后安排一次延迟重试（一次性 timer，不做定时轮询）。
func (s *Service) scheduleApplyRetry(instanceID string, delay time.Duration) {
	if delay <= 0 {
		delay = applyRetryBaseDelay
	}
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if s.retryTimers == nil {
		s.retryTimers = make(map[string]*time.Timer)
	}
	if existing := s.retryTimers[instanceID]; existing != nil {
		existing.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		s.retryMu.Lock()
		if s.retryTimers[instanceID] == timer {
			delete(s.retryTimers, instanceID)
		}
		s.retryMu.Unlock()
		s.retryApply(instanceID)
	})
	s.retryTimers[instanceID] = timer
}

func (s *Service) cancelApplyRetry(instanceID string) {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if timer := s.retryTimers[instanceID]; timer != nil {
		timer.Stop()
		delete(s.retryTimers, instanceID)
	}
}

func (s *Service) retryApply(instanceID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	row, err := s.st.GetApprovalCache(ctx, instanceID)
	if err != nil {
		s.log.Warn("读取待重试审批缓存失败", "instance", instanceID, "error", err)
		return
	}
	if row == nil || s.Applied(row) {
		return
	}
	if err := s.Apply(ctx, row, false); err != nil {
		s.log.Warn("审批缓存延迟重试应用失败", "instance", instanceID, "error", err)
	}
}

func (s *Service) applyContract(ctx context.Context, row *store.ApprovalCache) error {
	inst := ToProcessInstance(row)
	switch strings.ToUpper(strings.TrimSpace(row.Status)) {
	case store.ApprovalStatusCompleted, store.ApprovalStatusTerminated:
		return contractsync.ApplyInstance(ctx, s.st, s.log, inst)
	case store.ApprovalStatusRunning:
		return contractsync.StartInstance(ctx, s.st, s.log, inst)
	default:
		return nil
	}
}

func (s *Service) applyTask(ctx context.Context, row *store.ApprovalCache, force bool) error {
	task, err := s.st.TaskByApprovalInstance(ctx, row.InstanceID)
	if err != nil {
		return err
	}
	if task == nil {
		return nil
	}
	inst := ToProcessInstance(row)
	_, err = approvalsync.ApplyTask(ctx, s.st, s.log, task, inst, force)
	return err
}

func (s *Service) applyChange(ctx context.Context, row *store.ApprovalCache) error {
	c, err := s.st.ChangeByInstance(ctx, row.InstanceID)
	if err != nil {
		return err
	}
	if c == nil {
		return nil
	}
	inst := ToProcessInstance(row)
	status := changeDisplayStatus(inst.Status, inst.Result)
	if status == "" || status == c.ApprovalStatus {
		return nil
	}
	if err := s.st.SetChangeApproval(ctx, c.ID, status, status, inst.BusinessID); err != nil {
		return err
	}
	if status == "已通过" {
		if err := s.st.ApplyChangeToProject(ctx, c.ID); err != nil {
			return err
		}
		_ = s.st.AddAudit(ctx, "", "system", "change.apply", "change", c.ID, map[string]any{
			"project": c.ProjectID, "before": c.BeforeValue, "after": c.AfterValue,
		})
		s.log.Info("变更已通过并写回项目", "change", c.ID, "project", c.ProjectID)
	}
	return nil
}

func changeDisplayStatus(status, result string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "RUNNING":
		return "审批中"
	case "COMPLETED":
		if strings.EqualFold(result, "refuse") {
			return "已否决"
		}
		return "已通过"
	case "TERMINATED":
		return "已撤销"
	default:
		return strings.TrimSpace(status)
	}
}

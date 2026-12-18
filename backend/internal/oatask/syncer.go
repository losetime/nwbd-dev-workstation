// Package oatask 负责总体任务镜像 outbox 的发送、重试与 409 排查。
package oatask

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

const (
	defaultInterval   = 2 * time.Second
	defaultLease      = time.Minute
	defaultBaseDelay  = 5 * time.Second
	defaultMaxBackoff = 10 * time.Minute
	batchLimit        = 20
	createNote        = "由研发部工作台创建登记"
)

// Syncer 处理 oa_outbox 队列。
type Syncer struct {
	Store      *store.Store
	Client     *oa.Client
	Log        *slog.Logger
	Interval   time.Duration
	Lease      time.Duration
	BaseDelay  time.Duration
	MaxBackoff time.Duration
	// Now 可在测试中注入。
	Now func() time.Time
}

func (s *Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Syncer) interval() time.Duration {
	if s.Interval > 0 {
		return s.Interval
	}
	return defaultInterval
}

func (s *Syncer) lease() time.Duration {
	if s.Lease > 0 {
		return s.Lease
	}
	return defaultLease
}

func (s *Syncer) backoff(attempts int) time.Duration {
	base := s.BaseDelay
	if base <= 0 {
		base = defaultBaseDelay
	}
	maxBackoff := s.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = defaultMaxBackoff
	}
	shift := attempts
	if shift < 0 {
		shift = 0
	}
	if shift > 20 {
		shift = 20
	}
	delay := base * time.Duration(math.Pow(2, float64(shift)))
	if delay > maxBackoff || delay <= 0 {
		delay = maxBackoff
	}
	return delay
}

// Run 周期处理发件箱直到 ctx 结束。
func (s *Syncer) Run(ctx context.Context) {
	if s.Client == nil || s.Store == nil {
		return
	}
	interval := s.interval()
	s.log().Info("总体任务同步发件箱已启动", "interval", interval)
	for {
		if ctx.Err() != nil {
			return
		}
		if n, err := s.ProcessOnce(ctx); err != nil && ctx.Err() == nil {
			s.log().Error("处理总体任务发件箱失败", "error", err)
		} else if n > 0 {
			s.log().Info("已处理总体任务发件箱", "count", n)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Syncer) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// ProcessOnce 认领并处理一批到期的发件箱记录。
func (s *Syncer) ProcessOnce(ctx context.Context) (int, error) {
	if s.Store == nil || s.Client == nil {
		return 0, nil
	}
	rows, err := s.Store.ClaimOAOutboxBatch(ctx, batchLimit, s.lease())
	if err != nil {
		return 0, err
	}
	processed := 0
	for _, row := range rows {
		if err := s.processRow(ctx, row); err != nil {
			s.log().Warn("处理总体任务发件箱记录失败", "task_id", row.TaskID,
				"request_id", row.RequestID, "kind", row.Kind, "error", err)
		}
		processed++
	}
	return processed, nil
}

func (s *Syncer) processRow(ctx context.Context, row store.OAOutboxRow) error {
	mirror, err := s.Store.GetOATaskMirror(ctx, row.TaskID)
	if err != nil {
		return err
	}
	if mirror == nil {
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "缺少任务镜像，无法同步")
		return nil
	}
	switch row.Kind {
	case store.OAOutboxKindCreate:
		return s.processCreate(ctx, row, mirror)
	case store.OAOutboxKindReportProgress, store.OAOutboxKindReportStatus:
		return s.processReport(ctx, row, mirror)
	default:
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "未知的发件箱类型："+row.Kind)
		return nil
	}
}

func (s *Syncer) processCreate(ctx context.Context, row store.OAOutboxRow, mirror *store.OATaskMirror) error {
	if mirror.SyncState == store.OAMirrorFailed || mirror.SyncState == store.OAMirrorSkipped {
		reason := strings.TrimSpace(mirror.LastError)
		if reason == "" {
			reason = "任务登记已跳过或失败"
		}
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, reason)
		_ = s.Store.FailPendingOAReports(ctx, row.TaskID, "任务未登记成功："+reason)
		return nil
	}
	if strings.TrimSpace(mirror.OACode) != "" && mirror.SyncState == store.OAMirrorSynced {
		return s.Store.MarkOAOutboxDone(ctx, row.ID)
	}

	data, err := s.Store.LoadOATaskForSync(ctx, row.TaskID)
	if err != nil {
		return err
	}
	if data == nil {
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "任务不存在")
		_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, store.OAMirrorFailed, row.RequestID, "任务不存在")
		return nil
	}

	input, skipReason, deferReason := buildCreateInput(data, row.RequestID)
	if skipReason != "" {
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, skipReason)
		_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, store.OAMirrorSkipped, row.RequestID, skipReason)
		_ = s.Store.FailPendingOAReports(ctx, row.TaskID, "任务未登记成功："+skipReason)
		s.log().Info("任务跳过总体登记", "task_id", row.TaskID, "reason", skipReason)
		return nil
	}
	if deferReason != "" {
		next := s.now().Add(s.backoff(row.Attempts))
		_ = s.Store.MarkOAOutboxRetry(ctx, row.ID, deferReason, next)
		_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, store.OAMirrorPending, row.RequestID, deferReason)
		s.log().Info("任务登记延后重试", "task_id", row.TaskID, "reason", deferReason,
			"next_retry_at", next.Format(time.RFC3339))
		return nil
	}

	vo, err := s.Client.TasksCreate(ctx, input)
	if err != nil {
		return s.handleCreateError(ctx, row, err)
	}
	code := ""
	if vo != nil {
		code = strings.TrimSpace(vo.Code)
	}
	if code == "" {
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "总体响应缺少任务编号 code")
		_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, store.OAMirrorFailed, row.RequestID, "总体响应缺少任务编号 code")
		_ = s.Store.FailPendingOAReports(ctx, row.TaskID, "任务未登记成功：总体响应缺少任务编号")
		return nil
	}
	if err := s.Store.MarkOATaskMirrorSynced(ctx, row.TaskID, code, row.RequestID); err != nil {
		return err
	}
	if err := s.Store.MarkOAOutboxDone(ctx, row.ID); err != nil {
		return err
	}
	s.log().Info("总体任务登记成功", "task_id", row.TaskID, "oa_code", code, "request_id", row.RequestID)
	return nil
}

func (s *Syncer) handleCreateError(ctx context.Context, row store.OAOutboxRow, callErr error) error {
	errText := callErr.Error()
	apiErr, ok := oa.AsAPIError(callErr)
	if ok && apiErr.IsRetryable() {
		next := s.now().Add(s.backoff(row.Attempts))
		if err := s.Store.MarkOAOutboxRetry(ctx, row.ID, errText, next); err != nil {
			return err
		}
		_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, store.OAMirrorPending, row.RequestID, errText)
		s.log().Warn("总体任务登记失败，稍后重试", "task_id", row.TaskID, "request_id", row.RequestID,
			"attempts", row.Attempts+1, "next_retry_at", next.Format(time.RFC3339), "error", errText)
		return nil
	}
	if err := s.Store.MarkOAOutboxFailed(ctx, row.ID, errText); err != nil {
		return err
	}
	_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, store.OAMirrorFailed, row.RequestID, errText)
	_ = s.Store.FailPendingOAReports(ctx, row.TaskID, "任务未登记成功："+errText)
	s.log().Warn("总体任务登记失败，不再重试", "task_id", row.TaskID, "request_id", row.RequestID, "error", errText)
	return nil
}

func (s *Syncer) processReport(ctx context.Context, row store.OAOutboxRow, mirror *store.OATaskMirror) error {
	if strings.TrimSpace(mirror.OACode) == "" {
		if mirror.SyncState == store.OAMirrorFailed || mirror.SyncState == store.OAMirrorSkipped {
			reason := strings.TrimSpace(mirror.LastError)
			if reason == "" {
				reason = "任务未登记成功"
			}
			_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "任务未登记成功，无法回传："+reason)
			return nil
		}
		next := s.now().Add(s.backoff(row.Attempts))
		_ = s.Store.MarkOAOutboxRetry(ctx, row.ID, "等待任务登记完成（尚无总体任务编号）", next)
		s.log().Info("等待总体任务登记完成后再回传", "task_id", row.TaskID, "request_id", row.RequestID,
			"next_retry_at", next.Format(time.RFC3339))
		return nil
	}

	var payload store.OAReportPayload
	if len(row.Payload) > 0 {
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "回传 payload 解析失败："+err.Error())
			return nil
		}
	}
	if payload.Event == "" {
		if row.Kind == store.OAOutboxKindReportProgress {
			payload.Event = "PROGRESS"
		} else {
			payload.Event = "STATUS"
		}
	}
	if payload.Event == "PROGRESS" && payload.Progress == nil {
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "PROGRESS 回传缺少 progress")
		return nil
	}
	if payload.Event == "STATUS" && strings.TrimSpace(payload.Status) == "" {
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, "STATUS 回传缺少 status")
		return nil
	}
	input := oa.TaskReportInput{
		Code:      strings.TrimSpace(mirror.OACode),
		Event:     payload.Event,
		Progress:  payload.Progress,
		Status:    payload.Status,
		Note:      oa.TruncateRunes(payload.Note, 512),
		RequestID: row.RequestID,
	}
	vo, err := s.Client.TasksReport(ctx, input)
	if err != nil {
		return s.handleReportError(ctx, row, mirror, payload, err)
	}
	_ = vo
	if err := s.Store.MarkOAOutboxDone(ctx, row.ID); err != nil {
		return err
	}
	_ = s.Store.MarkOATaskMirrorReportDone(ctx, row.TaskID, row.RequestID, payload.Event, payload.Status, payload.Progress)
	s.log().Info("总体任务回传成功", "task_id", row.TaskID, "oa_code", input.Code,
		"event", payload.Event, "status", payload.Status, "request_id", row.RequestID)
	return nil
}

func (s *Syncer) handleReportError(ctx context.Context, row store.OAOutboxRow, mirror *store.OATaskMirror,
	payload store.OAReportPayload, callErr error) error {
	errText := callErr.Error()
	apiErr, ok := oa.AsAPIError(callErr)
	if ok && apiErr.IsRetryable() {
		next := s.now().Add(s.backoff(row.Attempts))
		if err := s.Store.MarkOAOutboxRetry(ctx, row.ID, errText, next); err != nil {
			return err
		}
		_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, "", row.RequestID, errText)
		s.log().Warn("总体任务回传失败，稍后重试", "task_id", row.TaskID, "request_id", row.RequestID,
			"attempts", row.Attempts+1, "next_retry_at", next.Format(time.RFC3339), "error", errText)
		return nil
	}
	if ok && apiErr.EffectiveStatus() == 409 {
		diagnostic := "409 冲突：" + strings.TrimSpace(apiErr.Message)
		lastStatus := ""
		var lastProgress *int
		if logs, lerr := s.Client.TasksLogs(ctx, mirror.OACode); lerr == nil && len(logs) > 0 {
			latest := logs[0]
			if latest.ToStatus != nil {
				lastStatus = strings.TrimSpace(*latest.ToStatus)
			}
			lastProgress = latest.Progress
			summary := fmt.Sprintf("%s>%s", latest.Event, strings.TrimSpace(latest.EventLabel))
			if latest.ToStatus != nil && strings.TrimSpace(*latest.ToStatus) != "" {
				summary += "，当前状态 " + strings.TrimSpace(*latest.ToStatus)
			}
			if latest.Note != nil && strings.TrimSpace(*latest.Note) != "" {
				summary += "，备注：" + strings.TrimSpace(*latest.Note)
			}
			diagnostic += "；总体最新日志：" + summary
		} else if lerr != nil {
			diagnostic += "；查询任务日志失败：" + lerr.Error()
		}
		_ = s.Store.MarkOAOutboxFailed(ctx, row.ID, diagnostic)
		_ = s.Store.SetOATaskMirrorAfterConflict(ctx, row.TaskID, row.RequestID, lastStatus, lastProgress, diagnostic)
		s.log().Warn("总体任务回传 409，已停止自动重试", "task_id", row.TaskID, "oa_code", mirror.OACode,
			"request_id", row.RequestID, "error", diagnostic)
		return nil
	}
	if err := s.Store.MarkOAOutboxFailed(ctx, row.ID, errText); err != nil {
		return err
	}
	_ = s.Store.MarkOATaskMirrorState(ctx, row.TaskID, "", row.RequestID, errText)
	s.log().Warn("总体任务回传失败，不再重试", "task_id", row.TaskID, "request_id", row.RequestID, "error", errText)
	return nil
}

// buildCreateInput 按最终口径把任务/项目/参与人映射为 tasks/create 请求。
func buildCreateInput(data *store.OATaskSyncData, requestID string) (oa.TaskCreateInput, string, string) {
	if data == nil {
		return oa.TaskCreateInput{}, "任务不存在", ""
	}
	if !store.IsOATaskTypeEligible(data.TaskTypeCode) {
		return oa.TaskCreateInput{}, fmt.Sprintf("跳过登记：任务类型 %s 不在 TT01–TT34 登记范围", data.TaskTypeCode), ""
	}
	nonDept := make([]string, 0, 2)
	nonActive := make([]string, 0, 2)
	missingStaff := make([]string, 0, 2)
	for _, p := range data.Participants {
		if !store.IsOADept(p.Dept) {
			dept := strings.TrimSpace(p.Dept)
			if dept == "" {
				dept = "未知部门"
			}
			nonDept = append(nonDept, p.Name+"("+dept+")")
			continue
		}
		if p.Status != "在职" {
			nonActive = append(nonActive, p.Name+"("+p.Status+")")
			continue
		}
		staffID := strings.TrimSpace(p.StaffID)
		if staffID == "" {
			missingStaff = append(missingStaff, p.Name)
			continue
		}
	}
	if len(nonDept) > 0 {
		return oa.TaskCreateInput{}, oa.TruncateRunes("跳过登记：存在非研发部参与人："+strings.Join(nonDept, "、"), 500), ""
	}
	if len(nonActive) > 0 {
		return oa.TaskCreateInput{}, oa.TruncateRunes("跳过登记：存在非在职参与人："+strings.Join(nonActive, "、"), 500), ""
	}
	if len(missingStaff) > 0 {
		return oa.TaskCreateInput{}, "", oa.TruncateRunes("参与人缺少 staffId，等待身份同步后重试："+strings.Join(missingStaff, "、"), 500)
	}

	initiator := ""
	if strings.TrimSpace(data.CreatedBy) != "" && store.IsOADept(data.CreatorDept) && strings.TrimSpace(data.CreatorStaffID) != "" {
		initiator = strings.TrimSpace(data.CreatorStaffID)
	} else {
		initiator = strings.TrimSpace(data.OwnerStaffID)
	}
	ownerStaffID := strings.TrimSpace(data.OwnerStaffID)
	if initiator == "" {
		return oa.TaskCreateInput{}, "", "缺少发起人 staffId"
	}
	if ownerStaffID == "" {
		return oa.TaskCreateInput{}, "", "缺少负责人 staffId"
	}

	memberSeen := map[string]bool{}
	memberSeen[initiator] = true
	memberSeen[ownerStaffID] = true
	members := make([]string, 0, len(data.Participants))
	for _, p := range data.Participants {
		staffID := strings.TrimSpace(p.StaffID)
		if staffID == "" || memberSeen[staffID] {
			continue
		}
		memberSeen[staffID] = true
		members = append(members, staffID)
	}

	title := data.TaskName
	if code := strings.TrimSpace(data.ProjectCode); code != "" {
		title = "[" + code + "] " + data.TaskName
	}
	title = oa.TruncateRunes(title, 256)

	descLines := make([]string, 0, 6)
	if name := strings.TrimSpace(data.ProjectName); name != "" || strings.TrimSpace(data.ProjectCode) != "" {
		line := "项目：" + strings.TrimSpace(data.ProjectName)
		if code := strings.TrimSpace(data.ProjectCode); code != "" {
			line += "（" + code + "）"
		}
		descLines = append(descLines, line)
	}
	if stage := strings.TrimSpace(data.Stage); stage != "" {
		descLines = append(descLines, "阶段："+stage)
	}
	if data.TaskType != "" || data.TaskTypeCode != "" {
		line := "任务类型：" + strings.TrimSpace(data.TaskType)
		if code := strings.TrimSpace(data.TaskTypeCode); code != "" {
			line += "（" + code + "）"
		}
		descLines = append(descLines, line)
	}
	if owner := strings.TrimSpace(data.OwnerName); owner != "" {
		descLines = append(descLines, "负责人："+owner)
	}
	if data.PlanDue != nil {
		descLines = append(descLines, "计划完成："+data.PlanDue.Format("2006-01-02"))
	}
	if desc := strings.TrimSpace(data.Description); desc != "" {
		descLines = append(descLines, "任务说明："+desc)
	}
	description := oa.TruncateRunes(strings.Join(descLines, "\n"), 2000)

	prio := "LOW"
	switch strings.TrimSpace(data.Priority) {
	case "P0":
		prio = "URGENT"
	case "P1":
		prio = "HIGH"
	case "P2":
		prio = "MID"
	}
	due := ""
	if data.PlanDue != nil {
		due = data.PlanDue.Format("2006-01-02")
	}
	progress := 10
	if data.SubtaskTotal > 0 {
		progress = int(math.Round(float64(data.SubtaskDone) * 100 / float64(data.SubtaskTotal)))
		if progress < 0 {
			progress = 0
		}
		if progress > 100 {
			progress = 100
		}
	}
	if strings.TrimSpace(requestID) == "" {
		requestID = store.OARequestIDCreate(data.TaskID)
	}
	input := oa.TaskCreateInput{
		StaffID:        initiator,
		Title:          title,
		Description:    description,
		OwnerStaffID:   ownerStaffID,
		MemberStaffIDs: members,
		Prio:           prio,
		Due:            due,
		Progress:       &progress,
		Note:           createNote,
		RequestID:      requestID,
	}
	return input, "", ""
}

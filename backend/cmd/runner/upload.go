package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/deposit"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

// uploadConfirmedArtifact 把负责人确认过的产出异步上传到 Nextcloud。
func uploadConfirmedArtifact(
	ctx context.Context, st *store.Store, log *slog.Logger, up *store.ArtifactUpload,
) {
	fail := func(message string) {
		_ = st.FailArtifactUpload(ctx, up.ArtifactID, message)
		_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出归档失败："+message, "", "system", "warn", up.Attempt)
		log.Warn("产出归档失败", "artifact", up.ArtifactID, "task", up.TaskID, "error", message)
	}

	content, err := st.GetArtifactContent(ctx, up.ArtifactID)
	if err != nil || len(content) == 0 {
		fail("读取本地产出失败")
		return
	}

	project, err := st.GetProject(ctx, up.ProjectID)
	if err != nil || project == nil {
		fail("项目不存在")
		return
	}
	// 平台自建项目没有合同目录，产出留在平台。
	if strings.TrimSpace(project.ContractInstanceID) == "" {
		if up.IsPlan {
			archiveName := strings.TrimSpace(up.ArchiveName)
			if archiveName == "" {
				archiveName = store.ArtifactUploadName(up.Name, time.Now())
			}
			if doc, perr := plandoc.ParseBytes(content); perr == nil {
				parsed, _ := json.Marshal(doc)
				_ = st.SaveProjectPlan(ctx, store.ProjectPlanInput{
					ProjectID: up.ProjectID, TaskID: up.TaskID, FileName: archiveName,
					ContentType: up.ContentType, SizeBytes: int64(len(content)),
					Content: content, Parsed: parsed, UploadedBy: up.OwnerID,
				})
				if err := applyPlan(ctx, st, up.ProjectID, doc); err != nil {
					log.Warn("按策划书回填项目失败", "task", up.TaskID, "error", err)
				}
				_ = st.DeleteArtifactBlob(ctx, up.ArtifactID)
			}
			_ = st.MarkArtifactPlatformConfirmed(ctx, up.ArtifactID)
			_ = st.SetTaskArchive(ctx, up.TaskID, "平台存储", "平台自建项目，未归档到文件管理")
			_ = st.CompleteTask(ctx, up.TaskID, "已完成", "项目策划书已保存到平台并回填项目", "系统")
			stage := ""
			if task, err := st.GetBoardTask(ctx, up.TaskID); err == nil && task != nil {
				stage = task.Stage
			}
			_ = st.AddTaskEvent(ctx, up.TaskID, "done", "项目策划书已保存到平台，任务完成", "", "system", "success", up.Attempt)
			emit(ctx, st, log, "system", "", "task.completed", "task", up.TaskID, up.ProjectID, map[string]any{
				"stage": stage, "task_type_code": up.TaskTypeCode,
				"summary": "项目策划书已保存到平台并回填项目", "plan": true,
			})
			return
		}
		_ = st.MarkArtifactPlatformConfirmed(ctx, up.ArtifactID)
		_ = st.SetTaskArchive(ctx, up.TaskID, "平台存储", "平台自建项目，未归档到文件管理")
		_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出已确认（平台存储）", "", "system", "success", up.Attempt)
		if pendingApproval, err := st.GetBoardTask(ctx, up.TaskID); err == nil && pendingApproval != nil &&
			strings.TrimSpace(pendingApproval.ApprovalInstanceID) != "" && pendingApproval.ApprovalStatus != "已通过" {
			_ = st.SetTaskArchive(ctx, up.TaskID, "待审批", "审批通过后完成任务")
			_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出已确认，等待审批通过后完成任务", "", "system", "info", up.Attempt)
			return
		}
		if settled, err := st.AttemptArtifactsSettled(ctx, up.TaskID, up.Attempt); err == nil && !settled {
			_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "还有产出待确认，全部确认后任务完成", "", "system", "info", up.Attempt)
			return
		}
		if err := st.CompleteTask(ctx, up.TaskID, "已完成", "产出已确认并保存在平台", "系统"); err != nil {
			log.Warn("任务自动完成失败", "task", up.TaskID, "error", err)
		} else {
			stage := ""
			if task, err := st.GetBoardTask(ctx, up.TaskID); err == nil && task != nil {
				stage = task.Stage
			}
			_ = st.AddTaskEvent(ctx, up.TaskID, "done", "产出已确认并保存在平台，任务完成", "", "system", "success", up.Attempt)
			emit(ctx, st, log, "system", "", "task.completed", "task", up.TaskID, up.ProjectID, map[string]any{
				"name": up.Name, "stage": stage, "task_type_code": up.TaskTypeCode,
				"summary": "产出已确认并保存在平台",
			})
		}
		emit(ctx, st, log, "system", "", "task.artifact_confirmed", "task", up.TaskID, up.ProjectID, map[string]any{
			"artifact_id": up.ArtifactID, "storage": "platform",
		})
		return
	}

	dep := deposit.Active()
	if dep == nil {
		fail("未配置 Nextcloud 服务账号")
		return
	}

	folder := strings.TrimSpace(up.ArchiveFolder)
	archiveName := strings.TrimSpace(up.ArchiveName)
	if archiveName == "" {
		archiveName = store.ArtifactUploadName(up.Name, time.Now())
	}
	filePath, err := dep.Put(ctx, project, folder, archiveName, content)
	if err != nil {
		fail("上传 Nextcloud 失败：" + err.Error())
		return
	}

	var planDoc *plandoc.Document
	if up.IsPlan {
		if doc, perr := plandoc.ParseBytes(content); perr == nil {
			planDoc = doc
			parsed, _ := json.Marshal(doc)
			if err := st.SavePublishedPlan(ctx, up.ProjectID, up.TaskID, archiveName,
				up.ContentType, int64(len(content)), parsed, filePath, up.OwnerID); err != nil {
				log.Warn("保存项目策划书台账失败", "task", up.TaskID, "error", err)
			}
		}
	}

	if err := st.CompleteArtifactUploadPath(ctx, up.ArtifactID, filePath, folder); err != nil {
		log.Warn("回写产出归档状态失败", "artifact", up.ArtifactID, "error", err)
	}
	_ = st.AddTaskEvent(ctx, up.TaskID, "artifact",
		fmt.Sprintf("产出已归档：%s → %s", archiveName, filePath), "", "system", "success", up.Attempt)
	_ = st.CreateArtifactUploadedTodo(ctx, up.OwnerID, up.ProjectID, up.TaskID,
		fmt.Sprintf("产出已上传：%s（%s）", archiveName, folder))
	emit(ctx, st, log, "system", "", "task.artifact_archived", "task", up.TaskID, up.ProjectID, map[string]any{
		"artifact_id": up.ArtifactID, "file_path": filePath, "name": archiveName, "folder": folder,
	})

	// 项目策划只有一份产出：负责人确认并归档成功后，任务才算完成。
	// 合同实施项目的项目策划还要等待 04 审批通过后才能完成。
	if up.IsPlan {
		task, _ := st.GetBoardTask(ctx, up.TaskID)
		contractProject := strings.TrimSpace(project.ContractInstanceID) != ""
		approvalPassed := task != nil && task.ApprovalStatus == "已通过"
		approvalStarted := task != nil && strings.TrimSpace(task.ApprovalInstanceID) != ""

		if contractProject && !approvalPassed {
			status := "待审批"
			msg := "项目策划书已归档，等待 04 项目策划审批通过后完成任务"
			if !approvalStarted {
				status = "待发起"
				msg = "项目策划书已归档，等待发起 04 项目策划审批后完成任务"
			}
			_ = st.SetTaskArchive(ctx, up.TaskID, status, msg)
			_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", msg, "", "system", "info", up.Attempt)
			log.Info("项目策划书已归档，等待审批后完成", "task", up.TaskID, "approval_status", func() string {
				if task == nil {
					return ""
				}
				return task.ApprovalStatus
			}())
			return
		}

		if planDoc != nil {
			if err := applyPlan(ctx, st, up.ProjectID, planDoc); err != nil {
				log.Warn("按策划书回填项目失败", "task", up.TaskID, "error", err)
			}
		}
		_ = st.SetTaskArchive(ctx, up.TaskID, "已归档", "")
		if err := st.CompleteTask(ctx, up.TaskID, "已完成", "项目策划书已归档到 Nextcloud 并回填阶段计划与预算", "系统"); err != nil {
			log.Warn("项目策划任务完成失败", "task", up.TaskID, "error", err)
		} else {
			stage := ""
			if task != nil {
				stage = task.Stage
			}
			_ = st.AddTaskEvent(ctx, up.TaskID, "done", "项目策划书已归档，任务完成", "", "system", "success", up.Attempt)
			emit(ctx, st, log, "system", "", "task.completed", "task", up.TaskID, up.ProjectID, map[string]any{
				"name": archiveName, "stage": stage, "task_type_code": up.TaskTypeCode,
				"summary": "项目策划书已归档到 Nextcloud 并回填阶段计划与预算", "plan": true,
			})
		}
	} else {
		if up.TaskTypeCode == store.TaskTypeProcurementListCode {
			if task, err := st.GetBoardTask(ctx, up.TaskID); err == nil && task != nil && strings.TrimSpace(task.ApprovalInstanceID) == "" {
				_ = st.SetTaskArchive(ctx, up.TaskID, "待审批", "采购清单已归档，等待发起采购审批")
				_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出已归档，等待发起采购审批", "", "system", "info", up.Attempt)
				emit(ctx, st, log, "system", "", "task.procurement_ready", "task", up.TaskID, up.ProjectID, map[string]any{
					"attempt": up.Attempt, "name": up.Name,
				})
				return
			}
		}
		if pendingApproval, err := st.GetBoardTask(ctx, up.TaskID); err == nil && pendingApproval != nil &&
			strings.TrimSpace(pendingApproval.ApprovalInstanceID) != "" && pendingApproval.ApprovalStatus != "已通过" {
			_ = st.SetTaskArchive(ctx, up.TaskID, "待审批", "审批通过后完成任务")
			_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出已归档，等待审批通过后完成任务", "", "system", "info", up.Attempt)
			return
		}
		if settled, err := st.AttemptArtifactsSettled(ctx, up.TaskID, up.Attempt); err == nil && !settled {
			_ = st.SetTaskArchive(ctx, up.TaskID, "待归档", "还有产出待确认")
			_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出已归档，还有产出待确认", "", "system", "info", up.Attempt)
			return
		}
		_ = st.SetTaskArchive(ctx, up.TaskID, "已归档", "")
		if err := st.CompleteTask(ctx, up.TaskID, "已完成", "产出已归档到 Nextcloud", "系统"); err != nil {
			log.Warn("任务自动完成失败", "task", up.TaskID, "error", err)
		} else {
			stage := ""
			taskTypeCode := up.TaskTypeCode
			if task, err := st.GetBoardTask(ctx, up.TaskID); err == nil && task != nil {
				stage = task.Stage
				if taskTypeCode == "" {
					taskTypeCode = task.TaskTypeCode
				}
			}
			_ = st.AddTaskEvent(ctx, up.TaskID, "done", "产出已归档，任务完成", "", "system", "success", up.Attempt)
			emit(ctx, st, log, "system", "", "task.completed", "task", up.TaskID, up.ProjectID, map[string]any{
				"name": archiveName, "stage": stage, "task_type_code": taskTypeCode,
				"summary": "产出已归档到 Nextcloud",
			})
		}
	}
	log.Info("产出已归档", "artifact", up.ArtifactID, "task", up.TaskID, "path", filePath)
}

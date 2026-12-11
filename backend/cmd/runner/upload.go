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
		_ = st.MarkArtifactPlatformConfirmed(ctx, up.ArtifactID)
		_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出已确认（平台存储）", "", "system", "success", up.Attempt)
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

	if up.IsPlan {
		if doc, perr := plandoc.ParseBytes(content); perr == nil {
			parsed, _ := json.Marshal(doc)
			if err := st.SavePublishedPlan(ctx, up.ProjectID, up.TaskID, archiveName,
				up.ContentType, int64(len(content)), parsed, filePath, up.OwnerID); err != nil {
				log.Warn("保存项目策划书台账失败", "task", up.TaskID, "error", err)
			}
			if err := applyPlan(ctx, st, up.ProjectID, doc); err != nil {
				log.Warn("按策划书回填项目失败", "task", up.TaskID, "error", err)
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
	if up.IsPlan {
		_ = st.SetTaskArchive(ctx, up.TaskID, "已归档", "")
		if err := st.CompleteTask(ctx, up.TaskID, "已完成", "项目策划书已归档到 Nextcloud 并回填阶段计划与预算", "系统"); err != nil {
			log.Warn("项目策划任务完成失败", "task", up.TaskID, "error", err)
		} else {
			stage := ""
			if task, err := st.GetBoardTask(ctx, up.TaskID); err == nil && task != nil {
				stage = task.Stage
			}
			_ = st.AddTaskEvent(ctx, up.TaskID, "done", "项目策划书已归档，任务完成", "", "system", "success", up.Attempt)
			emit(ctx, st, log, "system", "", "task.completed", "task", up.TaskID, up.ProjectID, map[string]any{
				"name": archiveName, "stage": stage, "task_type_code": up.TaskTypeCode,
				"summary": "项目策划书已归档到 Nextcloud 并回填阶段计划与预算", "plan": true,
			})
		}
	}
	log.Info("产出已归档", "artifact", up.ArtifactID, "task", up.TaskID, "path", filePath)
}

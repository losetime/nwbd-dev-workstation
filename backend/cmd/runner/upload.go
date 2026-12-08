package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/filemanage"
	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

// uploadConfirmedArtifact 把负责人确认过的产出异步上传到文件管理。
func uploadConfirmedArtifact(
	ctx context.Context, st *store.Store, log *slog.Logger,
	fm *filemanage.PublicClient, up *store.ArtifactUpload,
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
	if fm == nil || !fm.Enabled() {
		fail("文件管理未配置访问令牌")
		return
	}

	instance := strings.TrimSpace(up.ContractInstanceID)
	if instance == "" {
		if up.ArchiveTarget == "public" {
			instance = "space:public"
		} else {
			// 平台自建项目没有合同，也没有文件管理项目，产出留在平台。
			_ = st.MarkArtifactPlatformConfirmed(ctx, up.ArtifactID)
			_ = st.AddTaskEvent(ctx, up.TaskID, "artifact", "产出已确认（平台存储）", "", "system", "success", up.Attempt)
			emit(ctx, st, log, "system", "", "task.artifact_confirmed", "task", up.TaskID, up.ProjectID, map[string]any{
				"artifact_id": up.ArtifactID, "storage": "platform",
			})
			return
		}
	}

	fmProject, err := fm.ProjectByInstance(ctx, instance)
	if err != nil {
		fail("查询文件管理项目失败：" + err.Error())
		return
	}
	folder := strings.TrimSpace(up.ArchiveFolder)
	if folder == "" {
		folder = "项目产出"
	}
	archiveName := strings.TrimSpace(up.ArchiveName)
	if archiveName == "" {
		archiveName = store.ArtifactUploadName(up.Name, time.Now())
	}
	uploaded, err := fm.Upload(ctx, fmProject.ID, folder, archiveName, up.OwnerName, bytes.NewReader(content))
	if err != nil {
		fail("上传文件管理失败：" + err.Error())
		return
	}

	if up.IsPlan {
		if doc, perr := plandoc.ParseBytes(content); perr == nil {
			parsed, _ := json.Marshal(doc)
			if err := st.SavePublishedPlan(ctx, up.ProjectID, up.TaskID, archiveName,
				up.ContentType, int64(len(content)), parsed, uploaded.ID, up.OwnerID); err != nil {
				log.Warn("保存项目策划书台账失败", "task", up.TaskID, "error", err)
			}
			if err := applyPlan(ctx, st, up.ProjectID, doc); err != nil {
				log.Warn("按策划书回填项目失败", "task", up.TaskID, "error", err)
			}
		}
	}

	if err := st.CompleteArtifactUpload(ctx, up.ArtifactID, uploaded.ID, folder); err != nil {
		log.Warn("回写产出归档状态失败", "artifact", up.ArtifactID, "error", err)
	}
	_ = st.AddTaskEvent(ctx, up.TaskID, "artifact",
		fmt.Sprintf("产出已归档：%s → %s", archiveName, folder), "", "system", "success", up.Attempt)
	_ = st.CreateArtifactUploadedTodo(ctx, up.OwnerID, up.ProjectID, up.TaskID,
		fmt.Sprintf("产出已上传：%s（%s）", archiveName, folder))
	emit(ctx, st, log, "system", "", "task.artifact_archived", "task", up.TaskID, up.ProjectID, map[string]any{
		"artifact_id": up.ArtifactID, "file_id": uploaded.ID, "name": archiveName, "folder": folder,
	})
	log.Info("产出已归档", "artifact", up.ArtifactID, "task", up.TaskID, "file", uploaded.ID)
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/plandoc"
	"nwbd-dev-workstation/internal/store"
)

// isPlanTask 判断是不是「项目策划」任务（它的产出是项目策划书）。
func isPlanTask(t *store.BoardTask) bool {
	if t == nil {
		return false
	}
	return t.TaskTypeCode == "TT01" || strings.TrimSpace(t.TaskType) == "项目策划" ||
		strings.TrimSpace(t.Name) == "项目策划"
}

// uploadPlanArtifact 保存「项目策划」任务的产出：解析 docx、留存原文、尝试归档。
func (a *API) uploadPlanArtifact(
	w http.ResponseWriter, r *http.Request, task *store.BoardTask, user *store.Person,
	file io.Reader, header *multipart.FileHeader,
) {
	maxBytes := int64(a.cfg.MaxUploadMB) << 20
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "读取文件失败", nil)
		return
	}
	if int64(len(data)) > maxBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "UPLOAD_TOO_LARGE",
			fmt.Sprintf("文件过大，上限 %d MB", a.cfg.MaxUploadMB), nil)
		return
	}

	name := filepath.Base(header.Filename)
	if !strings.EqualFold(filepath.Ext(name), ".docx") {
		writeError(w, http.StatusUnprocessableEntity, "PLAN_NOT_DOCX",
			"项目策划书请上传 .docx（Word）文件", nil)
		return
	}
	doc, err := plandoc.ParseBytes(data)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "PLAN_PARSE_FAILED",
			"无法解析该 Word 文件，请用项目策划任务书模板另存为 .docx 再上传", nil)
		return
	}
	parsed, err := json.Marshal(doc)
	if err != nil {
		a.fail(w, "解析策划书失败", err)
		return
	}

	folder := strings.TrimSpace(task.ArchiveFolder)
	if folder == "" && task.TaskTypeCode != "" {
		if tt, typeErr := a.store.GetTaskType(r.Context(), task.TaskTypeCode); typeErr == nil && tt != nil {
			folder = tt.ArchiveFolder
		}
	}
	if folder == "" {
		folder = "立项与策划"
	}

	// 文件管理只认合同审批实例；平台自建项目没有合同，留在本系统即可，不阻塞上传
	fmFileID, archived := "", false
	if project, err := a.store.GetProject(r.Context(), task.ProjectID); err == nil && project != nil &&
		strings.TrimSpace(project.ContractInstanceID) != "" && a.files.Enabled() {
		if fmProject, err := a.files.ProjectByInstance(r.Context(), project.ContractInstanceID); err != nil {
			a.log.Warn("策划书归档：查询文件管理项目失败", "project", task.ProjectID, "error", err)
		} else if result, err := a.files.Upload(r.Context(), fmProject.ID, folder, name, user.Name, bytes.NewReader(data)); err != nil {
			a.log.Warn("策划书归档到文件管理失败", "project", task.ProjectID, "error", err)
		} else {
			fmFileID, archived = result.ID, true
		}
	}

	contentType := strings.TrimSpace(header.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	if err := a.store.SaveProjectPlan(r.Context(), store.ProjectPlanInput{
		ProjectID:   task.ProjectID,
		TaskID:      task.ID,
		FileName:    name,
		ContentType: contentType,
		SizeBytes:   int64(len(data)),
		Content:     data,
		Parsed:      parsed,
		FMFileID:    fmFileID,
		UploadedBy:  user.ID,
	}); err != nil {
		a.fail(w, "保存项目策划书失败", err)
		return
	}

	// 策划书进项目知识库，后续执行/复核可以检索到
	if err := a.store.IndexKnowledge(r.Context(), store.KnowledgeInput{
		ProjectID: task.ProjectID, SourceType: "project_plan", SourceID: task.ProjectID,
		Title: "项目策划书", Content: planKnowledgeText(doc),
		Metadata: map[string]any{"file_name": name, "task_id": task.ID},
	}); err != nil {
		a.log.Warn("索引项目策划书失败", "project", task.ProjectID, "error", err)
	}

	artifactFolder := ""
	if archived {
		artifactFolder = folder
	}
	art, err := a.store.AddArtifact(r.Context(), task.ID, task.AttemptCount, fmFileID, name,
		artifactFolder, contentType, int64(len(data)), user.ID)
	if err != nil {
		a.fail(w, "保存产出信息失败", err)
		return
	}
	eventText := "上传项目策划书：" + name
	if archived {
		eventText += " → " + folder
	}
	a.store.AddTaskEvent(r.Context(), task.ID, "artifact", eventText, user.ID, user.Name, "info", task.AttemptCount)
	a.emitEvent(r, "task.artifact_uploaded", "task", task.ID, task.ProjectID, map[string]any{
		"name": name, "folder": artifactFolder, "size": len(data), "plan": true,
	})

	// 任务已完成后再补传：直接按新版本回填项目
	if task.Status == "已完成" {
		if n, err := a.applyPlanToProject(r.Context(), task.ProjectID); err != nil {
			a.log.Warn("按策划书回填项目失败", "project", task.ProjectID, "error", err)
		} else {
			a.store.AddTaskEvent(r.Context(), task.ID, "plan",
				fmt.Sprintf("已按新版策划书更新阶段计划与预算（阶段 %d 项）", n), "", "system", "info", task.AttemptCount)
		}
	}

	writeOK(w, artifactsView([]store.TaskArtifact{*art})[0])
}

// applyPlanToProject 把已保存的解析结果写回项目与阶段计划。
func (a *API) applyPlanToProject(ctx context.Context, projectID string) (int, error) {
	plan, err := a.store.GetProjectPlan(ctx, projectID)
	if err != nil {
		return 0, err
	}
	if plan == nil || len(plan.Parsed) == 0 {
		return 0, nil
	}
	var doc plandoc.Document
	if err := json.Unmarshal(plan.Parsed, &doc); err != nil {
		return 0, fmt.Errorf("策划书解析结果不合法: %w", err)
	}

	apply := store.ProjectPlanApply{Milestones: map[string]time.Time{}}
	var earliest, latest time.Time
	for _, row := range doc.Schedule {
		stage := strings.TrimSpace(row.Stage)
		if stage == "" {
			continue
		}
		if start, ok := parsePlanDate(row.Start); ok {
			if earliest.IsZero() || start.Before(earliest) {
				earliest = start
			}
			if latest.IsZero() || start.After(latest) {
				latest = start
			}
		}
		if end, ok := parsePlanDate(row.End); ok {
			apply.Milestones[stage] = end
			if latest.IsZero() || end.After(latest) {
				latest = end
			}
		}
	}
	if !earliest.IsZero() {
		apply.PlanStart = &earliest
	}
	if !latest.IsZero() {
		apply.PlanEnd = &latest
	}

	total, labor, hasAmount := 0.0, 0.0, false
	for _, row := range doc.Budget {
		amount, ok := parsePlanAmount(row.Amount)
		if !ok {
			continue
		}
		hasAmount = true
		total += amount
		if strings.Contains(row.Item, "直接人工") {
			labor += amount
		}
	}
	if hasAmount {
		apply.Budget = wan(total)
		// 直接人工为 0 时不动原值，避免把手工填的人力预算抹成 0
		if labor > 0 {
			apply.LaborBudget = wan(labor)
		}
	}

	if len(apply.Milestones) == 0 && apply.Budget == nil && apply.PlanStart == nil {
		return 0, nil
	}
	return a.store.ApplyProjectPlan(ctx, projectID, apply)
}

// parsePlanDate 认策划书里的日期写法：2026.11.30 / 2026-11-30 / 2026/11/30 / 2026年11月30日。
func parsePlanDate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "*") {
		return time.Time{}, false
	}
	if i := strings.IndexAny(s, " \t"); i > 0 {
		s = s[:i]
	}
	s = strings.NewReplacer("年", "-", "月", "-", "日", "", ".", "-", "/", "-").Replace(s)
	s = strings.Trim(s, "-")
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-1-2", s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// parsePlanAmount 认「530000」「530,000」「53 万」「53.5万元」这类写法。
func parsePlanAmount(raw string) (float64, bool) {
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

// wan 把策划书里的「元」换算成项目台账的「万元」，保留两位小数。
func wan(yuan float64) *float64 {
	v := math.Round(yuan/10000*100) / 100
	return &v
}

// planView 输出附件卡片要用的策划书状态。
func planView(p *store.ProjectPlan, t *store.PlanTask) map[string]any {
	out := map[string]any{
		"uploaded":      false,
		"status":        "未上传",
		"file_name":     "",
		"size":          0,
		"uploader_name": "",
		"uploaded_at":   nil,
		"parse_error":   "",
		"task_id":       "",
		"task_status":   "",
	}
	if t != nil {
		out["task_id"] = t.ID
		out["task_status"] = t.Status
	}
	if p == nil {
		return out
	}
	out["uploaded"] = true
	out["file_name"] = p.FileName
	out["size"] = p.SizeBytes
	out["uploader_name"] = p.UploaderName
	out["uploaded_at"] = p.UploadedAt
	out["parse_error"] = p.ParseError
	if t != nil && t.Status != "已完成" {
		out["status"] = "待完成项目策划任务"
	} else {
		out["status"] = "已上传"
	}
	return out
}

// downloadProjectPlan GET /api/projects/{id}/plan/file 下载项目策划书（平台自建项目也能下）。
func (a *API) downloadProjectPlan(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	project, err := a.store.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "读取项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	if !isBoss(user) {
		member, err := a.store.IsProjectMember(r.Context(), project.ID, user.ID)
		if err != nil {
			a.fail(w, "校验项目成员失败", err)
			return
		}
		if !member {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只能查看自己参与的项目", nil)
			return
		}
	}
	file, err := a.store.GetProjectPlanFile(r.Context(), project.ID)
	if err != nil {
		a.fail(w, "读取策划书失败", err)
		return
	}
	if file == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "策划书还没上传", nil)
		return
	}
	contentType := strings.TrimSpace(file.ContentType)
	if contentType == "" {
		contentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(file.FileName)))
	w.Header().Set("Content-Length", strconv.FormatInt(int64(len(file.Content)), 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(file.Content); err != nil {
		a.log.Warn("策划书下载输出中断", "project", project.ID, "error", err)
	}
}

// planKnowledgeText 把策划书解析结果压成可检索的文本，进项目知识库。
func planKnowledgeText(doc *plandoc.Document) string {
	if doc == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "项目策划书\n项目名称：%s\n项目代号：%s\n", doc.ProjectName, doc.ProjectCode)
	if len(doc.Standards) > 0 {
		b.WriteString("\n引用标准：\n")
		for _, s := range doc.Standards {
			fmt.Fprintf(&b, "- %s\n", s)
		}
	}
	if len(doc.Schedule) > 0 {
		b.WriteString("\n进度计划：\n")
		for _, row := range doc.Schedule {
			fmt.Fprintf(&b, "- %s：%s ~ %s\n", row.Stage, row.Start, row.End)
		}
	}
	if len(doc.Staffing) > 0 {
		b.WriteString("\n人员分配：\n")
		for _, row := range doc.Staffing {
			fmt.Fprintf(&b, "- %s：%s 人，投入 %s 天\n", row.Role, row.Count, row.Days)
		}
	}
	if len(doc.Budget) > 0 {
		b.WriteString("\n经费计划：\n")
		for _, row := range doc.Budget {
			fmt.Fprintf(&b, "- %s：%s\n", row.Item, row.Amount)
		}
	}
	if len(doc.Deliverables) > 0 {
		b.WriteString("\n项目交付清单：\n")
		for _, row := range doc.Deliverables {
			fmt.Fprintf(&b, "- %s：%s %s\n", row.Name, row.Count, row.Unit)
		}
	}
	return b.String()
}

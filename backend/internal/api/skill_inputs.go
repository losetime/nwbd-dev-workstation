package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// GET /api/tasks/{id}/skill-inputs 任务的技能输入轮次与文件。
func (a *API) listSkillInputs(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, ok := a.skillInputTask(w, r, user)
	if !ok {
		return
	}
	requests, err := a.store.ListSkillInputRequests(r.Context(), task.ID)
	if err != nil {
		a.fail(w, "读取技能输入失败", err)
		return
	}
	items := make([]map[string]any, 0, len(requests))
	for _, req := range requests {
		items = append(items, skillInputRequestView(req))
	}
	writeOK(w, map[string]any{
		"task_id": task.ID, "agent_state": task.AgentState,
		"input_request_id": task.InputRequestID, "requests": items,
	})
}

// POST /api/tasks/{id}/skill-inputs/{requestId}/submit 保存文件与备注并继续执行。
func (a *API) submitSkillInput(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, ok := a.skillInputTask(w, r, user)
	if !ok {
		return
	}
	if rejectIfVoided(w, task.Status) {
		return
	}
	if task.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有任务负责人可以上传补充输入", nil)
		return
	}
	note, files, ok := a.readSkillInputForm(w, r)
	if !ok {
		return
	}
	if len(files) == 0 && note == "" {
		writeError(w, http.StatusUnprocessableEntity, "EMPTY_INPUT", "请至少上传一个文件或填写备注", nil)
		return
	}
	if err := a.store.SubmitSkillInput(r.Context(), task.ID, r.PathValue("requestId"), note, files, user.ID); err != nil {
		if errors.Is(err, store.ErrSkillInputHandled) {
			writeError(w, http.StatusConflict, "INPUT_HANDLED", "该输入请求已提交", nil)
			return
		}
		a.fail(w, "保存技能输入失败", err)
		return
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "input",
		fmt.Sprintf("补充技能输入：%d 个文件", len(files)), user.ID, user.Name, "info", task.AttemptCount)
	_ = a.store.RecordManualLabor(r.Context(), task.ID, store.LaborActionOther, user.ID, user.Name, "补充技能输入")
	a.emitEvent(r, "task.skill_input_submitted", "task", task.ID, task.ProjectID, map[string]any{
		"files": len(files), "note": note, "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true})
}

// GET /api/tasks/{id}/skill-inputs/files/{fileId} 下载技能输入文件。
func (a *API) downloadSkillInputFile(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, ok := a.skillInputTask(w, r, user)
	if !ok {
		return
	}
	file, err := a.store.GetSkillInputFile(r.Context(), r.PathValue("fileId"))
	if err != nil {
		a.fail(w, "读取技能输入文件失败", err)
		return
	}
	if file == nil || file.TaskID != task.ID {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "文件不存在", nil)
		return
	}
	if len(file.Content) == 0 {
		writeError(w, http.StatusGone, "INPUT_CLEANED", "任务完成后技能输入已清理", nil)
		return
	}
	contentType := file.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename*=UTF-8''%s", filepath.Base(file.Name)))
	w.Header().Set("Content-Length", strconv.Itoa(len(file.Content)))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(file.Content); err != nil {
		a.log.Warn("技能输入下载中断", "file", file.ID, "error", err)
	}
}

// PATCH /api/tasks/{id}/execution-mode 切换自动执行 / 人机协同。
func (a *API) setTaskExecutionMode(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	task, ok := a.skillInputTask(w, r, user)
	if !ok {
		return
	}
	if task.Status == "已完成" || task.Status == "已废弃" {
		writeError(w, http.StatusConflict, "TASK_CLOSED", "已完成/已废弃的任务不能改执行方式", nil)
		return
	}
	if task.AgentState == "执行中" {
		writeError(w, http.StatusConflict, "AGENT_RUNNING", "执行者正在执行，不能修改", nil)
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := decodeJSON(r, &body); err != nil || (body.Mode != "agent" && body.Mode != "human") {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BODY", "mode 只能是 agent / human", nil)
		return
	}
	if body.Mode == "agent" {
		agent, err := a.store.AgentByRole(r.Context(), "executor")
		if err != nil || agent == nil {
			writeError(w, http.StatusServiceUnavailable, "NO_EXECUTOR", "没有启用的执行者", nil)
			return
		}
	}
	if err := a.store.SetTaskExecutionMode(r.Context(), task.ID, body.Mode); err != nil {
		a.fail(w, "更新执行方式失败", err)
		return
	}
	action := "改为人机协同"
	if body.Mode == "agent" {
		action = "改为自动执行"
	}
	_ = a.store.AddTaskEvent(r.Context(), task.ID, "executor", action, user.ID, user.Name, "info", task.AttemptCount)
	a.emitEvent(r, "task.execution_mode_changed", "task", task.ID, task.ProjectID, map[string]any{
		"mode": body.Mode, "by": user.Name,
	})
	writeOK(w, map[string]any{"ok": true, "execution_mode": body.Mode})
}

func (a *API) skillInputTask(w http.ResponseWriter, r *http.Request, user *store.Person) (*store.BoardTask, bool) {
	task, err := a.store.GetBoardTask(r.Context(), r.PathValue("id"))
	if err != nil || task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "任务不存在", nil)
		return nil, false
	}
	allowed, err := a.taskAccess(r, user, task)
	if err != nil {
		a.fail(w, "校验任务权限失败", err)
		return nil, false
	}
	if !allowed {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "没有该任务的访问权限", nil)
		return nil, false
	}
	return task, true
}

// readSkillInputForm 解析 note 与上传文件；出错时已经写好响应，ok=false。
func (a *API) readSkillInputForm(w http.ResponseWriter, r *http.Request) (string, []store.SkillInputFileInput, bool) {
	maxBytes := int64(a.cfg.MaxUploadMB) << 20
	if err := r.ParseMultipartForm(maxBytes); err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "UPLOAD_TOO_LARGE", "文件过大或表单格式错误", nil)
		return "", nil, false
	}
	note := strings.TrimSpace(r.FormValue("note"))
	files := make([]store.SkillInputFileInput, 0, 4)
	if r.MultipartForm == nil {
		return note, files, true
	}
	for _, header := range r.MultipartForm.File["files"] {
		name := filepath.Base(header.Filename)
		ext := strings.ToLower(filepath.Ext(name))
		if !allowedSkillInputExt(ext) {
			writeError(w, http.StatusUnprocessableEntity, "INVALID_FILE_TYPE",
				fmt.Sprintf("不支持的文件类型：%s", ext), nil)
			return "", nil, false
		}
		if header.Size > maxBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "UPLOAD_TOO_LARGE", "单个文件超过上限", nil)
			return "", nil, false
		}
		f, err := header.Open()
		if err != nil {
			a.fail(w, "读取上传文件失败", err)
			return "", nil, false
		}
		content, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		_ = f.Close()
		if err != nil {
			a.fail(w, "读取上传文件失败", err)
			return "", nil, false
		}
		if int64(len(content)) > maxBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "UPLOAD_TOO_LARGE", "单个文件超过上限", nil)
			return "", nil, false
		}
		files = append(files, store.SkillInputFileInput{
			Name: name, ContentType: header.Header.Get("Content-Type"), Content: content,
		})
	}
	return note, files, true
}

func allowedSkillInputExt(ext string) bool {
	switch ext {
	case ".docx", ".pptx", ".pdf", ".png", ".jpg", ".jpeg", ".xlsx", ".xls", ".md", ".txt", ".csv":
		return true
	default:
		return false
	}
}

func skillInputRequestView(req store.SkillInputRequest) map[string]any {
	files := make([]map[string]any, 0, len(req.Files))
	for _, f := range req.Files {
		files = append(files, map[string]any{
			"id": f.ID, "name": f.Name, "content_type": f.ContentType, "size": f.SizeBytes,
			"uploaded_by": f.UploaderName, "created_at": f.CreatedAt, "deleted": f.Deleted,
		})
	}
	return map[string]any{
		"id": req.ID, "task_id": req.TaskID, "round": req.Round, "status": req.Status,
		"message": req.Message, "note": req.Note, "created_at": req.CreatedAt,
		"submitted_at": req.SubmittedAt, "submitted_by": req.SubmittedBy, "files": files,
	}
}

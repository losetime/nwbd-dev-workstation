package api

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"nwbd-dev-workstation/internal/store"
)

// repoNotConfiguredMessage 编码任务缺少平台仓库时的统一文案。
const repoNotConfiguredMessage = "请先在项目设置中绑定代码仓库"

var (
	// scpLikeRepo 匹配 git@host:group/repo.git 这种 scp 风格地址（不经过 URL 解析）。
	scpLikeRepo = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+:[^\s]+$`)
	// repoBranchPattern 默认分支只允许安全字符，避免被当成 git 命令参数。
	repoBranchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// NormalizeRepoURL 校验并规整项目代码仓库地址。
// 只做格式校验，不要求后端能访问内部 Git；空字符串表示未绑定。
func NormalizeRepoURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if len(value) > 500 {
		return "", fmt.Errorf("仓库地址过长（最多 500 个字符）")
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return "", fmt.Errorf("仓库地址不能包含空白字符")
	}

	if scpLikeRepo.MatchString(value) {
		return value, nil
	}

	parsed, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("仓库地址格式不正确")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "ssh" {
		return "", fmt.Errorf("仓库地址只支持 git@host:group/repo.git、https://host/group/repo.git、ssh://git@host/group/repo.git")
	}
	if strings.TrimSpace(parsed.Host) == "" || strings.Trim(parsed.Path, "/") == "" {
		return "", fmt.Errorf("仓库地址缺少主机或仓库路径")
	}
	if parsed.User != nil {
		if _, hasPassword := parsed.User.Password(); hasPassword {
			return "", fmt.Errorf("仓库地址里不要包含密码，请改用 SSH key 或平台凭证")
		}
	}
	return value, nil
}

// NormalizeRepoBranch 校验默认分支名；空值回落到 main。
func NormalizeRepoBranch(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "main", nil
	}
	if len(value) > 100 {
		return "", fmt.Errorf("分支名过长（最多 100 个字符）")
	}
	if !repoBranchPattern.MatchString(value) ||
		strings.HasPrefix(value, "-") ||
		strings.Contains(value, "..") ||
		strings.HasSuffix(value, "/") ||
		strings.HasSuffix(value, ".") {
		return "", fmt.Errorf("分支名不合法，只能包含字母、数字、点、下划线、斜杠和短横线")
	}
	return value, nil
}

// PATCH /api/projects/{id}/repo 保存项目代码仓库配置。
// 部门经理或本项目项目经理可以维护；普通成员只读。
func (a *API) updateProjectRepo(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "myproj")
	if !ok {
		return
	}
	id := r.PathValue("id")
	project, err := a.store.GetProject(r.Context(), id)
	if err != nil {
		a.fail(w, "读取项目失败", err)
		return
	}
	if project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "项目不存在", nil)
		return
	}
	canManage, err := a.canManageProject(r, user, id)
	if err != nil {
		a.fail(w, "校验项目权限失败", err)
		return
	}
	if !canManage {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "只有项目经理或部门经理可以维护项目代码仓库", nil)
		return
	}

	var payload struct {
		RepoURL       string `json:"repo_url"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	repoURL, err := NormalizeRepoURL(payload.RepoURL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REPO_URL", err.Error(), nil)
		return
	}
	branch, err := NormalizeRepoBranch(payload.DefaultBranch)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BRANCH", err.Error(), nil)
		return
	}
	in := store.ProjectUpdate{RepoURL: &repoURL, DefaultBranch: &branch}
	if err := a.store.UpdateProject(r.Context(), id, in); err != nil {
		a.fail(w, "保存项目代码仓库失败", err)
		return
	}
	a.writeAudit(r, "project.repo", "project", id, map[string]any{
		"repo_url": repoURL, "default_branch": branch, "actor": user.Name,
	})
	updated, _ := a.store.GetProject(r.Context(), id)
	writeOK(w, projectView(updated))
}

// repoRequiredForTask 编码/自测试任务且项目未配置仓库时需要门禁拦截。
func repoRequiredForTask(task *store.BoardTask, repoURL string) bool {
	return task != nil && store.IsCodingTaskType(task.TaskTypeCode) && strings.TrimSpace(repoURL) == ""
}

// projectRepoMissing 编码/自测试任务所属项目未绑定仓库时返回 true。
func (a *API) projectRepoMissing(r *http.Request, task *store.BoardTask) (bool, error) {
	if task == nil || !store.IsCodingTaskType(task.TaskTypeCode) {
		return false, nil
	}
	project, err := a.store.GetProject(r.Context(), task.ProjectID)
	if err != nil {
		return false, err
	}
	if project == nil {
		return true, nil
	}
	return repoRequiredForTask(task, project.RepoURL), nil
}

// canBindTaskRepo ???????????????????????
// ?????????????????????/?????? canEditTask ????
func canBindTaskRepo(task *store.BoardTask, userID string, canEdit bool) bool {
	if task == nil || strings.TrimSpace(userID) == "" {
		return false
	}
	return task.OwnerID == userID || canEdit
}

// PATCH /api/my/tasks/{id}/repo ??????????????????????
// ?????????????????????????????
func (a *API) updateMyTaskRepo(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePerm(w, r, "mytask")
	if !ok {
		return
	}
	id := r.PathValue("id")
	task, err := a.store.GetBoardTask(r.Context(), id)
	if err != nil {
		a.fail(w, "??????", err)
		return
	}
	if task == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "?????", nil)
		return
	}
	canEdit := a.canEditTask(r.Context(), user, task)
	if !canBindTaskRepo(task, user.ID, canEdit) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "??????????????????????????", nil)
		return
	}
	if !store.IsCodingTaskType(task.TaskTypeCode) {
		writeError(w, http.StatusUnprocessableEntity, "NOT_CODING_TASK", "????/?????????????", nil)
		return
	}

	var payload struct {
		RepoURL       string `json:"repo_url"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "??????", nil)
		return
	}
	repoURL, err := NormalizeRepoURL(payload.RepoURL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REPO_URL", err.Error(), nil)
		return
	}
	branch, err := NormalizeRepoBranch(payload.DefaultBranch)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_BRANCH", err.Error(), nil)
		return
	}
	if err := a.store.UpdateProject(r.Context(), task.ProjectID, store.ProjectUpdate{
		RepoURL: &repoURL, DefaultBranch: &branch,
	}); err != nil {
		a.fail(w, "??????????", err)
		return
	}
	a.writeAudit(r, "task.repo", "task", task.ID, map[string]any{
		"project_id": task.ProjectID, "repo_url": repoURL, "default_branch": branch, "actor": user.Name,
	})
	project, _ := a.store.GetProject(r.Context(), task.ProjectID)
	if project == nil {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "?????", nil)
		return
	}
	writeOK(w, projectView(project))
}

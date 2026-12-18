package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

type oaCheckSpec struct {
	Domain       string
	Action       string
	Secrecy      string
	ResourceKind string // project / task / risk / issue / change / none
	ResourceID   string
	RelatedSelf  bool
}

func oaCheckExcluded(path string) bool {
	if path == "/api/auth" || strings.HasPrefix(path, "/api/auth/") {
		return true
	}
	for _, prefix := range []string{
		"/api/switch-user", "/api/nwai/", "/internal/dev/",
		"/api/notifications", "/api/public/", "/api/mcp/",
	} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// withOACheck 是总体写操作执行闸：
//   - 仅 NWBD_WS_OA_ENABLED=true 时生效；
//   - GET/HEAD/OPTIONS 不调用 check（渲染用登录时的 capabilities 快照）；
//   - 写操作（POST/PUT/PATCH/DELETE）除认证/通知/dev 等外，全部实时调用总体 check；
//   - 明确拒绝（allowed=false / 4xx）返回 403 并展示总体 reason；网络/5xx/异常返回 503（失败关闭）。
func (a *API) withOACheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.cfg.OAEnabled || a.oa == nil {
			next.ServeHTTP(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if oaCheckExcluded(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		user := currentUser(r)
		if user == nil {
			next.ServeHTTP(w, r)
			return
		}

		var body []byte
		if r.Body != nil {
			// 只在小型 JSON 请求时读取 body（用于识别任务转派 owner_id）；文件上传等 multipart 请求不读，避免截断请求体。
			ct := strings.ToLower(r.Header.Get("Content-Type"))
			if !strings.HasPrefix(ct, "multipart/") && (r.ContentLength < 0 || r.ContentLength <= 1<<20) {
				body, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
		}

		spec, ok := matchOACheckSpec(r.Method, r.URL.Path, body)
		if !ok {
			a.log.Warn("未配置总体权限映射的写操作被拒绝", "method", r.Method, "path", r.URL.Path)
			writeError(w, http.StatusForbidden, "OA_MAPPING_MISSING", "该操作未配置总体权限映射，已拒绝", nil)
			return
		}

		staffID := strings.TrimSpace(user.StaffID)
		if staffID == "" {
			writeError(w, http.StatusForbidden, "OA_STAFF_MISSING", "当前账号未绑定总体身份（staffId），无法执行写操作，请联系管理员", nil)
			return
		}

		resourceOwnerStaffID := ""
		related := spec.RelatedSelf
		if spec.ResourceKind != "" && spec.ResourceKind != "none" && spec.ResourceID != "" {
			projectID, ownerUserID, createdBy, err := a.store.OAResourceOwner(r.Context(), spec.ResourceKind, spec.ResourceID)
			if err != nil {
				a.log.Warn("解析总体权限资源归属失败", "kind", spec.ResourceKind, "id", spec.ResourceID, "error", err)
			} else {
				if ownerUserID != "" {
					if p, err := a.store.GetPerson(r.Context(), ownerUserID); err == nil && p != nil {
						resourceOwnerStaffID = strings.TrimSpace(p.StaffID)
					}
				}
				if ownerUserID != "" && user.ID == ownerUserID {
					related = true
				}
				if createdBy != "" && user.ID == createdBy {
					related = true
				}
				if projectID != "" {
					if member, err := a.store.IsProjectMember(r.Context(), projectID, user.ID); err == nil && member {
						related = true
					}
				}
			}
		}

		secrecy := spec.Secrecy
		if secrecy == "" {
			secrecy = "INTERNAL"
		}
		input := oa.CheckInput{
			StaffID:              staffID,
			Domain:               spec.Domain,
			Action:               spec.Action,
			Secrecy:              secrecy,
			ResourceDeptID:       store.OADeptName,
			ResourceSubUnitID:    nil,
			ResourceOwnerID:      resourceOwnerStaffID,
			TaskRelatedToSubject: related,
			GrantedToSubject:     false,
		}
		result, err := a.oa.Check(r.Context(), input)
		if err != nil {
			if apiErr, ok := oa.AsAPIError(err); ok && !apiErr.Network && !apiErr.Malformed {
				status := apiErr.EffectiveStatus()
				if status >= 400 && status < 500 {
					msg := strings.TrimSpace(apiErr.Message)
					if msg == "" {
						msg = "权限校验被拒绝"
					}
					writeError(w, http.StatusForbidden, "OA_DENIED", msg, nil)
					return
				}
			}
			a.log.Warn("总体权限校验服务不可用，已拒绝写操作", "method", r.Method, "path", r.URL.Path,
				"action", spec.Action, "domain", spec.Domain, "error", err.Error())
			writeError(w, http.StatusServiceUnavailable, "OA_CHECK_UNAVAILABLE", "权限校验服务暂不可用，请稍后重试", nil)
			return
		}
		if result == nil {
			writeError(w, http.StatusServiceUnavailable, "OA_CHECK_UNAVAILABLE", "权限校验服务暂不可用，请稍后重试", nil)
			return
		}
		if !result.Allowed {
			reason := strings.TrimSpace(result.Reason)
			if reason == "" {
				reason = "没有该操作的权限"
			}
			writeError(w, http.StatusForbidden, "OA_DENIED", reason, nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func actionForTaskPath(method, path string, body []byte) string {
	if method == http.MethodPatch && bodyHasField(body, "owner_id") {
		return "ASSIGN"
	}
	return "EDIT"
}

func bodyHasField(body []byte, field string) bool {
	if len(body) == 0 {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return false
	}
	raw, ok := obj[field]
	if !ok {
		return false
	}
	text := strings.TrimSpace(string(raw))
	return text != "" && text != "null" && text != `""`
}

func matchOACheckSpec(method, path string, body []byte) (oaCheckSpec, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || parts[0] != "api" {
		return oaCheckSpec{}, false
	}
	// /api/my/tasks/{id}...
	if len(parts) >= 4 && parts[1] == "my" && parts[2] == "tasks" {
		return oaCheckSpec{
			Domain: "dtask", Action: actionForTaskPath(method, path, body), Secrecy: "INTERNAL",
			ResourceKind: "task", ResourceID: parts[3],
		}, true
	}
	// /api/tasks/{id}...
	if len(parts) >= 3 && parts[1] == "tasks" && parts[2] != "types" {
		return oaCheckSpec{
			Domain: "dtask", Action: "EDIT", Secrecy: "INTERNAL",
			ResourceKind: "task", ResourceID: parts[2],
		}, true
	}
	// /api/task-types...
	if parts[1] == "task-types" {
		return oaCheckSpec{Domain: "org", Action: "CONFIGURE", Secrecy: "INTERNAL", ResourceKind: "none"}, true
	}
	// /api/users...
	if parts[1] == "users" {
		return oaCheckSpec{Domain: "org", Action: "CONFIGURE", Secrecy: "INTERNAL", ResourceKind: "none"}, true
	}
	// /api/admin/...
	if parts[1] == "admin" {
		if len(parts) >= 3 && parts[2] == "agents" {
			return oaCheckSpec{Domain: "dtask", Action: "CONFIGURE", Secrecy: "INTERNAL", ResourceKind: "none"}, true
		}
		if len(parts) >= 3 && parts[2] == "decisions" {
			return oaCheckSpec{Domain: "dtask", Action: "APPROVE", Secrecy: "INTERNAL", ResourceKind: "none", RelatedSelf: true}, true
		}
		if len(parts) >= 3 && parts[2] == "contracts" {
			return oaCheckSpec{Domain: "dtask", Action: "EDIT", Secrecy: "CONFIDENTIAL", ResourceKind: "none"}, true
		}
		return oaCheckSpec{Domain: "org", Action: "CONFIGURE", Secrecy: "INTERNAL", ResourceKind: "none"}, true
	}
	// /api/todos/{id}/done
	if parts[1] == "todos" {
		return oaCheckSpec{Domain: "dtask", Action: "APPROVE", Secrecy: "INTERNAL", ResourceKind: "none", RelatedSelf: true}, true
	}
	if parts[1] == "inbound-notices" {
		return oaCheckSpec{Domain: "dtask", Action: "APPROVE", Secrecy: "INTERNAL", ResourceKind: "none", RelatedSelf: true}, true
	}
	if parts[1] == "risks" {
		id := ""
		if len(parts) >= 3 {
			id = parts[2]
		}
		action := "EDIT"
		if method == http.MethodPost {
			action = "CREATE"
		}
		return oaCheckSpec{Domain: "dtask", Action: action, Secrecy: "INTERNAL", ResourceKind: "risk", ResourceID: id}, true
	}
	if parts[1] == "issues" {
		if len(parts) == 2 && method == http.MethodPost {
			return oaCheckSpec{Domain: "help", Action: "CREATE", Secrecy: "INTERNAL", ResourceKind: "none", RelatedSelf: true}, true
		}
		id := ""
		if len(parts) >= 3 {
			id = parts[2]
		}
		return oaCheckSpec{Domain: "help", Action: "EDIT", Secrecy: "INTERNAL", ResourceKind: "issue", ResourceID: id}, true
	}
	// /api/projects...
	if parts[1] == "projects" {
		if len(parts) == 2 && method == http.MethodPost {
			return oaCheckSpec{Domain: "dtask", Action: "CREATE", Secrecy: "CONFIDENTIAL", ResourceKind: "none", RelatedSelf: true}, true
		}
		if len(parts) < 3 {
			return oaCheckSpec{}, false
		}
		projectID := parts[2]
		if len(parts) == 3 {
			switch method {
			case http.MethodDelete:
				return oaCheckSpec{Domain: "dtask", Action: "DELETE", Secrecy: "INTERNAL", ResourceKind: "project", ResourceID: projectID}, true
			default:
				return oaCheckSpec{Domain: "dtask", Action: "EDIT", Secrecy: "CONFIDENTIAL", ResourceKind: "project", ResourceID: projectID}, true
			}
		}
		sub := parts[3]
		switch sub {
		case "tasks":
			return oaCheckSpec{Domain: "dtask", Action: "CREATE", Secrecy: "INTERNAL", ResourceKind: "project", ResourceID: projectID, RelatedSelf: true}, true
		case "risks":
			return oaCheckSpec{Domain: "dtask", Action: "CREATE", Secrecy: "INTERNAL", ResourceKind: "project", ResourceID: projectID, RelatedSelf: true}, true
		case "changes":
			return oaCheckSpec{Domain: "dtask", Action: "CREATE", Secrecy: "INTERNAL", ResourceKind: "project", ResourceID: projectID, RelatedSelf: true}, true
		case "decisions":
			return oaCheckSpec{Domain: "dtask", Action: "APPROVE", Secrecy: "INTERNAL", ResourceKind: "project", ResourceID: projectID}, true
		case "start-proposal", "execution-config", "managers", "milestones", "members", "personnel", "status", "risk-flag", "repo":
			return oaCheckSpec{Domain: "dtask", Action: "EDIT", Secrecy: "INTERNAL", ResourceKind: "project", ResourceID: projectID}, true
		default:
			return oaCheckSpec{Domain: "dtask", Action: "EDIT", Secrecy: "INTERNAL", ResourceKind: "project", ResourceID: projectID}, true
		}
	}
	return oaCheckSpec{}, false
}

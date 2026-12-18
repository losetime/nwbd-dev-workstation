package api

import (
	"net/http"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/auth"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

// authConfig 返回前端二维码登录与总体对接需要的公开参数（不含任何密钥）。
func (a *API) authConfig(w http.ResponseWriter, r *http.Request) {
	redirect := a.cfg.LoginRedirect
	if redirect == "" {
		redirect = a.auth.LoginURL()
	}
	oaBase := strings.TrimRight(strings.TrimSpace(a.cfg.OABaseURL), "/")
	if oaBase == "" {
		oaBase = oa.DefaultBaseURL
	}
	writeOK(w, map[string]any{
		"clientId":    a.cfg.DingTalkClientID,
		"redirectUri": redirect,
		"enabled":     a.cfg.HasDingTalkCredentials(),
		"switchUser":  a.cfg.ActAsEnabled,
		"oaEnabled":   a.cfg.OAEnabled,
		"oaBaseUrl":   oaBase,
		"oaWorkspace": a.oaWorkspaceName(),
	})
}

func (a *API) oaWorkspaceName() string {
	ws := strings.TrimSpace(a.cfg.OAWorkspace)
	if ws == "" {
		return oa.DefaultWorkspace
	}
	return ws
}

// startDevice 供脚本发起登录。
func (a *API) startDevice(w http.ResponseWriter, r *http.Request) {
	start, err := a.auth.StartDevice(r.Context())
	if err != nil {
		a.fail(w, "生成登录设备码失败", err)
		return
	}
	writeOK(w, start)
}

// pollDevice 供脚本轮询登录结果。
func (a *API) pollDevice(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		DeviceCode string `json:"device_code"`
	}
	if err := decodeJSON(r, &payload); err != nil || strings.TrimSpace(payload.DeviceCode) == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 device_code", nil)
		return
	}
	result, err := a.auth.PollDevice(r.Context(), payload.DeviceCode)
	if err != nil {
		a.fail(w, "查询登录状态失败", err)
		return
	}
	writeOK(w, result)
}

// failAuth 把登录/SSO/回跳错误映射成统一响应：总体业务错误原样展示 message，其它走 500。
func (a *API) failAuth(w http.ResponseWriter, fallback string, err error) {
	if userErr, ok := auth.AsUserError(err); ok {
		code := userErr.Code
		if code == "" {
			code = "OA_ERROR"
		}
		status := userErr.Status
		if status < 400 || status > 599 {
			status = http.StatusBadRequest
		}
		if userErr.TraceID != "" {
			w.Header().Set("X-OA-Trace-Id", userErr.TraceID)
		}
		writeError(w, status, code, userErr.Message, nil)
		return
	}
	a.log.Error(fallback, "error", err)
	writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", fallback+"："+err.Error(), nil)
}

// setAuthCookie 下发/刷新登录 Cookie（与现有网页端保持同一 Cookie 名）。
func (a *API) setAuthCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     tokenCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   a.cookieSecure(),
		SameSite: http.SameSiteLaxMode,
	})
}

// exchangeLogin 接收前端扫码拿到的 authCode，换取用户并签发令牌。
func (a *API) exchangeLogin(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		AuthCode   string `json:"auth_code"`
		DeviceCode string `json:"device_code"`
	}
	if err := decodeJSON(r, &payload); err != nil || strings.TrimSpace(payload.AuthCode) == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 auth_code", nil)
		return
	}
	user, token, expiresAt, err := a.auth.Exchange(r.Context(), payload.AuthCode, payload.DeviceCode)
	if err != nil {
		a.failAuth(w, "钉钉登录失败", err)
		return
	}

	// 网页端用 Cookie 保持登录，脚本用设备码拿令牌
	a.setAuthCookie(w, token, expiresAt)
	writeOK(w, map[string]any{"ok": true, "user": a.userView(user), "token": token, "expiresAt": expiresAt})
}

// ssoExchange 接收总体正向票据 ticket，换取本地 SSO 会话（2 小时）。
func (a *API) ssoExchange(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Ticket string `json:"ticket"`
	}
	if err := decodeJSON(r, &payload); err != nil || strings.TrimSpace(payload.Ticket) == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少免登票据 ticket", nil)
		return
	}
	user, token, expiresAt, err := a.auth.SSOExchange(r.Context(), payload.Ticket)
	if err != nil {
		a.failAuth(w, "总体免登失败", err)
		return
	}
	a.setAuthCookie(w, token, expiresAt)
	writeOK(w, map[string]any{"ok": true, "user": a.userView(user), "token": token, "expiresAt": expiresAt})
}

// oaReturn 为当前登录用户领取回跳总体的反向票，返回 targetUrl 原样交给浏览器导航。
func (a *API) oaReturn(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	ticket, err := a.auth.OAReturn(r.Context(), user.StaffID)
	if err != nil {
		a.failAuth(w, "获取回跳地址失败", err)
		return
	}
	writeOK(w, map[string]any{
		"targetUrl": ticket.TargetURL,
		"workspace": ticket.Workspace,
		"expiresAt": ticket.ExpiresAt,
	})
}

// me 返回当前登录用户。
func (a *API) me(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	writeOK(w, a.userView(user))
}

// logout 吊销当前令牌并清除浏览器 Cookie（只清本地会话，不调用总体登出）。
func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.auth.Logout(r.Context(), requestToken(r)); err != nil {
		a.fail(w, "退出登录失败", err)
		return
	}
	clearTokenCookie(w, a.cookieSecure())
	writeOK(w, map[string]bool{"ok": true})
}

// userView 是对外暴露的用户字段（前端 store/auth.ts 的契约）。
func (a *API) userView(user *store.Person) map[string]any {
	if user == nil {
		return map[string]any{}
	}
	roleIDs := user.RoleIDs
	if roleIDs == nil {
		roleIDs = []string{}
	}
	capabilities := oa.ParseCapabilities(user.OACapabilities)
	oaBase := strings.TrimRight(strings.TrimSpace(a.cfg.OABaseURL), "/")
	if oaBase == "" {
		oaBase = oa.DefaultBaseURL
	}
	return map[string]any{
		"id":       user.ID,
		"name":     user.Name,
		"dept":     user.Dept,
		"title":    user.Title,
		"job_type": user.JobType,
		"level":    user.Level,
		"status":   user.Status,
		"avatar":   user.Avatar,
		"perms":    domain.EffectivePerms(user.JobType, user.UIPerms),
		"unionid":  user.UnionID,
		"userid":   user.DingTalkUserID,
		// 总体对接字段
		"staffId":         user.StaffID,
		"subUnitId":       user.SubUnitID,
		"roleIds":         roleIDs,
		"capabilities":    capabilities,
		"oaEnabled":       a.cfg.OAEnabled,
		"oaReturnEnabled": strings.TrimSpace(user.StaffID) != "",
		"oaBaseUrl":       oaBase,
	}
}

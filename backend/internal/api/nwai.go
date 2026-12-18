package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// nwaiRedirectAllowed 只允许回环地址作为回调，防止授权码被外部站点截获。
func nwaiRedirectAllowed(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// nwaiPKCEVerify 校验 code_verifier 的 S256 结果与 challenge 一致。
func nwaiPKCEVerify(verifier, challenge string) bool {
	verifier = strings.TrimSpace(verifier)
	challenge = strings.TrimSpace(challenge)
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

// GET /api/nwai/authorize/info 浏览器同意页读取授权上下文（需已登录）。
func (a *API) nwaiAuthorizeInfo(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	redirect := strings.TrimSpace(query.Get("redirect_uri"))
	challenge := strings.TrimSpace(query.Get("code_challenge"))
	if !nwaiRedirectAllowed(redirect) {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REDIRECT", "回调地址必须是本机地址", nil)
		return
	}
	if challenge == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 code_challenge", nil)
		return
	}
	writeOK(w, map[string]any{
		"user":         a.userView(user),
		"device":       strings.TrimSpace(query.Get("device")),
		"state":        strings.TrimSpace(query.Get("state")),
		"redirect_uri": redirect,
	})
}

// POST /api/nwai/authorize/confirm 用户点「允许」后生成一次性授权码并返回回跳地址。
func (a *API) nwaiAuthorizeConfirm(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var payload struct {
		State         string `json:"state"`
		CodeChallenge string `json:"code_challenge"`
		RedirectURI   string `json:"redirect_uri"`
		Device        string `json:"device"`
		Approve       bool   `json:"approve"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	if !nwaiRedirectAllowed(payload.RedirectURI) {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REDIRECT", "回调地址必须是本机地址", nil)
		return
	}
	if strings.TrimSpace(payload.CodeChallenge) == "" {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "缺少 code_challenge", nil)
		return
	}
	redirect, err := url.Parse(payload.RedirectURI)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REDIRECT", "回调地址不合法", nil)
		return
	}
	query := redirect.Query()
	query.Set("state", payload.State)
	if !payload.Approve {
		query.Set("error", "access_denied")
		redirect.RawQuery = query.Encode()
		writeOK(w, map[string]any{"redirect": redirect.String()})
		return
	}

	device := strings.TrimSpace(payload.Device)
	if len([]rune(device)) > 100 {
		device = string([]rune(device)[:100])
	}
	code, err := a.store.CreateNwaiAuthCode(r.Context(), user.ID, device,
		strings.TrimSpace(payload.CodeChallenge), payload.RedirectURI, 5*time.Minute)
	if err != nil {
		a.fail(w, "生成授权码失败", err)
		return
	}
	query.Set("code", code)
	redirect.RawQuery = query.Encode()
	writeOK(w, map[string]any{"redirect": redirect.String()})
}

// POST /api/nwai/token 用授权码 + code_verifier 换设备 token（公开接口）。
func (a *API) nwaiToken(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Code         string `json:"code"`
		CodeVerifier string `json:"code_verifier"`
		Device       string `json:"device"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "INVALID_REQUEST", "请求体不合法", nil)
		return
	}
	item, err := a.store.ConsumeNwaiAuthCode(r.Context(), strings.TrimSpace(payload.Code))
	if err != nil {
		a.fail(w, "校验授权码失败", err)
		return
	}
	if item == nil {
		writeError(w, http.StatusUnauthorized, "INVALID_CODE", "授权码无效或已过期，请重新登录", nil)
		return
	}
	if !nwaiPKCEVerify(payload.CodeVerifier, item.CodeChallenge) {
		writeError(w, http.StatusUnauthorized, "INVALID_VERIFIER", "授权校验失败", nil)
		return
	}
	device := strings.TrimSpace(payload.Device)
	if device == "" {
		device = item.DeviceName
	}
	label := "nwai"
	if device != "" {
		label = "nwai:" + device
	}
	user, token, err := a.auth.IssueDeviceToken(r.Context(), item.UserID, label)
	if err != nil {
		a.fail(w, "签发设备令牌失败", err)
		return
	}
	writeOK(w, map[string]any{
		"token": token,
		"user":  a.userView(user),
	})
}

// GET /api/nwai/model 下发模型配置（测试阶段直接给 key，由开关控制）。
func (a *API) nwaiModel(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireUser(w, r); !ok {
		return
	}
	if !a.cfg.NwaiModelShare {
		writeError(w, http.StatusForbidden, "MODEL_SHARE_DISABLED",
			"平台未开启模型配置下发，请在本机配置 OpenCode 模型", nil)
		return
	}
	key := a.cfg.ModelKey()
	if key == "" {
		writeError(w, http.StatusServiceUnavailable, "MODEL_NOT_CONFIGURED", "平台模型未配置", nil)
		return
	}
	writeOK(w, map[string]any{
		"base":  a.cfg.ModelBaseURL,
		"model": a.cfg.ModelName,
		"key":   key,
		"tls12": a.cfg.ModelTLS12,
	})
}

// GET /api/nwai/version 返回 CLI 版本与安装包地址（公开接口）。
func (a *API) nwaiVersion(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.NwaiEnabled {
		writeError(w, http.StatusNotFound, "NWAI_DISABLED", "未启用 nwai", nil)
		return
	}
	base := strings.TrimRight(a.cfg.PublicBaseURL, "/")
	payload := map[string]any{
		"version":      a.cfg.NwaiVersion,
		"min_opencode": a.cfg.NwaiMinOpencode,
		"platform":     base,
	}
	if base != "" {
		payload["windows"] = map[string]any{
			"installer": base + "/install/install-nwai.ps1",
			"package":   base + "/install/nwai-windows.zip",
		}
	}
	writeOK(w, payload)
}

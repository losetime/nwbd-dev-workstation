// Package auth 提供钉钉扫码登录、设备码与长效令牌校验。
package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/config"
	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

const deviceTTL = 10 * time.Minute

// Service 负责登录与令牌。
type Service struct {
	cfg    config.Config
	store  *store.Store
	client *dingtalk.Client
	oa     *oa.Client
	log    *slog.Logger
}

// NewService 构造服务。
func NewService(cfg config.Config, st *store.Store, client *dingtalk.Client, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: st, client: client, log: log}
}

// SetOAClient 注入总体工作台客户端（NWBD_WS_OA_ENABLED=true 时使用）。
func (s *Service) SetOAClient(client *oa.Client) { s.oa = client }

// DeviceStart 是脚本发起登录时拿到的信息。
type DeviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// PollResult 是脚本轮询的结果。
type PollResult struct {
	Status    string    `json:"status"`
	Token     string    `json:"token,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	User      *UserInfo `json:"user,omitempty"`
}

// UserInfo 是返回给前端/脚本的用户信息。
type UserInfo struct {
	Name string `json:"name"`
	Dept string `json:"dept"`
}

// StartDevice 生成设备码与登录页地址。
func (s *Service) StartDevice(ctx context.Context) (DeviceStart, error) {
	code, err := randomToken(24)
	if err != nil {
		return DeviceStart{}, err
	}
	userCode, err := randomCode(6)
	if err != nil {
		return DeviceStart{}, err
	}
	expires := time.Now().Add(deviceTTL)
	if err := s.store.CreateDeviceCode(ctx, code, userCode, expires); err != nil {
		return DeviceStart{}, err
	}
	return DeviceStart{
		DeviceCode:      code,
		UserCode:        userCode,
		VerificationURI: s.loginURL() + "?device=" + code,
		ExpiresIn:       int(deviceTTL.Seconds()),
		Interval:        2,
	}, nil
}

// PollDevice 供脚本轮询；token 只会返回一次。
func (s *Service) PollDevice(ctx context.Context, deviceCode string) (PollResult, error) {
	record, err := s.store.GetDeviceCode(ctx, deviceCode)
	if err != nil {
		return PollResult{}, err
	}
	if record == nil {
		return PollResult{Status: "unknown"}, nil
	}
	if record.Status == "approved" && record.TokenPlain != nil {
		expires := time.Time{}
		if record.TokenExpiresAt != nil {
			expires = *record.TokenExpiresAt
		}
		result := PollResult{Status: "approved", Token: *record.TokenPlain, ExpiresAt: expires}
		if record.UserID != nil {
			if info, lookupErr := s.store.UserInfo(ctx, *record.UserID); lookupErr == nil && info != nil {
				result.User = &UserInfo{Name: info.Name, Dept: info.Dept}
			}
		}
		_ = s.store.ConsumeDeviceCode(ctx, deviceCode)
		return result, nil
	}
	if time.Now().After(record.ExpiresAt) {
		return PollResult{Status: "expired"}, nil
	}
	return PollResult{Status: "pending"}, nil
}

// Exchange 用扫码得到的 authCode 完成登录，并把令牌绑定到设备码。
// 返回用户信息、令牌明文与过期时间（令牌只用于下发 Cookie / 设备码，服务端只存哈希）。
// 开启 NWBD_WS_OA_ENABLED 时，扫码拿到的 dingtalk userid 先经总体 identity/resolve 解析并校验研发部，
// 建会话 30 天；关闭时保持原有本地钉钉登录逻辑。
func (s *Service) Exchange(ctx context.Context, authCode, deviceCode string) (*store.AuthUser, string, time.Time, error) {
	loginUser, err := s.client.ExchangeUserCode(ctx, authCode)
	if err != nil {
		return nil, "", time.Time{}, err
	}

	var user store.Person
	ttl := s.TokenTTL()
	source := "dingtalk"
	label := "login"
	if s.cfg.OAEnabled {
		if s.oa == nil {
			return nil, "", time.Time{}, &UserError{Status: 503, Code: "OA_UNAVAILABLE", Message: oaUnavailableMessage}
		}
		user, err = s.loginViaOA(ctx, loginUser)
		if err != nil {
			return nil, "", time.Time{}, err
		}
		ttl = s.cfg.OADingTalkSessionTTL()
	} else {
		user, err = s.store.SyncPersonOnLogin(ctx, store.Person{
			ID:             store.NewID(),
			DingTalkUserID: loginUser.UserID,
			UnionID:        loginUser.UnionID,
			Name:           loginUser.Name,
			Title:          loginUser.Title,
			Dept:           loginUser.Dept,
			JobType:        domain.JobTypeForTitle(loginUser.Title),
			Status:         "在职",
		})
		if err != nil {
			return nil, "", time.Time{}, err
		}
	}

	token, expiresAt, tokenHash, err := s.issueTokenWithTTL(ttl)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if err := s.store.InsertTokenWithSource(ctx, store.NewID(), user.ID, label, source, tokenHash, expiresAt); err != nil {
		return nil, "", time.Time{}, err
	}

	if deviceCode != "" {
		if err := s.store.ApproveDeviceCode(ctx, deviceCode, user.ID, token, expiresAt); err != nil {
			s.log.Warn("绑定设备码失败", "error", err)
		}
	}

	s.log.Info("用户登录成功", "user", user.Name, "user_id", user.ID, "source", source)
	return &user, token, expiresAt, nil
}

// IssueForUser 为指定用户签发一个令牌（用于「切换用户」）。
// IssueDeviceToken 为本地执行端（nwai）签发设备 token。
// 与网页登录使用同一套权限，但 token 带设备标签，方便单独吊销。
func (s *Service) IssueDeviceToken(ctx context.Context, userID, label string) (*store.Person, string, error) {
	user, err := s.store.GetPerson(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if user == nil {
		return nil, "", errors.New("user not found")
	}
	if user.Status != "在职" {
		return nil, "", errors.New("user is not active")
	}
	if strings.TrimSpace(label) == "" {
		label = "nwai"
	}
	token, expiresAt, tokenHash, err := s.issueToken()
	if err != nil {
		return nil, "", err
	}
	if err := s.store.InsertToken(ctx, store.NewID(), user.ID, label, tokenHash, expiresAt); err != nil {
		return nil, "", err
	}
	s.log.Info("device token issued", "user", user.Name, "label", label)
	return user, token, nil
}

func (s *Service) IssueForUser(ctx context.Context, userID string) (*store.Person, string, error) {
	user, err := s.store.GetPerson(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	if user == nil {
		return nil, "", errors.New("用户不存在")
	}
	if user.Status != "在职" {
		return nil, "", errors.New("该用户已离职，不能切换")
	}
	if user.DingTalkUserID == "" {
		return nil, "", errors.New("只能切换到钉钉通讯录里的真实用户")
	}

	token, expiresAt, tokenHash, err := s.issueToken()
	if err != nil {
		return nil, "", err
	}
	if err := s.store.InsertTokenWithSource(ctx, store.NewID(), user.ID, "switch", "switch", tokenHash, expiresAt); err != nil {
		return nil, "", err
	}
	s.log.Info("切换用户", "user", user.Name, "user_id", user.ID)
	return user, token, nil
}

// Authenticate 校验 Bearer token。
func (s *Service) Authenticate(ctx context.Context, token string) (*store.TokenInfo, error) {
	token = strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
	if token == "" {
		return nil, errors.New("缺少令牌")
	}
	info, err := s.store.FindToken(ctx, store.HashToken(token))
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, errors.New("令牌无效或已过期")
	}
	s.store.TouchToken(ctx, info.TokenID)
	return info, nil
}

// Logout 吊销当前令牌。
func (s *Service) Logout(ctx context.Context, token string) error {
	token = strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
	if token == "" {
		return nil
	}
	info, err := s.store.FindToken(ctx, store.HashToken(token))
	if err != nil || info == nil {
		return nil
	}
	return s.store.RevokeToken(ctx, info.TokenID)
}

// TokenTTL 返回令牌有效期。
func (s *Service) TokenTTL() time.Duration {
	days := s.cfg.TokenTTLDays
	if days <= 0 {
		days = 30
	}
	return time.Duration(days) * 24 * time.Hour
}

// LoginURL 返回前端登录页地址。
func (s *Service) LoginURL() string { return s.loginURL() }

func (s *Service) loginURL() string {
	base := s.cfg.PublicBaseURL
	if base == "" {
		base = "http://127.0.0.1:8090"
	}
	return strings.TrimRight(base, "/") + "/login"
}

func (s *Service) issueToken() (string, time.Time, string, error) {
	return s.issueTokenWithTTL(s.TokenTTL())
}

func (s *Service) issueTokenWithTTL(ttl time.Duration) (string, time.Time, string, error) {
	if ttl <= 0 {
		ttl = s.TokenTTL()
	}
	raw, err := randomToken(32)
	if err != nil {
		return "", time.Time{}, "", err
	}
	token := "nwbdws_" + raw
	return token, time.Now().Add(ttl), store.HashToken(token), nil
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func randomCode(n int) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

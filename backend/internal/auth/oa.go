package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"nwbd-dev-workstation/internal/dingtalk"
	"nwbd-dev-workstation/internal/domain"
	"nwbd-dev-workstation/internal/oa"
	"nwbd-dev-workstation/internal/store"
)

const (
	oaUnavailableMessage = "总体工作台服务暂不可用，请稍后重试"
	oaConflictMessage    = "总体身份冲突：该总体身份已绑定其他本地账号，请联系管理员人工处理（系统不会自动合并或改绑账号）"
)

// UserError 是可安全展示给用户的登录/回跳错误（含 HTTP 语义状态与 traceId）。
type UserError struct {
	Status  int
	Code    string
	Message string
	TraceID string
}

func (e *UserError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// AsUserError 提取可展示的用户错误。
func AsUserError(err error) (*UserError, bool) {
	var target *UserError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

func (s *Service) oaWorkspace() string {
	ws := strings.TrimSpace(s.cfg.OAWorkspace)
	if ws == "" {
		ws = oa.DefaultWorkspace
	}
	return ws
}

func mapOAError(err error, fallback string) error {
	if err == nil {
		return nil
	}
	if userErr, ok := AsUserError(err); ok {
		return userErr
	}
	apiErr, ok := oa.AsAPIError(err)
	if !ok {
		return &UserError{Status: 503, Code: "OA_UNAVAILABLE", Message: fallback}
	}
	status := apiErr.EffectiveStatus()
	msg := strings.TrimSpace(apiErr.Message)
	if apiErr.Network || apiErr.Timeout || apiErr.Malformed || status == 0 || status >= 500 {
		return &UserError{Status: 503, Code: "OA_UNAVAILABLE", Message: fallback, TraceID: apiErr.TraceID}
	}
	if msg == "" {
		msg = fallback
	}
	return &UserError{Status: status, Code: fmt.Sprintf("OA_%d", status), Message: msg, TraceID: apiErr.TraceID}
}

// identityCapabilitiesJSON 序列化登录快照。
func identityCapabilitiesJSON(identity *oa.SsoIdentityVo) []byte {
	if identity == nil || identity.Capabilities == nil {
		return []byte("[]")
	}
	raw, err := json.Marshal(identity.Capabilities)
	if err != nil {
		return []byte("[]")
	}
	return raw
}

func (s *Service) linkOAIdentity(ctx context.Context, identity *oa.SsoIdentityVo, dingtalkID, jobType string) (store.Person, error) {
	user, err := s.store.LinkOrCreateOAUser(ctx, store.OAIdentityInput{
		StaffID:          strings.TrimSpace(identity.StaffID),
		Name:             strings.TrimSpace(identity.Name),
		Dept:             strings.TrimSpace(identity.DeptID),
		SubUnitID:        identity.SubUnit(),
		RoleIDs:          identity.RoleIDs,
		CapabilitiesJSON: identityCapabilitiesJSON(identity),
		DingtalkUserID:   strings.TrimSpace(dingtalkID),
		JobType:          jobType,
	})
	if err != nil {
		if errors.Is(err, store.ErrOAIdentityConflict) {
			s.log.Warn("总体身份与本地账号冲突，拒绝登录", "staff_id", strings.TrimSpace(identity.StaffID),
				"detail", store.OAUserErrorText(err))
			return store.Person{}, &UserError{Status: 403, Code: "OA_IDENTITY_CONFLICT", Message: oaConflictMessage}
		}
		return store.Person{}, err
	}
	return user, nil
}

// loginViaOA 处理钉钉扫码后的总体 identity/resolve 与研发部校验。
func (s *Service) loginViaOA(ctx context.Context, loginUser *dingtalk.LoginUser) (store.Person, error) {
	// 保存入参，兼容 dingtalk.LoginUser 类型。
	if loginUser == nil {
		return store.Person{}, &UserError{Status: 400, Code: "OA_BAD_LOGIN", Message: "钉钉登录信息缺失"}
	}
	identity, err := s.oa.IdentityResolve(ctx, loginUser.UserID)
	if err != nil {
		return store.Person{}, mapOAError(err, oaUnavailableMessage)
	}
	if identity == nil || strings.TrimSpace(identity.StaffID) == "" {
		return store.Person{}, &UserError{Status: 403, Code: "OA_BAD_IDENTITY", Message: "总体身份信息不完整，拒绝登录"}
	}
	if workspace := strings.TrimSpace(identity.Workspace); workspace != s.oaWorkspace() {
		return store.Person{}, &UserError{Status: 403, Code: "OA_WORKSPACE_MISMATCH", Message: "总体工作台标识不一致，拒绝登录"}
	}
	if strings.TrimSpace(identity.DeptID) != store.OADeptName {
		display := strings.TrimSpace(identity.DeptID)
		if display == "" {
			display = "未知部门"
		}
		return store.Person{}, &UserError{
			Status:  403,
			Code:    "OA_DEPT_FORBIDDEN",
			Message: "仅研发部人员可以登录本工作台（当前部门：" + display + "）",
		}
	}
	dingID := identity.DingtalkID()
	if dingID == "" {
		// 总体档案未绑定钉钉时，本地仍使用本次扫码得到的 userid 作为本地绑定。
		dingID = strings.TrimSpace(loginUser.UserID)
		s.log.Info("总体档案未绑定钉钉 userid，使用扫码 userid 本地回填", "staff_id", identity.StaffID)
	}
	user, err := s.linkOAIdentity(ctx, identity, dingID, domain.JobTypeForTitle(loginUser.Title))
	if err != nil {
		return store.Person{}, err
	}
	return user, nil
}

// SSOExchange 消费总体正向票据，校验工作台并建立本地 2 小时 SSO 会话。
func (s *Service) SSOExchange(ctx context.Context, ticket string) (*store.AuthUser, string, time.Time, error) {
	if !s.cfg.OAEnabled || s.oa == nil {
		return nil, "", time.Time{}, &UserError{Status: 400, Code: "OA_DISABLED", Message: "未启用总体工作台单点登录"}
	}
	ticket = strings.TrimSpace(ticket)
	if ticket == "" {
		return nil, "", time.Time{}, &UserError{Status: 400, Code: "INVALID_REQUEST", Message: "缺少免登票据 ticket"}
	}
	identity, err := s.oa.Exchange(ctx, ticket)
	if err != nil {
		return nil, "", time.Time{}, mapOAError(err, oaUnavailableMessage)
	}
	if identity == nil || strings.TrimSpace(identity.StaffID) == "" {
		return nil, "", time.Time{}, &UserError{Status: 403, Code: "OA_BAD_IDENTITY", Message: "总体身份信息不完整，拒绝登录"}
	}
	if workspace := strings.TrimSpace(identity.Workspace); workspace != s.oaWorkspace() {
		return nil, "", time.Time{}, &UserError{Status: 403, Code: "OA_WORKSPACE_MISMATCH", Message: "总体工作台标识不一致，拒绝登录"}
	}
	user, err := s.linkOAIdentity(ctx, identity, identity.DingtalkID(), "其他")
	if err != nil {
		return nil, "", time.Time{}, err
	}
	token, expiresAt, tokenHash, err := s.issueTokenWithTTL(s.cfg.OASSOSessionTTL())
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if err := s.store.InsertTokenWithSource(ctx, store.NewID(), user.ID, "sso", "sso", tokenHash, expiresAt); err != nil {
		return nil, "", time.Time{}, err
	}
	s.log.Info("总体 SSO 登录成功", "user", user.Name, "user_id", user.ID, "staff_id", user.StaffID)
	return &user, token, expiresAt, nil
}

// OAReturn 为当前会话用户领取回跳总体的反向票。
func (s *Service) OAReturn(ctx context.Context, staffID string) (*oa.SsoTicketVo, error) {
	if !s.cfg.OAEnabled || s.oa == nil {
		return nil, &UserError{Status: 400, Code: "OA_DISABLED", Message: "未启用总体工作台对接"}
	}
	staffID = strings.TrimSpace(staffID)
	if staffID == "" {
		return nil, &UserError{Status: 400, Code: "OA_STAFF_MISSING", Message: "当前账号未绑定总体身份（staffId），无法回到总体"}
	}
	ticket, err := s.oa.IssueTicket(ctx, staffID)
	if err != nil {
		return nil, mapOAError(err, oaUnavailableMessage)
	}
	if ticket == nil || strings.TrimSpace(ticket.TargetURL) == "" {
		return nil, &UserError{Status: 503, Code: "OA_BAD_TICKET", Message: "总体工作台未返回有效回跳地址"}
	}
	s.log.Info("已领取回跳总体票据", "staff_id", staffID, "workspace", ticket.Workspace,
		"expires_at", ticket.ExpiresAt)
	return ticket, nil
}

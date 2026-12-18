package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuthUser 是登录后的用户，等于人员档案。
type AuthUser = Person

// TokenInfo 是校验通过的令牌信息。
type TokenInfo struct {
	TokenID   string
	User      Person
	Source    string
	ExpiresAt time.Time
}

// HashToken 返回 token 的 SHA-256 十六进制摘要。
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// UpsertUser 按钉钉 userId 写入或更新用户（不含岗位字段，保留给开发登录）。
func (s *Store) UpsertUser(ctx context.Context, u Person) (Person, error) {
	return s.SyncPersonOnLogin(ctx, u)
}

// InsertToken 写入令牌（只存哈希），来源默认 login。
func (s *Store) InsertToken(ctx context.Context, id, userID, label, tokenHash string, expiresAt time.Time) error {
	return s.InsertTokenWithSource(ctx, id, userID, label, "login", tokenHash, expiresAt)
}

// InsertTokenWithSource 写入令牌并记录会话来源（sso / dingtalk / login / switch / nwai）。
func (s *Store) InsertTokenWithSource(ctx context.Context, id, userID, label, source, tokenHash string, expiresAt time.Time) error {
	if source == "" {
		source = "login"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO auth_token (id, user_id, label, source, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		id, userID, label, source, tokenHash, expiresAt,
	)
	return err
}

// UserInfo 按主键取用户。
func (s *Store) UserInfo(ctx context.Context, id string) (*Person, error) {
	return s.GetPerson(ctx, id)
}

// FindToken 按哈希取有效令牌与用户（离职用户令牌立即失效）。
func (s *Store) FindToken(ctx context.Context, tokenHash string) (*TokenInfo, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT t.id, t.expires_at, COALESCE(t.source, 'login'), `+personColumnListU+`
		FROM auth_token t
		JOIN app_user u ON u.id = t.user_id
		WHERE t.token_hash = $1 AND t.revoked_at IS NULL AND t.expires_at > now()
		  AND u.status = '在职'`,
		tokenHash,
	)
	var info TokenInfo
	if err := row.Scan(
		&info.TokenID, &info.ExpiresAt, &info.Source,
		&info.User.ID, &info.User.DingTalkUserID, &info.User.UnionID, &info.User.Name, &info.User.Title,
		&info.User.Dept, &info.User.Role, &info.User.JobType, &info.User.Level, &info.User.EmployeeNo,
		&info.User.Status, &info.User.DeptID, &info.User.Avatar, &info.User.UIPerms,
		&info.User.LastLoginAt, &info.User.CreatedAt,
		&info.User.StaffID, &info.User.SubUnitID, &info.User.RoleIDs, &info.User.OACapabilities, &info.User.OASyncedAt,
	); err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &info, nil
}

// TouchToken 更新最后使用时间（失败不影响请求）。
func (s *Store) TouchToken(ctx context.Context, tokenID string) {
	_, _ = s.pool.Exec(ctx, "UPDATE auth_token SET last_used_at = now() WHERE id = $1", tokenID)
}

// RevokeToken 吊销令牌。
func (s *Store) RevokeToken(ctx context.Context, tokenID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE auth_token SET revoked_at = now() WHERE id = $1", tokenID)
	return err
}

// DeviceCode 是 CLI 登录流程中的设备码。
type DeviceCode struct {
	DeviceCode     string
	UserCode       string
	Status         string
	UserID         *string
	TokenPlain     *string
	TokenExpiresAt *time.Time
	ExpiresAt      time.Time
}

// CreateDeviceCode 生成设备码。
func (s *Store) CreateDeviceCode(ctx context.Context, code, userCode string, expiresAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO device_code (device_code, user_code, expires_at) VALUES ($1, $2, $3)`,
		code, userCode, expiresAt)
	return err
}

// GetDeviceCode 读取设备码。
func (s *Store) GetDeviceCode(ctx context.Context, code string) (*DeviceCode, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT device_code, user_code, status, user_id, token_plain, token_expires_at, expires_at
		FROM device_code WHERE device_code = $1`, code)
	var d DeviceCode
	err := row.Scan(&d.DeviceCode, &d.UserCode, &d.Status, &d.UserID, &d.TokenPlain, &d.TokenExpiresAt, &d.ExpiresAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// ApproveDeviceCode 扫码完成后绑定用户与令牌。
func (s *Store) ApproveDeviceCode(ctx context.Context, code, userID, tokenPlain string, tokenExpiresAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE device_code
		SET status = 'approved', user_id = $2, token_plain = $3, token_expires_at = $4
		WHERE device_code = $1 AND status = 'pending'`,
		code, userID, tokenPlain, tokenExpiresAt)
	return err
}

// ConsumeDeviceCode 脚本取走 token 后清空明文。
func (s *Store) ConsumeDeviceCode(ctx context.Context, code string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE device_code SET token_plain = NULL, consumed_at = now() WHERE device_code = $1`, code)
	return err
}

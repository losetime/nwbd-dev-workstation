package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// NwaiAuthCode 是 nwai 本地执行端的一次性授权码。
type NwaiAuthCode struct {
	ID            string
	UserID        string
	DeviceName    string
	CodeChallenge string
	RedirectURI   string
	ExpiresAt     time.Time
	UsedAt        *time.Time
	CreatedAt     time.Time
}

// HashNwaiCode 计算授权码/校验码的 sha256 十六进制。
func HashNwaiCode(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// NewNwaiCode 生成一个随机授权码（URL 安全）。
func NewNwaiCode() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// CreateNwaiAuthCode 创建一次性授权码，返回明文 code（只存哈希）。
func (s *Store) CreateNwaiAuthCode(
	ctx context.Context, userID, deviceName, codeChallenge, redirectURI string, ttl time.Duration,
) (string, error) {
	code, err := NewNwaiCode()
	if err != nil {
		return "", err
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO nwai_auth_code
			(id, code_hash, user_id, device_name, code_challenge, redirect_uri, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		NewID(), HashNwaiCode(code), userID, deviceName, codeChallenge, redirectURI, time.Now().Add(ttl))
	if err != nil {
		return "", err
	}
	return code, nil
}

// ConsumeNwaiAuthCode 校验并消费授权码；已用/过期返回 nil。
func (s *Store) ConsumeNwaiAuthCode(ctx context.Context, code string) (*NwaiAuthCode, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var item NwaiAuthCode
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, device_name, code_challenge, redirect_uri, expires_at, used_at, created_at
		FROM nwai_auth_code WHERE code_hash = $1 FOR UPDATE`, HashNwaiCode(code)).
		Scan(&item.ID, &item.UserID, &item.DeviceName, &item.CodeChallenge, &item.RedirectURI,
			&item.ExpiresAt, &item.UsedAt, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if item.UsedAt != nil || time.Now().After(item.ExpiresAt) {
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE nwai_auth_code SET used_at = now() WHERE id = $1`, item.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &item, nil
}

// CleanupNwaiAuthCodes 清理过期授权码。
func (s *Store) CleanupNwaiAuthCodes(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM nwai_auth_code WHERE expires_at < now() - interval '1 day'`)
	return err
}

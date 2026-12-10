// Package preview 生成 kkFileView 预览用的短时签名直链。
//
// kkFileView 在服务端主动 GET 文件地址，所以文件必须有一个免登录、短期有效的直链；
// 本包只负责签名与校验，取文件仍由 API 的受控处理器完成。
package preview

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// 支持的文件来源。
const (
	KindArtifact = "artifact" // 任务产出
	KindPlan     = "plan"     // 项目策划书
	KindTemplate = "template" // 任务类型模板
)

// Claims 是签名票据里携带的信息。
type Claims struct {
	Kind string `json:"k"`
	ID   string `json:"i"`
	Name string `json:"n,omitempty"`
	Exp  int64  `json:"e"`
}

// Signer 用 HMAC-SHA256 签发/校验票据。
type Signer struct {
	secret []byte
	ttl    time.Duration
}

// NewSigner 构造签名器；secret 为空时随机生成（重启后旧票据失效，只影响预览）。
func NewSigner(secret string, ttl time.Duration) *Signer {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if strings.TrimSpace(secret) == "" {
		secret = randomSecret()
	}
	return &Signer{secret: []byte(secret), ttl: ttl}
}

// TTL 返回票据有效期。
func (s *Signer) TTL() time.Duration { return s.ttl }

// Sign 生成 `<payload>.<signature>` 形式的票据。
func (s *Signer) Sign(kind, id, name string) string {
	claims := Claims{Kind: kind, ID: id, Name: name, Exp: time.Now().Add(s.ttl).Unix()}
	raw, _ := json.Marshal(claims)
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + s.mac(body)
}

// Verify 校验票据并返回内容。
func (s *Signer) Verify(ticket string) (*Claims, error) {
	i := strings.LastIndex(ticket, ".")
	if i <= 0 || i == len(ticket)-1 {
		return nil, errors.New("票据格式不正确")
	}
	body, sig := ticket[:i], ticket[i+1:]
	if !hmac.Equal([]byte(sig), []byte(s.mac(body))) {
		return nil, errors.New("票据签名不正确")
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, errors.New("票据内容无法解析")
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, errors.New("票据内容无法解析")
	}
	if claims.Exp < time.Now().Unix() {
		return nil, errors.New("预览链接已过期")
	}
	if claims.Kind == "" || claims.ID == "" {
		return nil, errors.New("票据缺少文件标识")
	}
	return &claims, nil
}

func (s *Signer) mac(body string) string {
	h := hmac.New(sha256.New, s.secret)
	_, _ = h.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func randomSecret() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().String()))
	}
	return hex.EncodeToString(buf)
}

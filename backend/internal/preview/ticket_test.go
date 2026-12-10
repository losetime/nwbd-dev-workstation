package preview

import (
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	s := NewSigner("test-secret", time.Minute)
	ticket := s.Sign(KindArtifact, "art_123", "需求文档.docx")

	claims, err := s.Verify(ticket)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if claims.Kind != KindArtifact || claims.ID != "art_123" || claims.Name != "需求文档.docx" {
		t.Fatalf("claims = %+v", claims)
	}
	if time.Now().Unix() > claims.Exp {
		t.Fatal("票据应未过期")
	}
}

func TestVerifyTampered(t *testing.T) {
	s := NewSigner("test-secret", time.Minute)
	ticket := s.Sign(KindPlan, "proj_1", "a.docx")

	// 改内容
	if _, err := s.Verify(ticket + "x"); err == nil {
		t.Fatal("篡改后的票据应校验失败")
	}
	// 换签名
	bad := ticket[:len(ticket)-2] + "zz"
	if _, err := s.Verify(bad); err == nil {
		t.Fatal("错误签名应校验失败")
	}
}

func TestVerifyExpired(t *testing.T) {
	s := &Signer{secret: []byte("test-secret"), ttl: -time.Minute}
	ticket := s.Sign(KindTemplate, "task_1", "t.docx")
	if _, err := s.Verify(ticket); err == nil {
		t.Fatal("过期票据应校验失败")
	}
}

package productionresult

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, AppID: "wb-rd-inbound-dev", AppSecret: "rd-inbound-dev-secret"})
}

func TestSendResultAgree(t *testing.T) {
	var got map[string]string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/xjbj/rd-result" {
			t.Errorf("路径=%s", r.URL.Path)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type=%s", r.Header.Get("Content-Type"))
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("请求体不是 JSON: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"eventId":"cmp-XJ-2026-0001-r1","decision":"agree","status":"CONFIRMED","duplicate":false,"message":"已同意，生产部将据此生成合同"}}`))
	})

	result, err := client.SendResult(context.Background(), "cmp-XJ-2026-0001-r1", DecisionAgree, "")
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if result.Status != "CONFIRMED" || result.Duplicate {
		t.Errorf("result=%+v", result)
	}
	if got["appId"] != "wb-rd-inbound-dev" || got["appSecret"] != "rd-inbound-dev-secret" {
		t.Errorf("凭据没带上: %+v", got)
	}
	if got["eventId"] != "cmp-XJ-2026-0001-r1" || got["decision"] != "agree" {
		t.Errorf("eventId/decision=%+v", got)
	}
	if _, has := got["note"]; has {
		t.Errorf("agree 不应带 note: %+v", got)
	}
}

func TestSendResultOpinionWithNote(t *testing.T) {
	var got map[string]string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"eventId":"e1","decision":"opinion","status":"INQUIRING","duplicate":false}}`))
	})

	_, err := client.SendResult(context.Background(), " e1 ", "OPINION", "  硬盘改用企业级  ")
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if got["decision"] != "opinion" || got["note"] != "硬盘改用企业级" {
		t.Errorf("decision/note=%+v", got)
	}
	if got["eventId"] != "e1" {
		t.Errorf("eventId 应去空格: %q", got["eventId"])
	}
}

func TestSendResultDuplicateIsSuccess(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"eventId":"e1","decision":"agree","status":"CONFIRMED","duplicate":true,"message":"该比价已确认，无需重复处理"}}`))
	})
	result, err := client.SendResult(context.Background(), "e1", DecisionAgree, "")
	if err != nil {
		t.Fatalf("duplicate 也应视为成功: %v", err)
	}
	if !result.Duplicate {
		t.Errorf("duplicate=%v", result.Duplicate)
	}
}

func TestSendResultBusinessError(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantCode   int
		wantStatus int
	}{
		{"eventId 不存在", 400, `{"code":1313,"message":"未找到该 eventId 对应的比价","data":null}`, 1313, 400},
		{"凭据错误", 401, `{"code":401,"message":"appId/appSecret 不匹配","data":null}`, 401, 401},
		{"对方未配凭据", 503, `{"code":1312,"message":"比价回传入站凭据未配置","data":null}`, 1312, 503},
		{"状态不符", 400, `{"code":1311,"message":"当前状态不能回传比价结果","data":null}`, 1311, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			_, err := client.SendResult(context.Background(), "e1", DecisionAgree, "")
			if err == nil {
				t.Fatal("应当报错")
			}
			var pe *Error
			if !errors.As(err, &pe) {
				t.Fatalf("错误类型=%T: %v", err, err)
			}
			if pe.Code != tc.wantCode || pe.HTTPStatus != tc.wantStatus {
				t.Errorf("code=%d status=%d，期望 %d/%d", pe.Code, pe.HTTPStatus, tc.wantCode, tc.wantStatus)
			}
			if pe.Message == "" {
				t.Error("错误信息不能为空")
			}
		})
	}
}

func TestSendResultNumericCodeAsString(t *testing.T) {
	// code 被包成字符串时也要能识别
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"0","message":"ok","data":{"eventId":"e1","status":"CONFIRMED"}}`))
	})
	if _, err := client.SendResult(context.Background(), "e1", DecisionAgree, ""); err != nil {
		t.Fatalf("字符串 code=0 应成功: %v", err)
	}
}

func TestSendResultNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	client := New(Config{BaseURL: srv.URL, AppID: "a", AppSecret: "b", Timeout: 50 * time.Millisecond})
	srv.Close() // 立刻关闭，制造连接失败

	_, err := client.SendResult(context.Background(), "e1", DecisionAgree, "")
	if err == nil {
		t.Fatal("应当报错")
	}
	if !strings.Contains(err.Error(), "网络错误") {
		t.Errorf("错误=%v", err)
	}
	var pe *Error
	if errors.As(err, &pe) {
		t.Errorf("网络错误不应是业务错误: %+v", pe)
	}
}

func TestSendResultNotConfigured(t *testing.T) {
	c := New(Config{})
	if c.Enabled() {
		t.Fatal("空配置不应启用")
	}
	_, err := c.SendResult(context.Background(), "e1", DecisionAgree, "")
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != 1312 {
		t.Fatalf("未配置应返回 1312: %v", err)
	}
}

func TestSendResultValidation(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("参数不合法时不应发请求")
	})
	if _, err := client.SendResult(context.Background(), "  ", DecisionAgree, ""); err == nil {
		t.Error("缺 eventId 应报错")
	}
	if _, err := client.SendResult(context.Background(), "e1", "yes", ""); err == nil {
		t.Error("非法 decision 应报错")
	}
	if _, err := client.SendResult(context.Background(), "e1", DecisionOpinion, "   "); err == nil {
		t.Error("opinion 缺 note 应报错")
	}
}

func TestTrimNote(t *testing.T) {
	long := strings.Repeat("项", noteMaxLen+500)
	got := trimNote(long)
	if len([]rune(got)) != noteMaxLen {
		t.Errorf("截断后长度=%d，期望 %d", len([]rune(got)), noteMaxLen)
	}
	if strings.ContainsRune(got, '�') {
		t.Error("截断不应产生替换字符（乱码）")
	}
	if got2 := trimNote("  短意见  "); got2 != "短意见" {
		t.Errorf("trimNote=%q", got2)
	}
}

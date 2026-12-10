package dingtalk

import "testing"

func TestIsTokenInvalid(t *testing.T) {
	cases := []struct {
		name string
		code int
		msg  string
		want bool
	}{
		{"旧版 40014", 40014, "不合法的access_token", true},
		{"errcode 88 包裹 40014", 88, "ding talk error[subcode=40014,submsg=不合法的access_token]", true},
		{"errcode 88 包裹 40001", 88, "ding talk error[subcode=40001,submsg=access_token is invalid]", true},
		{"errcode 88 新接口鉴权失败", 88, "InvalidAuthentication: 不合法的access_token", true},
		{"用户不存在", 60121, "找不到该用户", false},
		{"无权限", 88, "ding talk error[subcode=60011,submsg=没有调用该接口的权限]", false},
		{"成功", 0, "ok", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTokenInvalid(tc.code, tc.msg); got != tc.want {
				t.Fatalf("isTokenInvalid(%d, %q) = %v, want %v", tc.code, tc.msg, got, tc.want)
			}
		})
	}
}

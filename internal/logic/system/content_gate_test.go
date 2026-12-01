package system

import "testing"

func TestIsContentGateFailure(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    bool
	}{
		{
			// 线上原始错误经 clientVisibleErrorBody 包装后形如
			// error: code=11128 msg="Illegal API invocation from an unapproved channel"
			name:    "workbuddy 11128 错误前缀",
			message: `error: code=11128 msg="Illegal API invocation from an unapproved channel"`,
			want:    true,
		},
		{
			name:    "workbuddy 11128 JSON 体",
			message: `{"code":11128,"msg":"Illegal API invocation from an unapproved channel"}`,
			want:    true,
		},
		{
			name:    "workbuddy 11128 带空格 JSON 体",
			message: `{"code": 11128, "msg": "Illegal API invocation from an unapproved channel"}`,
			want:    true,
		},
		{
			name:    "仅英文说明也识别为门禁",
			message: "Illegal API invocation from an unapproved channel",
			want:    true,
		},
		{
			name:    "上游中文提示",
			message: "请求被拦截，请重新发送",
			want:    true,
		},
		{
			// 401 是真正的密钥失效，必须继续扣分并进入隔离流程。
			name:    "密钥失效不算门禁",
			message: "unauthorized: 401 invalid api key",
			want:    false,
		},
		{
			name:    "限流不算门禁",
			message: "rate limited, please retry later",
			want:    false,
		},
		{
			name:    "余额不足不算门禁",
			message: "insufficient quota",
			want:    false,
		},
		{
			name:    "空信息",
			message: "",
			want:    false,
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := IsContentGateFailure(item.message); got != item.want {
				t.Fatalf("IsContentGateFailure(%q) = %v, want %v", item.message, got, item.want)
			}
		})
	}
}

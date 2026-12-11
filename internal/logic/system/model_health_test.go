package system

import (
	"testing"
	"time"
)

func TestModelHealthRelaySuccessByLatency(t *testing.T) {
	cases := []struct {
		name    string
		latency time.Duration
		want    int
	}{
		{name: "极快", latency: 500 * time.Millisecond, want: 5},
		{name: "较快", latency: 2 * time.Second, want: 4},
		{name: "正常", latency: 8 * time.Second, want: 3},
		{name: "较慢", latency: 20 * time.Second, want: 2},
		{name: "很慢", latency: 45 * time.Second, want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ModelHealthRelaySuccessByLatency(tc.latency); got != tc.want {
				t.Fatalf("ModelHealthRelaySuccessByLatency(%s) = %d, want %d", tc.latency, got, tc.want)
			}
		})
	}
}

func TestIsAccountLevelFailure(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    bool
	}{
		{name: "余额不足", message: "Insufficient account balance", want: true},
		{name: "配额用尽", message: "You exceeded your current quota", want: true},
		{name: "组织停用", message: "This organization has been disabled.", want: true},
		{name: "令牌无效", message: "无效的令牌（请求头已经携带令牌）", want: true},
		{name: "无效API密钥", message: "Incorrect API key provided", want: true},
		{name: "余额不足英文变体", message: "Error: Insufficient balance, please recharge", want: true},
		{name: "配额耗尽变体", message: "quota exhausted for this token", want: true},
		{name: "额度已用尽", message: "该令牌额度已用尽，请充值后重试", want: true},
		{name: "欠费提示", message: "账户已欠费，请及时充值", want: true},
		{name: "普通模型错误", message: "model not found for this endpoint", want: false},
		{name: "上游超时", message: "context deadline exceeded", want: false},
		{name: "服务器错误", message: "500 Internal Server Error", want: false},
		{name: "空消息", message: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAccountLevelFailure(tc.message); got != tc.want {
				t.Fatalf("IsAccountLevelFailure(%q) = %v, want %v", tc.message, got, tc.want)
			}
		})
	}
}

func TestMatchesAutoDisableSkipsHealthyModelScenario(t *testing.T) {
	// 确认普通失败在关闭自动禁用时完全不触发。
	settings := DefaultResilienceSettings()
	settings.AutoDisableEnabled = false
	input := AutoDisableInput{ChannelModelID: 1, Status: 502, Message: "bad gateway"}
	if IsAutoDisableMatch(settings, input) {
		t.Fatal("auto disable disabled should never match")
	}
}

// 回归：响应已向客户端写出内容后失败的场景。这类失败拿不到可判定的状态码
// （上游给出的是流被截断、空闲超时这类中断，典型 502），过去既不进 disableStatusCodes
// 也命中不了关键词，导致对应渠道永远保持满分与最高权重，坏渠道反复被选中。
// 现在要求：它能进入扣分入口，但只走模型维度、扣分更轻、绝不触发渠道/密钥禁用。
func TestMatchesAutoDisableCommittedFailure(t *testing.T) {
	settings := DefaultResilienceSettings()
	input := AutoDisableInput{
		ChannelID:      9,
		ChannelModelID: 188,
		Status:         502,
		Message:        "Backend buffer overflow.",
		Committed:      true,
	}
	if !matchesAutoDisable(settings, input) {
		t.Fatal("committed failure must reach the health scoring entry")
	}

	// 关闭自动禁用时，committed 失败同样不生效。
	settings.AutoDisableEnabled = false
	if IsAutoDisableMatch(settings, input) {
		t.Fatal("auto disable disabled should suppress committed failures too")
	}

	// 同类失败在未写字节时本就走关键词/状态码之外的分支，确认 Committed 才是判据。
	plain := input
	plain.Committed = false
	plain.Message = "Backend buffer overflow."
	if matchesAutoDisable(DefaultResilienceSettings(), plain) {
		t.Fatal("non-committed 502 without keywords must not match")
	}
}

func TestModelHealthFailurePenalty(t *testing.T) {
	cases := []struct {
		name  string
		input ModelDisableInput
		want  int
	}{
		{name: "常规失败", input: ModelDisableInput{Status: 502}, want: ModelHealthFailurePenalty},
		{name: "已写字节后失败", input: ModelDisableInput{Status: 502, Committed: true}, want: ModelHealthCommittedFailurePenalty},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := modelHealthFailurePenalty(tc.input); got != tc.want {
				t.Fatalf("modelHealthFailurePenalty(%+v) = %d, want %d", tc.input, got, tc.want)
			}
		})
	}
	// 已写字节后的失败必须更温和：力度的意义只在于别让零散断流把渠道直接推到禁用。
	if ModelHealthCommittedFailurePenalty >= ModelHealthFailurePenalty {
		t.Fatalf("committed penalty %d must be lighter than regular penalty %d",
			ModelHealthCommittedFailurePenalty, ModelHealthFailurePenalty)
	}
}

func TestIsAuthExpiredFailure(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		message string
		want    bool
	}{
		{"HTTP 401", 401, "401 Unauthorized", true},
		{"HTTP 401 无文案", 401, "", true},
		{"400 令牌过期文案", 400, "token has expired", true},
		{"403 中文令牌无效", 403, "上游返回：令牌已过期，请重新登录", true},
		{"402 余额不足不算过期", 402, "余额不足", false},
		{"429 限流不算过期", 429, "Rate limit exceeded", false},
		{"11128 风控不算过期", 400, `code=11128 msg="request illegal"`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAuthExpiredFailure(tc.status, tc.message); got != tc.want {
				t.Fatalf("IsAuthExpiredFailure(%d, %q) = %v, want %v", tc.status, tc.message, got, tc.want)
			}
		})
	}
}

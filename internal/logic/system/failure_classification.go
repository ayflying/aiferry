package system

import (
	"net/http"
	"strings"
)

// definitiveCredentialFailure 仅对明确失效凭证立即禁用，不将泛化权限/限流文案升级为整把密钥禁用。
func definitiveCredentialFailure(input AutoDisableInput) bool {
	if input.Status == 402 {
		return true
	}
	message := strings.ToLower(input.Message)
	for _, word := range []string{"insufficient account balance", "insufficient balance", "insufficient_quota", "incorrect api key", "invalid api key", "余额不足", "余额耗尽", "账户已欠费", "账号已欠费", "套餐已到期", "套餐已过期"} {
		if strings.Contains(message, word) {
			return true
		}
	}
	return false
}

// authExpiredMarkers 识别上游返回的明确认证/令牌过期或密钥无效文案（全小写）。
// 与 IsAuthExpiredFailure 共用，用于在密钥列表标出「已过期」并驱动 401 凭据级自动禁用。
var authExpiredMarkers = []string{
	"401 unauthorized",
	"incorrect api key",
	"invalid api key",
	"invalid_api_key",
	"token expired",
	"token is expired",
	"token has expired",
	"jwt expired",
	"session expired",
	"invalid token",
	"security token included in the request is invalid",
	"令牌已过期",
	"令牌无效",
	"无效的令牌",
	"访问凭证已过期",
	"无效的访问密钥",
	"登录已过期",
}

// IsAuthExpiredFailure 判断一次上游失败是否明确表示当前账号/令牌已过期或认证失效。
// 覆盖两种常见形态：HTTP 401（如 WorkBuddy 服务端提前吊销会话），或错误文案明确
// 指出令牌过期/密钥无效。429 限流、402 欠费和 11128 风控不会命中此判断。
func IsAuthExpiredFailure(status int, message string) bool {
	if status == http.StatusUnauthorized {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(message))
	if lower == "" {
		return false
	}
	for _, marker := range authExpiredMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// contentGateMarkers 是上游「内容 / 客户端校验」拒绝的特征串（已全小写）。
// 这类失败与密钥本身是否可用无关，只记账、不评分、不禁用。
var contentGateMarkers = []string{
	"code=11128",
	`"code":11128`,
	`"code": 11128`,
	"illegal api invocation from an unapproved channel",
	"请求被拦截，请重新发送",
}

// IsContentGateFailure 判断失败信息是否属于上游内容/客户端门禁拒绝。
func IsContentGateFailure(message string) bool {
	if message == "" {
		return false
	}
	lower := strings.ToLower(message)
	for _, marker := range contentGateMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

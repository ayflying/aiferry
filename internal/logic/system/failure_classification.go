package system

import "strings"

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

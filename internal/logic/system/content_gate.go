package system

import "strings"

// contentGateMarkers 是上游「内容 / 客户端校验」拒绝的特征串。
//
// 这类失败与密钥本身是否可用无关：同一把密钥换一份请求内容或客户端身份就能通过，
// 典型如 WorkBuddy 的 code=11128「Illegal API invocation from an unapproved channel」。
// 若把它计入「模型 × 密钥」健康分，一次批量测试或一波正常流量就会把可用账号全部
// 扣到 0 分隔离（2026-12-01 生产事故：渠道 3 把可用密钥被一次批量门禁全部清零，
// 用户反复测试成功也不加分，最终整个渠道无法使用）。
//
// 因此门禁类失败只记账、不评分、不禁用；请求本身的失败重试策略不受影响。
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
		if strings.Contains(lower, strings.ToLower(marker)) {
			return true
		}
	}
	return false
}

package channel

import (
	"strings"

	"github.com/yunloli/aiferry/internal/logic/channeltype"
)

// populateCredentialLoginView 仅判断凭据能否显式重新登录；不会调用上游。
func (s *sChannel) populateCredentialLoginView(view *CredentialView, adapter string, row credentialRow) {
	switch adapter {
	case channeltype.AdapterLoginCodexDevice:
		_, err := s.decodeCodexLoginTarget(row)
		view.CanRelogin = err == nil
	case channeltype.AdapterLoginAntigravityBridge:
		view.CanRelogin = strings.TrimSpace(row.ApiKeyCipher) != ""
	case channeltype.AdapterLoginExternalLink:
		// 外链登录拿到的是可直接替换的明文令牌，渠道凭据里没有内部封装的账号
		// 身份需要解码，所以任何存留凭据都能原地重新登录刷新。
		view.CanRelogin = strings.TrimSpace(row.ApiKeyCipher) != ""
	}
}

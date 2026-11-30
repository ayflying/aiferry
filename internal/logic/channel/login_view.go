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
	}
}

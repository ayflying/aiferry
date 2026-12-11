package channel

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/yunloli/aiferry/internal/logic/channeltype"
)

func makeTestJWT(exp int64) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"sub":"u1","exp":%d}`, exp)))
	return header + "." + payload + ".sig"
}

func TestPopulateCredentialTokenExpiry(t *testing.T) {
	now := time.Unix(1796976000, 0)

	t.Run("未过期 JWT 记录有效期且不误报过期", func(t *testing.T) {
		var view CredentialView
		future := now.Add(24 * time.Hour).Unix()
		populateCredentialTokenExpiry(&view, channeltype.AdapterLoginExternalLink, makeTestJWT(future), now)
		if view.AuthExpired {
			t.Fatal("future JWT must not be marked authExpired")
		}
		if view.TokenExpiresAt == nil || view.TokenExpiresAt.Unix() != future {
			t.Fatalf("TokenExpiresAt = %v, want %d", view.TokenExpiresAt, future)
		}
	})

	t.Run("已过期 JWT 立即标为已过期", func(t *testing.T) {
		var view CredentialView
		past := now.Add(-time.Minute).Unix()
		populateCredentialTokenExpiry(&view, channeltype.AdapterLoginExternalLink, makeTestJWT(past), now)
		if !view.AuthExpired || view.AuthExpiredAt == nil || view.AuthExpiredAt.Unix() != past {
			t.Fatalf("expired JWT should set authExpired and authExpiredAt: %+v", view)
		}
		if view.AuthExpiredReason == "" {
			t.Fatal("expired JWT must carry a readable reason")
		}
	})

	t.Run("Codex 带 refreshToken 的短期访问令牌不误报过期", func(t *testing.T) {
		var view CredentialView
		raw := encodeCodexCredential(codexCredential{
			AccessToken:  "access",
			RefreshToken: "refresh-token",
			AccountID:    "acct-1",
			ExpiresAt:    now.Add(-time.Minute).Unix(),
		})
		populateCredentialTokenExpiry(&view, channeltype.AdapterLoginCodexDevice, raw, now)
		if view.AuthExpired {
			t.Fatal("Codex credential with refreshToken auto-refreshes and must not be marked expired")
		}
		if view.TokenExpiresAt == nil {
			t.Fatal("TokenExpiresAt should still be populated")
		}
	})

	t.Run("Codex 手动令牌无 refreshToken 到期后标为已过期", func(t *testing.T) {
		var view CredentialView
		past := now.Add(-time.Minute).Unix()
		raw := encodeCodexCredential(codexCredential{
			AccessToken: "access",
			AccountID:   "acct-1",
			ExpiresAt:   past,
		})
		populateCredentialTokenExpiry(&view, channeltype.AdapterLoginCodexDevice, raw, now)
		if !view.AuthExpired || view.AuthExpiredAt == nil || view.AuthExpiredAt.Unix() != past {
			t.Fatalf("manual Codex token past exp must be marked authExpired: %+v", view)
		}
	})

	t.Run("普通 API Key 不误识别为 JWT", func(t *testing.T) {
		var view CredentialView
		populateCredentialTokenExpiry(&view, "", "sk-normal-api-key", now)
		if view.AuthExpired || view.TokenExpiresAt != nil {
			t.Fatalf("plain API key should not produce expiry metadata: %+v", view)
		}
	})
}

func TestPopulateCredentialAutoDisabledExpiry(t *testing.T) {
	at := time.Unix(1796975000, 0)
	status401 := uint(401)
	status402 := uint(402)

	var expiredView CredentialView
	populateCredentialAutoDisabledExpiry(&expiredView, credentialRow{
		AutoDisabledAt:         &at,
		AutoDisabledStatusCode: &status401,
		AutoDisabledReason:     "401 Unauthorized",
	})
	if !expiredView.AuthExpired || expiredView.AuthExpiredAt == nil || !expiredView.AuthExpiredAt.Equal(at) {
		t.Fatalf("401 auto-disabled credential must be marked authExpired: %+v", expiredView)
	}

	var billingView CredentialView
	populateCredentialAutoDisabledExpiry(&billingView, credentialRow{
		AutoDisabledAt:         &at,
		AutoDisabledStatusCode: &status402,
		AutoDisabledReason:     "余额不足",
	})
	if billingView.AuthExpired {
		t.Fatalf("402 balance failure must not be marked authExpired: %+v", billingView)
	}
}

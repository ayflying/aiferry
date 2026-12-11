package channel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/yunloli/aiferry/internal/logic/channeltype"
	"github.com/yunloli/aiferry/internal/logic/system"
)

// 旧的密封凭据仍可能存在于数据库中；不得将其当作普通 API key 显示或转发。
func isRetiredCredential(value string) bool {
	return strings.HasPrefix(value, "aiferry:gemini-oauth:v1:")
}

// credentialInsertError 不将带密文和哈希的数据库 SQL 返回给管理端。
func credentialInsertError(err error) error {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return gerror.New("该渠道已添加相同密钥")
	}
	return gerror.New("保存上游密钥失败，请稍后重试")
}

// populateCredentialLoginView 仅判断凭据能否显式重新登录；不会调用上游。
func (s *sChannel) populateCredentialLoginView(view *CredentialView, adapter string, row credentialRow) {
	switch adapter {
	case channeltype.AdapterLoginCodexDevice:
		_, err := s.decodeCodexLoginTarget(row)
		view.CanRelogin = err == nil
	case channeltype.AdapterLoginExternalLink:
		// 外链登录拿到的是可直接替换的明文令牌，渠道凭据里没有内部封装的账号
		// 身份需要解码，所以任何存留凭据都能原地重新登录刷新。
		view.CanRelogin = strings.TrimSpace(row.ApiKeyCipher) != ""
	}
}

// populateCredentialExpiryView 综合三类信号补齐密钥列表中的「过期/认证失效」标识（不发上游请求）：
//  1. 令牌本地有效期（Codex 凭据 ExpiresAt 或标准三段 JWT 的 exp 声明）；
//  2. 数据库已记录的 401/令牌失效类自动禁用（持久化，不受 Redis 重启影响）；
//  3. Redis 记录的最近一次运行时 401/令牌失效（应对上游服务端提前吊销会话、JWT exp 尚未到期的情况）。
func (s *sChannel) populateCredentialExpiryView(ctx context.Context, view *CredentialView, adapter string, row credentialRow) {
	now := time.Now()
	plain := ""
	if strings.TrimSpace(row.ApiKeyCipher) != "" && s.app != nil && s.app.Secrets != nil {
		if decrypted, err := s.app.Secrets.Decrypt(row.ApiKeyCipher); err == nil {
			plain = decrypted
		}
	}
	populateCredentialTokenExpiry(view, adapter, plain, now)
	populateCredentialAutoDisabledExpiry(view, row)
	if !view.AuthExpired && s.resilience != nil {
		if state, ok := s.resilience.GetCredentialAuthExpired(ctx, row.Id); ok {
			view.AuthExpired = true
			view.AuthExpiredReason = strings.TrimSpace(state.Reason)
			if view.AuthExpiredReason == "" {
				view.AuthExpiredReason = "上游认证失败（401），账号登录已过期，请重新登录"
			}
			if !state.DetectedAt.IsZero() {
				detectedAt := state.DetectedAt
				view.AuthExpiredAt = &detectedAt
			}
		}
	}
}

// populateCredentialTokenExpiry 解析凭据内嵌的有效期（Codex ExpiresAt 或 JWT exp）。
// Codex 带 refreshToken 的账号会在请求时自动续期，accessToken 短期到期不误报「已过期」；
// 无 refreshToken 的手动令牌和外链 JWT 到期后无法自动续期，超过 exp 直接标为已过期。
func populateCredentialTokenExpiry(view *CredentialView, adapter, plain string, now time.Time) {
	trimmed := strings.TrimSpace(plain)
	if trimmed == "" {
		return
	}
	if strings.HasPrefix(trimmed, codexCredentialPrefix) || adapter == channeltype.AdapterLoginCodexDevice {
		if cred, err := decodeCodexCredential(trimmed); err == nil && cred.ExpiresAt > 0 {
			exp := time.Unix(cred.ExpiresAt, 0)
			view.TokenExpiresAt = &exp
			if strings.TrimSpace(cred.RefreshToken) == "" && !exp.After(now) {
				view.AuthExpired = true
				view.AuthExpiredAt = &exp
				view.AuthExpiredReason = "账号访问令牌已过期，请重新登录或更换令牌"
			}
			return
		}
	}
	if exp, ok := parseJWTExpiry(trimmed); ok {
		view.TokenExpiresAt = &exp
		if !exp.After(now) {
			view.AuthExpired = true
			view.AuthExpiredAt = &exp
			view.AuthExpiredReason = "登录令牌已过期，请重新登录"
		}
	}
}

// populateCredentialAutoDisabledExpiry 从数据库持久化的自动禁用字段恢复认证过期标识。
func populateCredentialAutoDisabledExpiry(view *CredentialView, row credentialRow) {
	if row.AutoDisabledAt == nil {
		return
	}
	statusCode := 0
	if row.AutoDisabledStatusCode != nil {
		statusCode = int(*row.AutoDisabledStatusCode)
	}
	if !system.IsAuthExpiredFailure(statusCode, row.AutoDisabledReason) {
		return
	}
	view.AuthExpired = true
	view.AuthExpiredReason = strings.TrimSpace(row.AutoDisabledReason)
	if view.AuthExpiredReason == "" {
		view.AuthExpiredReason = "上游认证失败（401），账号登录已过期，请重新登录"
	}
	at := *row.AutoDisabledAt
	view.AuthExpiredAt = &at
}

// parseJWTExpiry 仅读取标准三段 JWT 载荷中的 exp 声明，不校验签名、不作为鉴权依据。
func parseJWTExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
		return time.Time{}, false
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(body, &claims) != nil || claims.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.Exp, 0), true
}

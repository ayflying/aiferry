package channel

import (
	"errors"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/yunloli/aiferry/internal/logic/channeltype"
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

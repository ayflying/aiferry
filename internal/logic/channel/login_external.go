package channel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/logic/auth"
	"github.com/yunloli/aiferry/internal/logic/cache"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

// externalLoginTTL 是外链登录会话的有效期。平台一次性登录地址通常只有几分钟
// 有效，这里留出更宽的窗口，覆盖扫码、切换账号和网络抖动。
const externalLoginTTL = 10 * time.Minute

// externalLoginSession 把一次外链登录绑定到「渠道 + 发起的管理员 + 目标凭据」。
// 外链登录的 state 由平台生成，本身不携带任何本地状态；刷新已有凭据时必须
// 记住成功后要更新哪一条，否则轮询换票后只能新增一条新凭据，达不到「刷新
// 过期账号」的目的。
type externalLoginSession struct {
	ChannelID uint64 `json:"channelId"`
	UserID    uint64 `json:"userId"`
	TargetID  uint64 `json:"targetId"`
	ExpiresAt int64  `json:"expiresAt"`
	// CompletedID 非 0 表示换票与写库都已完成；重复轮询直接回放结果，不会
	// 二次消费平台的一次性票据，也不会重复更新凭据。
	CompletedID  uint64 `json:"completedId,omitempty"`
	CompletedUID string `json:"completedUid,omitempty"`
}

// externalLoginKey 用 state 的哈希做缓存键：state 来自上游，长度与字符集不受
// 本地控制，哈希后既避免超长键，也避免把上游值直接拼进 Redis 键。
func externalLoginKey(state string) string {
	return "aiferry:external-login:" + upstreamKeyHash(state)
}

func (s *sChannel) saveExternalLoginSession(ctx context.Context, state string, session externalLoginSession) error {
	if s.app.Redis == nil {
		return gerror.New("重新登录需要可用的会话缓存")
	}
	ttl := time.Until(time.Unix(session.ExpiresAt, 0))
	if ttl <= 0 {
		return gerror.New("登录会话已过期，请重新发起登录")
	}
	body, err := json.Marshal(session)
	if err != nil {
		return gerror.Wrap(err, "编码登录会话失败")
	}
	cipher, err := s.app.Secrets.Encrypt(string(body))
	if err != nil {
		return err
	}
	if err = s.app.Redis.Set(ctx, externalLoginKey(state), cipher, ttl).Err(); err != nil {
		return gerror.New("保存登录会话失败，请重试")
	}
	return nil
}

// readExternalLoginSession 读取并校验登录会话归属。缓存中没有会话时返回
// (零值, false, nil)：这是一次普通的新增登录，仍按原有的无状态流程处理。
func (s *sChannel) readExternalLoginSession(ctx context.Context, channelID, userID uint64, state string) (externalLoginSession, bool, error) {
	if s.app.Redis == nil {
		return externalLoginSession{}, false, nil
	}
	cipher, err := s.app.Redis.Get(ctx, externalLoginKey(state)).Result()
	if err != nil {
		if errors.Is(err, cache.ErrMiss) {
			return externalLoginSession{}, false, nil
		}
		return externalLoginSession{}, false, gerror.New("读取登录会话失败，请稍后重试")
	}
	plain, err := s.app.Secrets.Decrypt(cipher)
	if err != nil {
		return externalLoginSession{}, false, gerror.New("读取登录会话失败，请重新发起登录")
	}
	var session externalLoginSession
	if json.Unmarshal([]byte(plain), &session) != nil {
		return externalLoginSession{}, false, gerror.New("登录会话无效，请重新发起登录")
	}
	if session.ChannelID != channelID || session.UserID != userID || session.ExpiresAt <= time.Now().Unix() {
		return externalLoginSession{}, false, gerror.New("登录会话无效或已过期，请重新发起登录")
	}
	return session, true, nil
}

// externalReloginSession 判断当前登录是否是一次「对原凭据重新登录」。
// 未登录时不读取会话：调用方已由认证中间件把关，这里只做归属校验。
func (s *sChannel) externalReloginSession(ctx context.Context, channel entity.Channels, state string) (externalLoginSession, bool, error) {
	current, ok := auth.CurrentUser(ctx)
	if !ok {
		return externalLoginSession{}, false, gerror.New("未登录")
	}
	return s.readExternalLoginSession(ctx, channel.Id, current.Id, state)
}

// completeExternalRelogin 把换到的新令牌写回原凭据。完成结果先落缓存再返回，
// 前端重复轮询与网络重试都会命中回放分支，不会二次更新或新增凭据。
func (s *sChannel) completeExternalRelogin(ctx context.Context, channel entity.Channels, state string, session externalLoginSession, token, uid string) (ChannelLoginResult, error) {
	if session.CompletedID != 0 {
		return ChannelLoginResult{Status: "completed", CredentialID: session.CompletedID, UID: session.CompletedUID}, nil
	}
	credentialID, err := s.replaceExternalLoginCredential(ctx, channel, session, token)
	if err != nil {
		return ChannelLoginResult{}, err
	}
	session.CompletedID, session.CompletedUID = credentialID, uid
	// 回放结果只是优化：写缓存失败时凭据已经更新成功，不能让调用方误以为失败。
	if err = s.saveExternalLoginSession(ctx, state, session); err != nil {
		g.Log().Warningf(ctx, "external relogin result cache failed: channel=%d credential=%d: %v", channel.Id, credentialID, err)
	}
	return ChannelLoginResult{Status: "completed", CredentialID: credentialID, UID: uid}, nil
}

// replaceExternalLoginCredential 原地替换登录凭据。外链登录拿到的是可直接作为
// Authorization 使用的明文令牌，因此 api_key_cipher、key_hash、key_prefix 必须
// 一起更新；只替换密文会让去重哈希和列表前缀停留在旧令牌上。
//
// 自动禁用（auto_disabled_at 非空）的凭据在重新登录成功后恢复启用：令牌过期
// 正是它被自动禁用最典型的原因，只刷新令牌却不解除禁用等于没修。手动禁用
// （auto_disabled_at 为空）保持原状，尊重管理员意图。
func (s *sChannel) replaceExternalLoginCredential(ctx context.Context, channel entity.Channels, session externalLoginSession, token string) (uint64, error) {
	row, err := s.credentialByID(ctx, channel.Id, session.TargetID)
	if err != nil {
		return 0, gerror.New("原凭据不存在或已被删除，请刷新凭据列表")
	}
	data := do.ChannelCredentials{
		KeyPrefix: maskedCredentialPrefix(token),
		KeyHash:   upstreamKeyHash(token),
	}
	restored := row.AutoDisabledAt != nil
	// 平台可能重新签发同一枚令牌：此时没有令牌字段需要写，只需在自动禁用
	// 状态下解除禁用。两者都不需要时直接返回，避免 MySQL「值未变化」返回
	// RowsAffected=0 被误判成并发冲突。
	if data.KeyHash == row.KeyHash && !restored {
		s.clearCredentialTransient(ctx, row.Id)
		return row.Id, nil
	}
	cipher, err := s.app.Secrets.Encrypt(token)
	if err != nil {
		return 0, err
	}
	data.ApiKeyCipher = cipher
	if restored {
		cleared := credentialAutoDisableCleared()
		data.Status = 1
		data.AutoDisabledAt = cleared.AutoDisabledAt
		data.AutoDisabledReason = cleared.AutoDisabledReason
		data.AutoDisabledStatusCode = cleared.AutoDisabledStatusCode
		data.AutoDisabledSource = cleared.AutoDisabledSource
	}
	// 用旧密文与旧哈希做条件更新：并发删除、手动改状态或另一次重新登录都会
	// 让这次更新落空，而不是把别人的改动覆盖掉。
	where := do.ChannelCredentials{Id: row.Id, ChannelId: row.ChannelId, KeyHash: row.KeyHash, ApiKeyCipher: row.ApiKeyCipher}
	result, err := dao.ChannelCredentials.Ctx(ctx).Where(where).Data(data).Update()
	if err != nil {
		g.Log().Warningf(ctx, "external relogin replace failed: channel=%d credential=%d: %v", channel.Id, row.Id, err)
		return 0, externalLoginReplaceError(err)
	}
	if affected, rowsErr := result.RowsAffected(); rowsErr != nil || affected != 1 {
		return 0, gerror.New("登录凭据已变更，请重新发起授权")
	}
	// 重新登录拿到新令牌后，无论原凭据是否已触发自动禁用，都要清空运行时过期/冷却态，
	// 避免列表里残留旧的「已过期」标识。
	s.clearCredentialTransient(ctx, row.Id)
	if restored && s.resilience != nil {
		s.resilience.ResetCredentialRecoverySchedule(ctx, row.Id)
	}
	s.invalidateLoginCredentials(ctx)
	g.Log().Infof(ctx, "external relogin refreshed credential: channel=%d credential=%d restored=%t", channel.Id, row.Id, restored)
	return row.Id, nil
}

// externalLoginReplaceError 把唯一约束冲突转成可读提示：新登录的账号可能已经
// 作为另一条凭据存在，此时应直接使用那条凭据，而不是再插入一份。
func externalLoginReplaceError(err error) error {
	var duplicate *mysql.MySQLError
	if (errors.As(err, &duplicate) && duplicate.Number == 1062) ||
		strings.Contains(err.Error(), "UNIQUE constraint failed: channel_credentials.channel_id, channel_credentials.key_hash") {
		return gerror.New("该渠道已有相同账号的登录凭据，请直接使用原凭据")
	}
	return gerror.New("更新登录凭据失败，请稍后重试")
}

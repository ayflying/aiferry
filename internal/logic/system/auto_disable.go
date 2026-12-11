package system

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/consts"
	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

const (
	AutoDisableSourceRelayRequest = "relay_request"
	AutoDisableSourceModelTest    = "model_test"
	autoDisableSourceUnknown      = "unknown"
)

type AutoDisableInput struct {
	ChannelID           uint64
	ChannelCredentialID uint64
	ChannelModelID      uint64
	Source              string
	Status              int
	Latency             time.Duration
	Message             string
	TimedOut            bool
	// Committed 表示这次失败发生在响应已向客户端写出内容之后。这类失败同样属于
	// 严重失败，但绝不做渠道/密钥级禁用：上游已经产出过内容，禁用整条渠道的代价
	// 远大于收益，只让它扣模型健康分。
	Committed bool
}

func matchesAutoDisable(settings adminapi.SystemResilienceSettingsInput, input AutoDisableInput) bool {
	if input.Committed {
		// 已写字节后的失败拿不到可判定的状态码语义（上游给出的是流被截断、空闲
		// 超时这类中断，典型是 502），既进不了 disableStatusCodes 也命中不了关键词。
		// 但它确实是渠道质量信号，必须让模型健康分看到，否则坏渠道会一直保持满分
		// 与最高权重。
		return true
	}
	if input.TimedOut {
		return true
	}
	if input.Status > 0 && MatchesStatusCodeRules(settings.DisableStatusCodes, input.Status) {
		return true
	}
	if input.Latency >= time.Duration(settings.DisableLatencySeconds)*time.Second {
		return true
	}
	message := strings.ToLower(input.Message)
	for _, keyword := range settings.FailureKeywords {
		if strings.Contains(message, strings.ToLower(keyword)) {
			return true
		}
	}
	return false
}

func IsAutoDisableMatch(settings adminapi.SystemResilienceSettingsInput, input AutoDisableInput) bool {
	return settings.AutoDisableEnabled && matchesAutoDisable(settings, input)
}

func autoDisableReason(input AutoDisableInput) string {
	parts := make([]string, 0, 4)
	if input.Status > 0 {
		parts = append(parts, fmt.Sprintf("status_code=%d", input.Status))
	}
	if input.Latency > 0 {
		parts = append(parts, "latency="+input.Latency.Round(time.Millisecond).String())
	}
	if input.TimedOut {
		parts = append(parts, "timed_out=true")
	}
	if message := strings.TrimSpace(input.Message); message != "" {
		parts = append(parts, message)
	}
	return truncate(strings.Join(parts, ", "), 1024)
}

func autoDisableSource(source string) string {
	switch source {
	case AutoDisableSourceRelayRequest, AutoDisableSourceModelTest:
		return source
	default:
		return autoDisableSourceUnknown
	}
}

func (s *sSystem) DisableIfNeeded(ctx context.Context, input AutoDisableInput) (bool, error) {
	settings, err := s.Get(ctx)
	if err != nil {
		return false, err
	}
	return s.DisableIfNeededWithSettings(ctx, settings, input)
}

func (s *sSystem) DisableIfNeededWithSettings(ctx context.Context, settings adminapi.SystemResilienceSettingsInput, input AutoDisableInput) (bool, error) {
	if !settings.AutoDisableEnabled {
		return false, nil
	}
	var channel entity.Channels
	if err := dao.Channels.Ctx(ctx).Where(do.Channels{Id: input.ChannelID}).Scan(&channel); err != nil {
		return false, gerror.Wrap(err, "load channel for automatic disable")
	}
	if channel.Id == 0 {
		return false, gerror.New("channel not found")
	}
	if channel.AutoDisableEnabled != 1 || channel.Status == 0 {
		return false, nil
	}
	// 模型维度计分：不依赖 disableStatusCodes 前置门禁。任何模型维度的结果（成功或失败）
	// 都进入「模型 × 凭证」组合计分——保证 429 等未列入禁用状态码的失败也能正常扣分，
	// 也不会因为某个状态码恰好命中禁用规则而把计分流程截断。渠道/密钥维度的禁用仍走原门禁。
	if !input.Committed && input.ChannelCredentialID > 0 && definitiveCredentialFailure(input) {
		var credential entity.ChannelCredentials
		if err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: input.ChannelCredentialID, ChannelId: input.ChannelID}).Scan(&credential); err != nil {
			return false, err
		}
		if credential.Id > 0 && credential.Status == 1 {
			return s.disableCredentialNow(ctx, channel, credential, input)
		}
		return false, nil
	}
	if !input.Committed && input.ChannelCredentialID > 0 && IsAuthExpiredFailure(input.Status, input.Message) {
		// 首次命中 401 或明确令牌过期/无效即记录凭据认证失效态，让管理员在密钥列表
		// 一眼看到该账号已过期；若同时命中自动禁用规则（如 DisableStatusCodes 含 401），
		// 则按连续失败阈值推进凭据级自动禁用，避免过期账号反复被抽中；未达阈值时仍走
		// 下方的单模型健康分扣分与冷却。
		s.RecordCredentialAuthExpired(ctx, input.ChannelCredentialID, input.Status, autoDisableReason(input))
		if IsAutoDisableMatch(settings, input) {
			disabled, disableErr := s.disableCredential(ctx, channel, settings, input)
			if disableErr != nil || disabled {
				return disabled, disableErr
			}
		}
	}
	if input.ChannelModelID > 0 {
		return s.ApplyModelHealthScore(ctx, settings, ModelDisableInput{
			ChannelID:           input.ChannelID,
			ChannelCredentialID: input.ChannelCredentialID,
			ModelID:             input.ChannelModelID,
			Source:              input.Source,
			Status:              input.Status,
			Message:             input.Message,
			TimedOut:            input.TimedOut,
			Latency:             input.Latency,
			Committed:           input.Committed,
		})
	}
	if !IsAutoDisableMatch(settings, input) {
		return false, nil
	}
	if input.Committed {
		// 没有模型归属（例如渠道级探测）时不降级为渠道/密钥禁用，直接放弃处理。
		return false, nil
	}
	if input.ChannelCredentialID > 0 {
		return s.disableCredential(ctx, channel, settings, input)
	}
	matched, err := s.recordAutoDisableFailure(ctx, input.ChannelID, 0, settings.AutoDisableFailureThreshold)
	if err != nil {
		return false, err
	}
	if !matched {
		return false, nil
	}

	reason := autoDisableReason(input)
	source := autoDisableSource(input.Source)
	data := do.Channels{
		Status:                 0,
		AutoDisabledAt:         gtime.Now(),
		AutoDisabledReason:     reason,
		AutoDisabledStatusCode: gdb.Raw("NULL"),
		AutoDisabledSource:     source,
	}
	if input.Status > 0 {
		data.AutoDisabledStatusCode = input.Status
	}
	result, err := dao.Channels.Ctx(ctx).Where(do.Channels{Id: input.ChannelID, Status: 1}).Data(data).Update()
	if err != nil {
		return false, gerror.Wrap(err, "automatically disable channel")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return false, nil
	}
	s.resetRecoverySchedule(ctx, RecoveryTargetChannel, input.ChannelID)
	s.clearTransient(ctx, input.ChannelID)
	s.notifyAutoDisableTransition(ctx, settings, AutoDisableNotification{
		ChannelID:   channel.Id,
		ChannelName: channel.Name,
		Reason:      reason,
		Source:      source,
		StatusCode:  notificationStatusCode(input.Status),
	})
	return true, nil
}

func (s *sSystem) disableCredential(ctx context.Context, channel entity.Channels, settings adminapi.SystemResilienceSettingsInput, input AutoDisableInput) (bool, error) {
	var credential entity.ChannelCredentials
	if err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: input.ChannelCredentialID, ChannelId: input.ChannelID}).Scan(&credential); err != nil {
		return false, gerror.Wrap(err, "load channel credential for automatic disable")
	}
	if credential.Id == 0 || credential.Status == 0 {
		return false, nil
	}
	matched, err := s.recordAutoDisableFailure(ctx, input.ChannelID, credential.Id, settings.AutoDisableFailureThreshold)
	if err != nil {
		return false, err
	}
	if !matched {
		return false, nil
	}
	return s.disableCredentialNow(ctx, channel, credential, input)
}

// disableCredentialNow 立即禁用渠道密钥（跳过连续失败阈值计数）。
// 供两条路径复用：达到失败阈值后的常规禁用、模型扣分到 0 时密钥级失败的转移禁用。
func (s *sSystem) disableCredentialNow(ctx context.Context, channel entity.Channels, credential entity.ChannelCredentials, input AutoDisableInput) (bool, error) {
	reason := autoDisableReason(input)
	source := autoDisableSource(input.Source)
	data := do.ChannelCredentials{
		Status:                 0,
		AutoDisabledAt:         gtime.Now(),
		AutoDisabledReason:     reason,
		AutoDisabledStatusCode: gdb.Raw("NULL"),
		AutoDisabledSource:     source,
	}
	if input.Status > 0 {
		data.AutoDisabledStatusCode = input.Status
	}
	result, err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: credential.Id, Status: 1}).Data(data).Update()
	if err != nil {
		return false, gerror.Wrap(err, "automatically disable channel credential")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return false, nil
	}
	s.resetRecoverySchedule(ctx, RecoveryTargetCredential, credential.Id)
	s.clearCredentialTransient(ctx, credential.Id)
	s.NotifyCredentialStatusChange(ctx, CredentialStatusNotification{
		ChannelID:           channel.Id,
		CredentialID:        credential.Id,
		CredentialKeyPrefix: credential.KeyPrefix,
		Source:              source,
		StatusCode:          notificationStatusCode(input.Status),
		Reason:              reason,
	})
	return true, nil
}

func (s *sSystem) RecoverIfAllowed(ctx context.Context, channelID uint64) (bool, error) {
	settings, err := s.Get(ctx)
	if err != nil {
		return false, err
	}
	if !settings.RecoveryEnabled {
		return false, nil
	}
	var channel entity.Channels
	if err = dao.Channels.Ctx(ctx).Where(do.Channels{Id: channelID}).Scan(&channel); err != nil {
		return false, gerror.Wrap(err, "load channel for automatic recovery")
	}
	if channel.Id == 0 {
		return false, gerror.New("channel not found")
	}
	if channel.Status != 0 || channel.AutoDisabledAt.IsZero() {
		return false, nil
	}
	result, err := dao.Channels.Ctx(ctx).Where(do.Channels{Id: channelID, Status: 0}).Data(do.Channels{
		Status:                 1,
		AutoDisabledAt:         gdb.Raw("NULL"),
		AutoDisabledReason:     gdb.Raw("NULL"),
		AutoDisabledStatusCode: gdb.Raw("NULL"),
		AutoDisabledSource:     gdb.Raw("NULL"),
	}).Update()
	if err != nil {
		return false, gerror.Wrap(err, "automatically recover channel")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return false, nil
	}
	s.clearRecoverySchedule(ctx, RecoveryTargetChannel, channelID)
	s.clearTransient(ctx, channelID)
	s.notifyAutoDisableTransition(ctx, settings, AutoDisableNotification{
		Recovered:   true,
		ChannelID:   channel.Id,
		ChannelName: channel.Name,
		Reason:      channel.AutoDisabledReason,
		Source:      channel.AutoDisabledSource,
		StatusCode:  channel.AutoDisabledStatusCode,
	})
	return true, nil
}

func (s *sSystem) RecoverCredentialIfAllowed(ctx context.Context, credentialID uint64) (bool, error) {
	settings, err := s.Get(ctx)
	if err != nil {
		return false, err
	}
	if !settings.RecoveryEnabled {
		return false, nil
	}
	var credential entity.ChannelCredentials
	if err = dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: credentialID}).Scan(&credential); err != nil {
		return false, gerror.Wrap(err, "load channel credential for automatic recovery")
	}
	if credential.Id == 0 || credential.Status != 0 || credential.AutoDisabledAt.IsZero() {
		return false, nil
	}
	result, err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: credential.Id, Status: 0}).Data(do.ChannelCredentials{
		Status:                 1,
		AutoDisabledAt:         gdb.Raw("NULL"),
		AutoDisabledReason:     gdb.Raw("NULL"),
		AutoDisabledStatusCode: gdb.Raw("NULL"),
		AutoDisabledSource:     gdb.Raw("NULL"),
	}).Update()
	if err != nil {
		return false, gerror.Wrap(err, "automatically recover channel credential")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return false, nil
	}
	s.clearRecoverySchedule(ctx, RecoveryTargetCredential, credential.Id)
	s.clearCredentialTransient(ctx, credential.Id)
	s.NotifyCredentialStatusChange(ctx, CredentialStatusNotification{
		ChannelID:           credential.ChannelId,
		CredentialID:        credential.Id,
		CredentialKeyPrefix: credential.KeyPrefix,
		Recovered:           true,
		Source:              credential.AutoDisabledSource,
		StatusCode:          credential.AutoDisabledStatusCode,
		Reason:              credential.AutoDisabledReason,
	})
	return true, nil
}

func (s *sSystem) clearTransient(ctx context.Context, channelID uint64) {
	_ = s.app.Redis.Del(ctx, failureKey(channelID), cooldownKey(channelID), consts.ChannelListCacheKey).Err()
	_ = s.app.Redis.Incr(ctx, "aiferry:routes:version").Err()
}

func (s *sSystem) clearCredentialTransient(ctx context.Context, credentialID uint64) {
	_ = s.app.Redis.Del(ctx,
		CredentialFailureKey(credentialID),
		CredentialCooldownKey(credentialID),
		CredentialAuthExpiredKey(credentialID),
		consts.ChannelListCacheKey,
	).Err()
	_ = s.app.Redis.Incr(ctx, "aiferry:routes:version").Err()
}

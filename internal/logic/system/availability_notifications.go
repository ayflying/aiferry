package system

import (
	"context"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

// NotificationKind 区分通知的语义，邮件渲染按它选择措辞与标题。
type NotificationKind int

const (
	// NotificationKindAutoDisable 沿用原有语义：按 CredentialID / ModelID 判断是
	// 渠道、密钥还是模型被自动禁用或自动恢复。
	NotificationKindAutoDisable NotificationKind = iota
	// NotificationKindCredentialStatus 表示单把上游密钥被禁用或恢复。
	// 生产上同一渠道会放多把密钥（每把是一个独立账号），这类通知逐把发送。
	NotificationKindCredentialStatus
	// NotificationKindModelAvailability 表示单个模型在该渠道暂时没有可用组合，或恢复。
	NotificationKindModelAvailability
	// NotificationKindChannelAvailability 表示整个渠道不可用或恢复：手动开关渠道，
	// 或渠道内已经没有任何可用模型。
	NotificationKindChannelAvailability
)

// AutoDisableNotification describes a completed automatic channel state transition.
type AutoDisableNotification struct {
	Kind                NotificationKind
	Recovered           bool
	ChannelID           uint64
	ChannelName         string
	CredentialID        uint64
	CredentialKeyPrefix string
	ModelID             uint64
	ModelName           string
	UpstreamModelName   string
	Reason              string
	Source              string
	StatusCode          uint
	// Manual 表示本次变化来自管理端手动操作，而不是自动探测。
	Manual bool
	// AvailableModelCount 是变化之后渠道仍有可用组合的模型数量。
	AvailableModelCount int
}

// CredentialStatusNotification 描述单把密钥的一次状态变化。
type CredentialStatusNotification struct {
	ChannelID           uint64
	CredentialID        uint64
	CredentialKeyPrefix string
	// Recovered 表示本次是恢复方向。
	Recovered bool
	// Manual 表示变化来自管理端手动操作。
	Manual     bool
	Source     string
	StatusCode uint
	Reason     string
}

// AutoDisableNotifier keeps channel state management independent from delivery details.
type AutoDisableNotifier interface {
	NotifyAutoDisableTransition(ctx context.Context, notification AutoDisableNotification)
}

func SetAutoDisableNotifier(s *sSystem, notifier AutoDisableNotifier) {
	s.autoDisableNotifier = notifier
}

func (s *sSystem) notifyAutoDisableTransition(ctx context.Context, settings adminapi.SystemResilienceSettingsInput, notification AutoDisableNotification) {
	if !settings.AutoDisableNotificationEnabled || s.autoDisableNotifier == nil {
		return
	}
	s.autoDisableNotifier.NotifyAutoDisableTransition(ctx, notification)
}

func (s *sSystem) autoDisableNotificationChannelName(ctx context.Context, channelID uint64) string {
	var channel entity.Channels
	if err := dao.Channels.Ctx(ctx).Fields(dao.Channels.Columns().Name).Where(do.Channels{Id: channelID}).Scan(&channel); err != nil {
		return ""
	}
	return channel.Name
}

func notificationStatusCode(status int) uint {
	if status <= 0 {
		return 0
	}
	return uint(status)
}

// NotifyCredentialStatusChange 在单把密钥被禁用或恢复后发信。
// 自动禁用、自动恢复、手动启停都走这里，保证同一把密钥的三种来源措辞一致。
func (s *sSystem) NotifyCredentialStatusChange(ctx context.Context, notification CredentialStatusNotification) {
	settings, err := s.Get(ctx)
	if err != nil {
		g.Log().Warningf(ctx, "load settings for credential notification: %v", err)
		return
	}
	s.notifyAutoDisableTransition(ctx, settings, AutoDisableNotification{
		Kind:                NotificationKindCredentialStatus,
		Recovered:           notification.Recovered,
		Manual:              notification.Manual,
		ChannelID:           notification.ChannelID,
		ChannelName:         s.autoDisableNotificationChannelName(ctx, notification.ChannelID),
		CredentialID:        notification.CredentialID,
		CredentialKeyPrefix: notification.CredentialKeyPrefix,
		Source:              notification.Source,
		StatusCode:          notification.StatusCode,
		Reason:              notification.Reason,
	})
}

// NotifyModelAvailabilityTransition 在某个模型的组合隔离/恢复之后调用。
// recovered 表示本次是恢复方向；函数内部按当前真实状态判断该发模型级还是渠道级。
func (s *sSystem) NotifyModelAvailabilityTransition(ctx context.Context, channelID, modelID uint64, recovered, manual bool) {
	items, err := s.loadModelAvailability(ctx, channelID)
	if err != nil {
		g.Log().Warningf(ctx, "load model availability for channel %d: %v", channelID, err)
		return
	}
	var target modelAvailability
	for _, item := range items {
		if item.ModelID == modelID {
			target = item
			break
		}
	}
	// 自动事件可能在事务提交后遇到人工禁用或删除，不能把旧事件当成当前告警。
	if target.ModelID == 0 || (!manual && !target.Enabled) {
		return
	}
	available := countAvailableModels(items)
	notification := AutoDisableNotification{
		ChannelID:           channelID,
		ChannelName:         s.autoDisableNotificationChannelName(ctx, channelID),
		ModelID:             modelID,
		ModelName:           target.Name,
		UpstreamModelName:   target.UpstreamName,
		Manual:              manual,
		AvailableModelCount: available,
	}
	switch {
	case recovered && !target.Available:
		return
	case recovered && available == 1:
		notification.Kind = NotificationKindChannelAvailability
		notification.Recovered = true
	case recovered:
		notification.Kind = NotificationKindModelAvailability
		notification.Recovered = true
	case target.Available:
		return
	case available == 0:
		notification.Kind = NotificationKindChannelAvailability
	default:
		notification.Kind = NotificationKindModelAvailability
	}
	settings, err := s.Get(ctx)
	if err != nil {
		return
	}
	s.notifyAutoDisableTransition(ctx, settings, notification)
}

// NotifyChannelStatusChange 在管理端手动启用/禁用渠道之后调用。
// 手动关渠道意味着整个渠道退出路由，属于管理员需要留痕的动作，因此单独发信。
func (s *sSystem) NotifyChannelStatusChange(ctx context.Context, channelID uint64, enabled bool) {
	settings, err := s.Get(ctx)
	if err != nil {
		return
	}
	s.notifyAutoDisableTransition(ctx, settings, AutoDisableNotification{
		Kind:        NotificationKindChannelAvailability,
		Recovered:   enabled,
		Manual:      true,
		ChannelID:   channelID,
		ChannelName: s.autoDisableNotificationChannelName(ctx, channelID),
	})
}

// modelAvailability 描述渠道内单个模型当前是否还有可用的「模型 × 密钥」组合。
type modelAvailability struct {
	ModelID      uint64
	Name         string
	UpstreamName string
	Enabled      bool
	Available    bool
}

func availabilityNow() *gtime.Time {
	return gtime.Now()
}

func comboCooldownActive(cooldown, now *gtime.Time) bool {
	if cooldown == nil {
		return false
	}
	return cooldown.TimestampMilli() > now.TimestampMilli()
}

func modelComboAvailable(modelID uint64, activeCredentialIDs map[uint64]struct{}, cooldowns map[uint64]map[uint64]*gtime.Time, now *gtime.Time) bool {
	if len(activeCredentialIDs) == 0 {
		return false
	}
	byCredential := cooldowns[modelID]
	for credentialID := range activeCredentialIDs {
		cooldown, exists := byCredential[credentialID]
		if !exists || !comboCooldownActive(cooldown, now) {
			return true
		}
	}
	return false
}

func (s *sSystem) loadModelAvailability(ctx context.Context, channelID uint64) ([]modelAvailability, error) {
	models := make([]entity.ChannelModels, 0)
	if err := dao.ChannelModels.Ctx(ctx).
		Where(do.ChannelModels{ChannelId: channelID}).
		OrderAsc(dao.ChannelModels.Columns().Id).
		Scan(&models); err != nil {
		return nil, gerror.Wrap(err, "load channel models for availability")
	}
	if len(models) == 0 {
		return nil, nil
	}
	credentials := make([]entity.ChannelCredentials, 0)
	if err := dao.ChannelCredentials.Ctx(ctx).
		Where(do.ChannelCredentials{ChannelId: channelID, Status: 1}).
		Scan(&credentials); err != nil {
		return nil, gerror.Wrap(err, "load active credentials for availability")
	}
	activeCredentialIDs := make(map[uint64]struct{}, len(credentials))
	for _, credential := range credentials {
		activeCredentialIDs[credential.Id] = struct{}{}
	}
	combos := make([]entity.ChannelModelCredentials, 0)
	if err := dao.ChannelModelCredentials.Ctx(ctx).
		Where(do.ChannelModelCredentials{ChannelId: channelID}).
		Scan(&combos); err != nil {
		return nil, gerror.Wrap(err, "load model credential combos for availability")
	}
	cooldowns := make(map[uint64]map[uint64]*gtime.Time, len(combos))
	for _, combo := range combos {
		if _, ok := activeCredentialIDs[combo.ChannelCredentialId]; !ok {
			continue
		}
		if cooldowns[combo.ChannelModelId] == nil {
			cooldowns[combo.ChannelModelId] = make(map[uint64]*gtime.Time, 4)
		}
		cooldowns[combo.ChannelModelId][combo.ChannelCredentialId] = combo.CooldownUntil
	}
	now := availabilityNow()
	result := make([]modelAvailability, 0, len(models))
	for _, model := range models {
		item := modelAvailability{ModelID: model.Id, Name: model.PublicName, UpstreamName: model.UpstreamName, Enabled: model.Enabled == 1}
		item.Available = item.Enabled && modelComboAvailable(model.Id, activeCredentialIDs, cooldowns, now)
		result = append(result, item)
	}
	return result, nil
}

func countAvailableModels(items []modelAvailability) int {
	count := 0
	for _, item := range items {
		if item.Available {
			count++
		}
	}
	return count
}

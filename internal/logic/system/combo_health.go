package system

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"
	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

// ApplyModelHealthScore 只更新本次实际使用的模型与凭证组合。
func (s *sSystem) ApplyModelHealthScore(ctx context.Context, settings adminapi.SystemResilienceSettingsInput, input ModelDisableInput) (bool, error) {
	if input.ChannelCredentialID == 0 || input.ModelID == 0 {
		return false, nil
	}
	success := input.Status >= 200 && input.Status < 300 && input.Message == "" && !input.TimedOut && !input.Committed
	if !success && IsContentGateFailure(input.Message) {
		// 上游内容/客户端门禁拒绝（典型是 WorkBuddy 的 code=11128）与密钥是否可用
		// 无关：同一把密钥换一份请求就能通过，计入健康分会把可用账号扣到隔离，
		// 一次批量测试就能让整个渠道「暂无可用组合」。这类失败只记账、不评分。
		return false, nil
	}
	delta := -modelHealthFailurePenalty(input)
	dailyQuota := false
	if input.Status == http.StatusTooManyRequests && !input.Committed {
		delta = -ModelHealthRateLimitPenalty
		// 免费档「每日请求数耗尽」与瞬时限流性质不同：它是确定性的账号状态，
		// 冷却到配额重置（UTC 零点）而不是等健康分自然扣光。
		dailyQuota = isDailyQuotaExhaustion(input.Message)
	}
	if success {
		delta = ModelHealthRelaySuccessByLatency(input.Latency)
	}
	err := s.changeComboHealth(ctx, input.ChannelID, input.ModelID, input.ChannelCredentialID, delta, success, dailyQuota)
	return false, err
}

// dailyQuotaExhaustionMarker 是 OpenRouter 免费档「每日请求数耗尽」错误文案的特征串：
// "Rate limit exceeded: free-models-per-day"。按日重置的免费配额错误都带该标签。
const dailyQuotaExhaustionMarker = "free-models-per-day"

// isDailyQuotaExhaustion 判断上游报错是否为按天免费配额耗尽。这类失败是确定性的
// 密钥/账号级状态（当日配额用完，UTC 零点重置），与瞬时可恢复的普通 429 限流性质不同。
func isDailyQuotaExhaustion(message string) bool {
	return strings.Contains(strings.ToLower(message), dailyQuotaExhaustionMarker)
}

// nextUTCMidnight 返回下一个 UTC 零点（北京时间早上 8 点）。OpenRouter 等按 UTC 日
// 重置免费配额的上游以此为准。
func nextUTCMidnight() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
}

// changeComboHealth 统一先锁模型行，使初始化、组合增减与投影在同一事务串行完成。
// dailyQuota 表示本次失败是免费档日配额耗尽：密钥冷却到 UTC 零点而非 5 分钟。
func (s *sSystem) changeComboHealth(ctx context.Context, channelID, modelID, credentialID uint64, delta int, success bool, dailyQuota bool) error {
	if credentialID == 0 {
		return nil
	}
	// 组合健康分跨过 0 的边界才算「隔离刚刚生效 / 刚刚解除」，邮件只在边界发：
	// 同一组合在 100 分之间反复加减不需要提醒。
	var (
		becameUnavailable bool
		becameAvailable   bool
		affectedChannel   uint64
	)
	err := dao.ChannelModels.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var model entity.ChannelModels
		if err := dao.ChannelModels.Ctx(ctx).Where(do.ChannelModels{Id: modelID}).LockUpdate().Scan(&model); err != nil {
			return err
		}
		if model.Id == 0 || model.Enabled != 1 {
			return nil
		}
		if channelID != 0 && model.ChannelId != channelID {
			return gerror.New("组合模型不属于指定渠道")
		}
		var credential entity.ChannelCredentials
		if err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: credentialID, ChannelId: model.ChannelId}).Scan(&credential); err != nil {
			return err
		}
		if credential.Id == 0 {
			return gerror.New("组合凭证不属于模型渠道")
		}
		var combo entity.ChannelModelCredentials
		where := do.ChannelModelCredentials{ChannelModelId: modelID, ChannelCredentialId: credentialID}
		if err := dao.ChannelModelCredentials.Ctx(ctx).Where(where).LockUpdate().Scan(&combo); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if combo.Id == 0 {
			id, err := dao.ChannelModelCredentials.Ctx(ctx).Data(do.ChannelModelCredentials{ChannelId: model.ChannelId, ChannelModelId: modelID, ChannelCredentialId: credentialID, HealthScore: 100}).InsertAndGetId()
			if err != nil {
				return err
			}
			combo.Id, combo.HealthScore = uint64(id), 100
		}
		score := max(0, min(100, combo.HealthScore+delta))
		if combo.HealthScore > 0 && score == 0 {
			becameUnavailable = true
		}
		if combo.HealthScore == 0 && score > 0 {
			becameAvailable = true
		}
		affectedChannel = model.ChannelId
		data := do.ChannelModelCredentials{HealthScore: score}
		if !success && dailyQuota {
			// 日配额耗尽不依赖健康分扣到 0：Remaining=0 是确定状态，直接冷却到
			// 配额重置时刻，期间选密钥阶段会实时跳过该组合。
			data.CooldownUntil = gtime.New(nextUTCMidnight())
		} else if score == 0 {
			data.CooldownUntil = gtime.Now().Add(5 * time.Minute)
		}
		// 不保存上游原始报错，避免密钥或请求内容经错误摘要泄露。
		if success {
			data.LastError = gdb.Raw("NULL")
		} else {
			data.LastError = "上游请求失败"
		}
		if _, err := dao.ChannelModelCredentials.Ctx(ctx).Where(do.ChannelModelCredentials{Id: combo.Id}).Data(data).Update(); err != nil {
			return err
		}
		if !success && dailyQuota {
			// 日配额按密钥（账号）计算而不是按模型组合：同一把耗尽的密钥挂在渠道内
			// 其他模型上的组合一并冷却，避免换个模型映射再次撞上同一把 key。其他组合
			// 的模型投影暂不刷新（仅影响权重展示），选密钥阶段的实时冷却过滤不受影响。
			if _, err := dao.ChannelModelCredentials.Ctx(ctx).
				Where(do.ChannelModelCredentials{ChannelId: model.ChannelId, ChannelCredentialId: credentialID}).
				Data(do.ChannelModelCredentials{CooldownUntil: gtime.New(nextUTCMidnight())}).
				Update(); err != nil {
				return err
			}
		}
		if success && score > 0 {
			if _, err := dao.ChannelModelCredentials.Ctx(ctx).Where(do.ChannelModelCredentials{Id: combo.Id}).Data(dao.ChannelModelCredentials.Columns().CooldownUntil, gdb.Raw("NULL")).Update(); err != nil {
				return err
			}
		}
		return s.updateModelHealthProjection(ctx, model)
	})
	if err == nil && s.app != nil && s.app.Redis != nil {
		s.invalidateRouteWeights(ctx)
	}
	// 事务外再判断模型整体可用性：这里需要读组合与密钥的完整现状，
	// 放进事务里既看不到尚未提交的兄弟组合，也会无谓拉长锁持有时间。
	if err == nil && affectedChannel > 0 && (becameUnavailable || becameAvailable) {
		s.NotifyModelAvailabilityTransition(ctx, affectedChannel, modelID, becameAvailable, false)
	}
	return err
}

// updateModelHealthProjection 将所有有效凭证纳入投影；尚无组合行的凭证默认满分。
func (s *sSystem) updateModelHealthProjection(ctx context.Context, model entity.ChannelModels) error {
	var credentials []entity.ChannelCredentials
	if err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{ChannelId: model.ChannelId, Status: 1}).Scan(&credentials); err != nil {
		return err
	}
	var combos []entity.ChannelModelCredentials
	if err := dao.ChannelModelCredentials.Ctx(ctx).Where(do.ChannelModelCredentials{ChannelModelId: model.Id}).Scan(&combos); err != nil {
		return err
	}
	indexed := make(map[uint64]entity.ChannelModelCredentials, len(combos))
	for _, combo := range combos {
		indexed[combo.ChannelCredentialId] = combo
	}
	best := 0
	now := gtime.Now()
	for _, credential := range credentials {
		combo, exists := indexed[credential.Id]
		if !exists {
			best = 100
			continue
		}
		if combo.CooldownUntil != nil && combo.CooldownUntil.After(now) {
			continue
		}
		best = max(best, combo.HealthScore)
	}
	// 组合隔离绝不设置模型级禁用，否则冷却到期仍会被旧路由过滤。
	_, err := dao.ChannelModels.Ctx(ctx).Where(do.ChannelModels{Id: model.Id}).Data(do.ChannelModels{HealthScore: best, AutoDisabledAt: gdb.Raw("NULL"), AutoDisabledReason: gdb.Raw("NULL"), AutoDisabledSource: gdb.Raw("NULL")}).Update()
	return err
}

// BumpComboHealthScore 在「模型 × 密钥」探测通过后恢复该组合，只作用于实测的这一对。
//
// 语义是「探测通过即恢复满分」，不是加分。旧实现按 delta（+5）缓慢爬升会形成死锁：
// 组合被扣到 0 分隔离后按 5 分递增，仍远低于路由加权阈值（ModelHealthWeightThreshold
// 80），在 candidateWeight 里只剩约 6% 权重，几乎拿不到流量；没有流量就只能继续靠
// 转发成功爬分，而每次成功也只加 1–5 分。结果就是「测试明明成功、分数却一直上不去、
// 渠道始终用不了」（2026-12-01 生产反馈）。
//
// 探测通过是这把密钥当前可用的直接证据，因此直接把组合恢复到满分并清空冷却；
// delta 参数由生成的服务接口保留以兼容既有调用，这里只取它与满分中较大的那个。
func (s *sSystem) BumpComboHealthScore(ctx context.Context, modelID, credentialID uint64, delta int) error {
	return s.changeComboHealth(ctx, 0, modelID, credentialID, max(ModelHealthMaxScore, delta), true, false)
}

// ResetModelHealthScore 是人工整模型重置，明确覆盖该模型的全部组合。
func (s *sSystem) ResetModelHealthScore(ctx context.Context, modelID uint64) error {
	err := dao.ChannelModels.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var model entity.ChannelModels
		if err := dao.ChannelModels.Ctx(ctx).Where(do.ChannelModels{Id: modelID}).LockUpdate().Scan(&model); err != nil {
			return err
		}
		if model.Id == 0 {
			return nil
		}
		if _, err := dao.ChannelModelCredentials.Ctx(ctx).Where(do.ChannelModelCredentials{ChannelModelId: modelID}).Data(do.ChannelModelCredentials{HealthScore: 100, LastError: gdb.Raw("NULL")}).Data(dao.ChannelModelCredentials.Columns().CooldownUntil, gdb.Raw("NULL")).Update(); err != nil {
			return err
		}
		return s.updateModelHealthProjection(ctx, model)
	})
	if err == nil && s.app != nil && s.app.Redis != nil {
		s.clearModelRouteCache(ctx)
	}
	return err
}

// RecoverModelIfAllowed 仅刷新旧模型标记与投影，不能重置全部组合。
func (s *sSystem) RecoverModelIfAllowed(ctx context.Context, modelID uint64) (bool, error) {
	recovered := false
	err := dao.ChannelModels.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var model entity.ChannelModels
		if err := dao.ChannelModels.Ctx(ctx).Where(do.ChannelModels{Id: modelID}).LockUpdate().Scan(&model); err != nil {
			return err
		}
		if model.Id == 0 || model.Enabled != 1 || model.AutoDisabledAt == nil {
			return nil
		}
		recovered = true
		return s.updateModelHealthProjection(ctx, model)
	})
	if err == nil && recovered && s.app != nil && s.app.Redis != nil {
		s.clearModelRouteCache(ctx)
	}
	return recovered, err
}

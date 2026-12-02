package system

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/logic/cluster"
)

const (
	baseSettingsKey = "base_settings"
	baseCacheKey    = "aiferry:system:base-settings"
)

type BaseSettings struct {
	TimeZone string `json:"timeZone"`
	// DisplayCurrency 决定把所有金额折算成哪种货币展示。
	// 只影响展示口径：库内的结算金额、账单快照与结算币种都不会被改写。
	DisplayCurrency string `json:"displayCurrency"`
	// ExchangeRateMode 决定汇率来源：auto 从公开汇率接口取并缓存，manual 只用人工填写的汇率。
	ExchangeRateMode string `json:"exchangeRateMode"`
	// ManualUsdToCnyRate 是人工填写的 USD→CNY 汇率，
	// 既是 manual 模式的取值，也是 auto 模式取不到汇率时的兜底值。
	ManualUsdToCnyRate float64 `json:"manualUsdToCnyRate"`
}

func DefaultBaseSettings() BaseSettings {
	return BaseSettings{
		TimeZone:           "Asia/Shanghai",
		DisplayCurrency:    CurrencyUSD,
		ExchangeRateMode:   CurrencyRateModeAuto,
		ManualUsdToCnyRate: DefaultManualUsdToCnyRate,
	}
}

func (s *sSystem) GetBase(ctx context.Context) (BaseSettings, error) {
	return loadCachedSetting(ctx, s, baseSettingsKey, baseCacheKey, resilienceCacheTTL, "base settings", decodeBaseSettings, func() (BaseSettings, bool, error) {
		settings, err := s.UpdateBase(ctx, adminapi.BaseSettingsInput{TimeZone: DefaultBaseSettings().TimeZone})
		return settings, false, err
	})
}

func (s *sSystem) UpdateBase(ctx context.Context, input adminapi.BaseSettingsInput) (BaseSettings, error) {
	settings, err := normalizeBaseSettings(BaseSettings{
		TimeZone:           input.TimeZone,
		DisplayCurrency:    input.DisplayCurrency,
		ExchangeRateMode:   input.ExchangeRateMode,
		ManualUsdToCnyRate: input.ManualUsdToCnyRate,
	})
	if err != nil {
		return BaseSettings{}, err
	}
	saved, err := saveCachedSetting(ctx, s, baseSettingsKey, baseCacheKey, resilienceCacheTTL, "base settings", settings)
	if err != nil {
		return BaseSettings{}, err
	}
	// 系统参数（如默认价格倍率、限额）会参与转发决策，变更后必须同步给子节点。
	cluster.NotifyConfigChanged(ctx, "system_settings", baseSettingsKey)
	return saved, nil
}

func (s *sSystem) TimeZone(ctx context.Context) string {
	settings, err := s.GetBase(ctx)
	if err != nil {
		return DefaultBaseSettings().TimeZone
	}
	return settings.TimeZone
}

func decodeBaseSettings(value []byte) (BaseSettings, error) {
	settings := DefaultBaseSettings()
	if err := json.Unmarshal(value, &settings); err != nil {
		return BaseSettings{}, err
	}
	return normalizeBaseSettings(settings)
}

func normalizeBaseSettings(settings BaseSettings) (BaseSettings, error) {
	location, err := time.LoadLocation(strings.TrimSpace(settings.TimeZone))
	if err != nil {
		return BaseSettings{}, gerror.Wrap(err, "timeZone is invalid")
	}
	settings.TimeZone = location.String()
	// 货币相关字段一律「非法回落默认值」而不是报错：
	// 旧版本前端只提交 timeZone，空值必须能兼容，不能让整个基础设置保存失败。
	settings.DisplayCurrency = normalizeDisplayCurrency(settings.DisplayCurrency)
	settings.ExchangeRateMode = normalizeExchangeRateMode(settings.ExchangeRateMode)
	settings.ManualUsdToCnyRate = normalizeManualUsdToCnyRate(settings.ManualUsdToCnyRate)
	return settings, nil
}

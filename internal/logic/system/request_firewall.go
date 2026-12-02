package system

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	adminapi "github.com/yunloli/aiferry/api/admin"
)

const (
	requestFirewallSettingsKey = "request_firewall"
	requestFirewallCacheKey    = "aiferry:system:request-firewall"
	requestFirewallCacheTTL    = 5 * time.Minute
)

func DefaultRequestFirewallSettings() adminapi.RequestFirewallSettingsInput {
	return adminapi.RequestFirewallSettingsInput{
		Enabled:                     true,
		MaxConcurrentRequests:       256,
		MaxConcurrentRequestsPerIP:  32,
		MaxConcurrentRequestsPerKey: 64,
		RequestsPerMinutePerIP:      600,
		RequestsPerMinutePerAPIKey:  600,
	}
}

func (s *sSystem) GetRequestFirewallSettings(ctx context.Context) (adminapi.RequestFirewallSettingsInput, error) {
	return loadCachedSetting(ctx, s, requestFirewallSettingsKey, requestFirewallCacheKey, requestFirewallCacheTTL, "request firewall settings", decodeRequestFirewallSettings, func() (adminapi.RequestFirewallSettingsInput, bool, error) {
		return DefaultRequestFirewallSettings(), true, nil
	})
}

func (s *sSystem) UpdateRequestFirewallSettings(ctx context.Context, input adminapi.RequestFirewallSettingsInput) (adminapi.RequestFirewallSettingsInput, error) {
	settings, err := normalizeRequestFirewallSettings(input)
	if err != nil {
		return adminapi.RequestFirewallSettingsInput{}, err
	}
	return saveCachedSetting(ctx, s, requestFirewallSettingsKey, requestFirewallCacheKey, requestFirewallCacheTTL, "request firewall settings", settings)
}

func decodeRequestFirewallSettings(value []byte) (adminapi.RequestFirewallSettingsInput, error) {
	settings := DefaultRequestFirewallSettings()
	if err := json.Unmarshal(value, &settings); err != nil {
		return adminapi.RequestFirewallSettingsInput{}, err
	}
	return normalizeRequestFirewallSettings(settings)
}

func normalizeRequestFirewallSettings(input adminapi.RequestFirewallSettingsInput) (adminapi.RequestFirewallSettingsInput, error) {
	if input.MaxConcurrentRequests < 1 || input.MaxConcurrentRequests > 4096 {
		return input, gerror.New("maxConcurrentRequests must be between 1 and 4096")
	}
	if input.MaxConcurrentRequestsPerIP < 1 || input.MaxConcurrentRequestsPerIP > 1024 {
		return input, gerror.New("maxConcurrentRequestsPerIp must be between 1 and 1024")
	}
	if input.MaxConcurrentRequestsPerKey < 1 || input.MaxConcurrentRequestsPerKey > 1024 {
		return input, gerror.New("maxConcurrentRequestsPerKey must be between 1 and 1024")
	}
	if input.MaxConcurrentRequestsPerIP > input.MaxConcurrentRequests || input.MaxConcurrentRequestsPerKey > input.MaxConcurrentRequests {
		return input, gerror.New("per-client concurrent limits must not exceed maxConcurrentRequests")
	}
	if input.RequestsPerMinutePerIP < 1 || input.RequestsPerMinutePerIP > 60000 {
		return input, gerror.New("requestsPerMinutePerIp must be between 1 and 60000")
	}
	if input.RequestsPerMinutePerAPIKey < 1 || input.RequestsPerMinutePerAPIKey > 60000 {
		return input, gerror.New("requestsPerMinutePerApiKey must be between 1 and 60000")
	}
	return input, nil
}

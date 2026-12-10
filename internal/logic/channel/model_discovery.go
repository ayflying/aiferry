package channel

import (
	"context"
	"net/http"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/tidwall/gjson"
	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/logic/channeltype"
	"github.com/yunloli/aiferry/internal/logic/modelmetadata"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

func (s *sChannel) DiscoverModels(ctx context.Context, channelID uint64) ([]DiscoveredModel, error) {
	channel, err := s.GetOwned(ctx, channelID)
	if err != nil {
		return nil, err
	}
	names, metadata, err := s.fetchDiscoveredModels(ctx, channel)
	if err != nil {
		return nil, err
	}
	var existing []entity.ChannelModels
	if err = dao.ChannelModels.Ctx(ctx).
		Where(do.ChannelModels{ChannelId: channelID}).
		Scan(&existing); err != nil {
		return nil, gerror.Wrap(err, "load channel models")
	}
	existingByUpstream := make(map[string]entity.ChannelModels, len(existing))
	for _, model := range existing {
		if current, exists := existingByUpstream[model.UpstreamName]; !exists || (current.Enabled == 0 && model.Enabled == 1) {
			existingByUpstream[model.UpstreamName] = model
		}
	}

	err = modelmetadata.SaveUpstream(ctx, channelID, metadata)
	if err != nil {
		return nil, err
	}
	s.InvalidateListCache(ctx)
	if err = s.invalidateRoutes(ctx); err != nil {
		return nil, err
	}
	models := make([]DiscoveredModel, 0, len(names))
	for _, name := range names {
		model, exists := existingByUpstream[name]
		models = append(models, DiscoveredModel{
			Metadata:   metadata[name],
			Name:       name,
			PublicName: stringOrDefault(model.PublicName, name),
			Selected:   exists && model.Enabled == 1,
		})
	}
	return models, nil
}

func (s *sChannel) fetchDiscoveredModels(ctx context.Context, channel entity.Channels) ([]string, map[string]modelmetadata.Metadata, error) {
	_, config, err := s.types.GetByCode(ctx, channel.Type)
	if err != nil {
		return nil, nil, err
	}
	endpoint, err := resolveEndpointURL(channel.BaseUrl, config.Models.Path)
	if err != nil {
		return nil, nil, err
	}
	credentials, err := s.discoveryCredentialCiphers(ctx, channel, config.Models.AuthType)
	if err != nil {
		return nil, nil, err
	}
	body, err := s.fetchDiscoveredModelsWithFailover(ctx, channel, config, endpoint, credentials)
	if err != nil {
		return nil, nil, err
	}
	names, err := modelNamesFromJSON(body, config.Models.ListPath, config.Models.IDPath)
	if err != nil {
		return nil, nil, err
	}
	metadata, err := modelMetadataFromJSON(body, config.Models.ListPath, config.Models.IDPath)
	return names, metadata, err
}

// discoveryAuthFailureMessage 把 401 的产品后果说清楚：模型发现失败通常不是网络问题，
// 而是渠道下的密钥过期了，重新登录对应账号即可刷新。
const discoveryAuthFailureMessage = "渠道密钥认证失败（上游返回 HTTP 401/403）：密钥可能已过期或被上游停用，请在渠道凭据里对该账号重新登录后重试"

// discoveryCredentialCiphers 返回模型发现可以依次尝试的密钥密文。需要密钥的渠道列出全部
// 可用密钥，让几把过期凭据不再拖垮整次发现；management_key 与无鉴权渠道不需要密钥，返回
// 一个空串占位。
func (s *sChannel) discoveryCredentialCiphers(ctx context.Context, channel entity.Channels, authType string) ([]string, error) {
	if authType == "management_key" || authType == "none" {
		return []string{""}, nil
	}
	rows, err := s.availableCredentials(ctx, channel.Id, nil)
	if err != nil {
		return nil, gerror.Wrap(err, "list channel credentials")
	}
	if len(rows) == 0 {
		return nil, gerror.New("channel has no available upstream credential")
	}
	return discoveryCredentialCiphersFromRows(rows), nil
}

func discoveryCredentialCiphersFromRows(rows []credentialRow) []string {
	ciphers := make([]string, 0, len(rows))
	hasKeyless := false
	for _, row := range rows {
		if strings.TrimSpace(row.ApiKeyCipher) == "" {
			hasKeyless = true
			continue
		}
		ciphers = append(ciphers, row.ApiKeyCipher)
	}
	// 无密钥渠道（如本地 Ollama）只有 ApiKeyCipher 为空的启用凭据：
	// 没有任何带密钥凭据时保留一次空密文尝试，避免模型发现误报无可用凭证。
	if len(ciphers) == 0 && hasKeyless {
		return []string{""}
	}
	return ciphers
}

// fetchDiscoveredModelsWithFailover 用第一把可用密钥请求上游模型列表；遇到鉴权失败
// （401/403）换下一把重试，其它错误立即返回。这样单把密钥过期只让发现慢一点，而不会
// 让整个渠道的模型列表报错——线上截图里的 401 正是这条路径只认第一把密钥造成的。
func (s *sChannel) fetchDiscoveredModelsWithFailover(ctx context.Context, channel entity.Channels, config channeltype.Config, endpoint string, credentials []string) ([]byte, error) {
	var lastErr error
	for _, cipher := range credentials {
		body, err := s.fetchUpstreamJSON(ctx, channel, cipher, upstreamJSONRequest{
			Method:             config.Models.Method,
			Endpoint:           endpoint,
			AuthType:           config.Models.AuthType,
			HeaderName:         config.Models.HeaderName,
			HeaderPrefix:       config.Models.HeaderPrefix,
			TolerateMissingKey: tolerateKeylessChannelCredential(config.Models.AuthType, true, cipher),
			BodyLimit:          4 << 20,
			RequestError:       "create model discovery request",
			FetchError:         "fetch upstream models",
			ReadError:          "read upstream models",
			InvalidError:       "upstream model query returned invalid JSON",
			StatusError:        upstreamModelQueryError,
		})
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !isDiscoveryAuthError(err) {
			return nil, err
		}
	}
	if len(credentials) == 0 {
		return nil, gerror.New("channel has no available upstream credential")
	}
	if isDiscoveryAuthError(lastErr) {
		return nil, gerror.New(discoveryAuthFailureMessage)
	}
	return nil, lastErr
}

// isDiscoveryAuthError 只认鉴权类失败，避免把上游限流、5xx 当成密钥问题反复换密钥。
func isDiscoveryAuthError(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "HTTP 401") || strings.Contains(message, "HTTP 403")
}

func modelNamesFromJSON(body []byte, listPath, idPath string) ([]string, error) {
	items := gjson.ParseBytes(body)
	if listPath != "" {
		items = gjson.GetBytes(body, listPath)
	}
	if !items.IsArray() {
		return nil, gerror.New("model list path did not resolve to an array")
	}
	names := make([]string, 0, len(items.Array()))
	for _, item := range items.Array() {
		name := strings.TrimSpace(item.Get(idPath).String())
		if name != "" {
			names = append(names, name)
		}
	}
	return normalizeModelNames(names), nil
}

func upstreamModelQueryError(status int, body []byte) error {
	if status != http.StatusTooManyRequests {
		return gerror.Newf("upstream model query returned HTTP %d", status)
	}

	var (
		code    = strings.ToUpper(strings.TrimSpace(firstJSONText(body, "code", "error.code")))
		message = strings.ToUpper(strings.TrimSpace(firstJSONText(body, "message", "error.message")))
	)
	if strings.Contains(code, "DAILY_LIMIT_EXCEEDED") ||
		(strings.Contains(code, "USAGE_LIMIT_EXCEEDED") &&
			(strings.Contains(message, "DAILY_LIMIT_EXCEEDED") || strings.Contains(message, "DAILY USAGE LIMIT"))) {
		return gerror.New("上游每日用量额度已用尽，请在上游补充额度或等待每日额度重置")
	}
	return gerror.New("上游请求受限（HTTP 429），请稍后重试或检查上游额度")
}

func firstJSONText(body []byte, paths ...string) string {
	if !gjson.ValidBytes(body) {
		return ""
	}
	for _, path := range paths {
		if value := strings.TrimSpace(gjson.GetBytes(body, path).String()); value != "" {
			return value
		}
	}
	return ""
}

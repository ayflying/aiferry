package relay

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yunloli/aiferry/internal/logic/channel"
)

const maxReasoningEffortLength = 32

// recordFirstStreamOutput tracks the first visible upstream increment, before
// protocol conversion or sensitive-value restoration can delay client writes.
// It must be measured from the moment THIS attempt sent the upstream request
// (requestStartedAt), not from the whole-relay startedAt — otherwise a retried
// attempt inherits the latency of every earlier failed attempt.
func recordFirstStreamOutput(result *attemptResult, requestStartedAt time.Time) {
	if result.firstTokenMs != nil {
		return
	}
	first := time.Since(requestStartedAt).Milliseconds()
	result.firstTokenMs = &first
}

// applyOpencodeGoHeaders 把转发候选转换为上游客户端身份，交给渠道层补齐
// 上游要求的客户端标识头（OpenCode Go 的 x-opencode-session 等）。
func applyOpencodeGoHeaders(target, incoming http.Header, candidate Candidate, userID uint64) {
	applyUpstreamClientHeaders(target, incoming, candidate, userID, "")
}

// applyUpstreamClientHeaders 在转发请求上补齐渠道要求的客户端身份头与稳定会话键
// （OpenCode Go 的 x-opencode-session、WorkBuddy 的稳定 X-Conversation-ID 等）。
func applyUpstreamClientHeaders(target, incoming http.Header, candidate Candidate, userID uint64, conversationKey string) {
	channel.ApplyUpstreamClientHeaders(target, incoming, channel.UpstreamClientIdentity{
		ChannelType:     candidate.ChannelType,
		ChannelID:       candidate.ChannelID,
		CredentialID:    candidate.ChannelCredentialID,
		ModelName:       candidate.PublicName,
		UserID:          userID,
		BaseURL:         candidate.BaseURL,
		ConversationKey: conversationKey,
	})
}

// applyPromptCachePolicy 让缓存归属在渠道层显式化：默认按用户、公开模型、渠道与
// 凭据生成稳定缓存键；渠道声明 off 时只剥离、不下发任何缓存字段；声明 passthrough
// 时不干预。策略实现放在渠道层，与模型测试共用同一份，避免「测试通过、正式被拒」。
func applyPromptCachePolicy(body []byte, candidate Candidate, userID uint64, config channel.AdvancedConfig) ([]byte, error) {
	return channel.ApplyPromptCachePolicy(body, config, promptCacheIdentity(userID, candidate))
}

// promptCacheIdentity 是稳定缓存键的隔离身份：四项全部相同才共享同一个缓存桶，
// 因此同一用户的连续请求命中同一缓存，不同用户之间不会互相污染前缀缓存。
func promptCacheIdentity(userID uint64, candidate Candidate) string {
	return fmt.Sprintf("v1|u:%d|m:%s|c:%d|k:%d", userID, candidate.PublicName, candidate.ChannelID, candidate.ChannelCredentialID)
}

// failedAttemptResult guarantees that a failed request can be shown with a useful reason.
func failedAttemptResult(result attemptResult, fallback string) attemptResult {
	if strings.TrimSpace(result.errorMessage) == "" {
		result.errorMessage = upstreamError(result.body, fallback)
	}
	if strings.TrimSpace(result.errorMessage) == "" {
		result.errorMessage = "上游渠道请求失败"
	}
	if result.status == 0 || (result.status >= http.StatusOK && result.status < http.StatusMultipleChoices) {
		result.status = http.StatusBadGateway
	}
	if len(result.body) == 0 {
		result.body = openAIError("upstream_error", result.errorMessage)
	}
	return result
}

// isQuotaExhaustedResult 区分免费额度耗尽与突发限流。OpenCode 的
// FreeUsageLimitError 没有承诺短期恢复，不能用 1.5 秒退避反复消耗上游请求。
// 只识别结构化错误类型，不把普通提示词中的「limit」误判成额度耗尽；
// 不禁用整把密钥，因为同一密钥的付费模型可能仍可用。
func isQuotaExhaustedResult(result attemptResult) bool {
	if result.status != http.StatusTooManyRequests {
		return false
	}
	var envelope struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(result.body, &envelope) == nil && envelope.Error.Type == "FreeUsageLimitError" {
		return true
	}
	// 流式错误或协议转换后可能只保留 upstreamerror 生成的格式化文案。
	return strings.Contains(result.errorMessage, `type="FreeUsageLimitError"`)
}

func requestReasoningEffort(body []byte) string {
	for _, path := range []string{"reasoning_effort", "reasoning.effort"} {
		result := gjson.GetBytes(body, path)
		if result.Type != gjson.String {
			continue
		}
		value := strings.ToLower(strings.TrimSpace(result.String()))
		if value == "" {
			continue
		}
		runes := []rune(value)
		if len(runes) > maxReasoningEffortLength {
			value = string(runes[:maxReasoningEffortLength])
		}
		return value
	}
	return ""
}

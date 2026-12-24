package usage

import (
	"strings"

	"github.com/tidwall/gjson"
)

// ParseRerankUsage 解析重排接口的供应商专用用量字段。
// 重排响应不应复用聊天用量解析：Jina 只返回 total_tokens，按输入侧计费；
// Cohere 的 meta.tokens 才是 token 用量，meta.billed_units.search_units 不是 token。
func ParseRerankUsage(body []byte) TokenUsage {
	tokens := ParseJSONUsage(body)
	// 已有显式 token 明细优先，不能用 total 或供应商扩展字段覆盖。
	if hasTokenUsage(tokens) {
		return tokens
	}
	var (
		input  = optionalUint(body, "meta.tokens.input_tokens")
		output = optionalUint(body, "meta.tokens.output_tokens")
	)
	if input != nil || output != nil {
		total := tokenValue(input) + tokenValue(output)
		return TokenUsage{Input: input, Output: output, Total: &total}
	}
	if tokens.Total != nil {
		output := uint64(0)
		tokens.Input = tokens.Total
		tokens.Output = &output
	}
	return tokens
}

func ParseJSONUsage(body []byte) TokenUsage {
	input := optionalUint(body, "usage.input_tokens", "usage.prompt_tokens", "response.usage.input_tokens")
	cached := optionalNonZeroOrFirstUint(body,
		"usage.input_tokens_details.cached_tokens",
		"usage.prompt_tokens_details.cached_tokens",
		"response.usage.input_tokens_details.cached_tokens",
		// 缓存命中数按顶层的 prompt_cache_hit_tokens 给出（部分上游的 usage 口径；
		// 混元等上游有时同时给一个恒 0 的 cached_tokens 与非零的 prompt_cache_hit_tokens）。
		"usage.prompt_cache_hit_tokens",
		"response.usage.prompt_cache_hit_tokens",
		"usage.cached_tokens",
		"response.usage.cached_tokens",
	)
	cacheWrite := optionalUint(body, "usage.cache_write_tokens", "usage.cache_creation_input_tokens", "usage.cache_creation_tokens", "usage.input_tokens_details.cache_write_tokens", "usage.prompt_tokens_details.cache_write_tokens", "usage.input_tokens_details.cache_creation_tokens", "usage.prompt_tokens_details.cache_creation_tokens")
	// 缓存未命中数按顶层的 prompt_cache_miss_tokens 给出（同一口径）。
	cacheMiss := optionalUint(body, "usage.prompt_cache_miss_tokens", "response.usage.prompt_cache_miss_tokens")
	imageInput := optionalUint(body, "usage.image_tokens", "usage.input_tokens_details.image_tokens", "usage.prompt_tokens_details.image_tokens")
	audioInput := optionalUint(body, "usage.audio_tokens", "usage.input_tokens_details.audio_tokens", "usage.prompt_tokens_details.audio_tokens")
	output := optionalUint(body, "usage.output_tokens", "usage.completion_tokens", "response.usage.output_tokens")
	audioOutput := optionalUint(body, "usage.output_audio_tokens", "usage.output_tokens_details.audio_tokens", "usage.completion_tokens_details.audio_tokens")
	total := optionalUint(body, "usage.total_tokens", "response.usage.total_tokens")
	if total == nil && input != nil && output != nil {
		value := *input + *output
		total = &value
	}
	return TokenUsage{Input: input, CachedInput: cached, CacheWrite: cacheWrite, CacheMiss: cacheMiss, ImageInput: imageInput, AudioInput: audioInput, Output: output, AudioOutput: audioOutput, Total: total}
}

func ParseSSEUsage(line []byte, target *TokenUsage) {
	text := strings.TrimSpace(string(line))
	if !strings.HasPrefix(text, "data:") {
		return
	}
	payload := strings.TrimSpace(strings.TrimPrefix(text, "data:"))
	if payload == "" || payload == "[DONE]" || !gjson.Valid(payload) {
		return
	}
	parsed := ParseJSONUsage([]byte(payload))
	if !hasTokenUsage(parsed) {
		return
	}
	// Anthropic 把 usage 拆在两帧：message_start 给输入侧、message_delta 给
	// 输出侧。按字段合并而不是整体覆盖，避免后帧把前帧已拿到的字段清掉；
	// Chat 上游 usage 只在末帧出现一次，合并语义与之完全兼容。
	if parsed.Input != nil {
		target.Input = parsed.Input
	}
	if parsed.CachedInput != nil {
		target.CachedInput = parsed.CachedInput
	}
	if parsed.CacheWrite != nil {
		target.CacheWrite = parsed.CacheWrite
	}
	if parsed.CacheMiss != nil {
		target.CacheMiss = parsed.CacheMiss
	}
	if parsed.ImageInput != nil {
		target.ImageInput = parsed.ImageInput
	}
	if parsed.AudioInput != nil {
		target.AudioInput = parsed.AudioInput
	}
	if parsed.Output != nil {
		target.Output = parsed.Output
	}
	if parsed.AudioOutput != nil {
		target.AudioOutput = parsed.AudioOutput
	}
	if parsed.Total != nil {
		target.Total = parsed.Total
	}
}

func optionalUint(body []byte, paths ...string) *uint64 {
	for _, path := range paths {
		value := gjson.GetBytes(body, path)
		if value.Exists() && value.Type == gjson.Number {
			number := value.Uint()
			return &number
		}
	}
	return nil
}

// optionalNonZeroOrFirstUint 依次扫描候选数值路径，优先返回第一个非零值；
// 仅当全部已存在路径均为 0 时才返回 0，避免上游同时回传恒 0 字段与真实命中数时漏计。
func optionalNonZeroOrFirstUint(body []byte, paths ...string) *uint64 {
	var firstZero *uint64
	for _, path := range paths {
		value := gjson.GetBytes(body, path)
		if !value.Exists() || value.Type != gjson.Number {
			continue
		}
		number := value.Uint()
		if number > 0 {
			return &number
		}
		if firstZero == nil {
			zero := uint64(0)
			firstZero = &zero
		}
	}
	return firstZero
}

func hasTokenUsage(tokens TokenUsage) bool {
	return tokens.Input != nil || tokens.CachedInput != nil || tokens.CacheWrite != nil || tokens.CacheMiss != nil || tokens.ImageInput != nil || tokens.AudioInput != nil || tokens.Output != nil || tokens.AudioOutput != nil
}

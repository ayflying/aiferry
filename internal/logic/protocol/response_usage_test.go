package protocol

import "testing"

func TestChatUsageToResponsePreservesPromptCacheHitTokens(t *testing.T) {
	// 上游同时给 prompt_tokens_details.cached_tokens=0 和顶层 prompt_cache_hit_tokens=7936
	converted := chatUsageToResponse(map[string]any{
		"prompt_tokens":           float64(8008),
		"completion_tokens":       float64(16),
		"total_tokens":            float64(8024),
		"prompt_tokens_details":   map[string]any{"cached_tokens": float64(0)},
		"prompt_cache_hit_tokens": float64(7936),
	})
	details, ok := converted["input_tokens_details"].(map[string]any)
	if !ok {
		t.Fatalf("missing input_tokens_details: %#v", converted)
	}
	if got := details["cached_tokens"]; got != float64(7936) {
		t.Fatalf("cached_tokens = %v, want 7936", got)
	}

	// 上游只给顶层 prompt_cache_hit_tokens、不给 prompt_tokens_details
	topOnly := chatUsageToResponse(map[string]any{
		"prompt_tokens":           float64(5000),
		"completion_tokens":       float64(20),
		"prompt_cache_hit_tokens": float64(4096),
	})
	topDetails, ok := topOnly["input_tokens_details"].(map[string]any)
	if !ok || topDetails["cached_tokens"] != float64(4096) {
		t.Fatalf("top-level prompt_cache_hit_tokens not mapped: %#v", topOnly)
	}
}

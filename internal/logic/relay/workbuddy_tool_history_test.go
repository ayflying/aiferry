package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yunloli/aiferry/internal/logic/channel"
	"github.com/yunloli/aiferry/internal/logic/protocol"
)

// 发往 WorkBuddy 的请求在出站前会自动修复断裂的工具历史（合并背靠背调用、重排夹杂提示、
// 去重跨轮重复 ID、清理孤儿项）；非 WorkBuddy 渠道保持原样不改写。
func TestWorkBuddyAttemptSanitizesToolHistoryBeforeUpstream(t *testing.T) {
	var captured []byte
	relay, candidate := transientHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		captured, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upstream body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"已处理"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`))
	}))
	candidate.ChannelType = "workbuddy"
	candidate.UpstreamName = "hy4.1-flash"

	brokenBody := []byte(`{"model":"hy4.1-flash","messages":[
		{"role":"system","content":"规则"},
		{"role":"tool","tool_call_id":"orphan_16","content":"残留"},
		{"role":"user","content":"查两件事"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"exec","arguments":"{}"}}]},
		{"role":"developer","content":"plugin notice"},
		{"role":"tool","tool_call_id":"call_1","content":"ok1"},
		{"role":"user","content":"再来一次"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"fetch","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"ok2"}
	]}`)

	settings := transientHTTPSettings()
	settings.NonStreamTimeoutSeconds = 5
	writer := httptest.NewRecorder()
	result, _, err := relay.attempt(context.Background(), writer, http.Header{}, protocol.ChatCompletionsEndpoint, brokenBody, candidate, false, 11, 42, settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.status != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", result.status, result.body)
	}

	var sent struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(captured, &sent); err != nil {
		t.Fatalf("decode captured upstream body: %v", err)
	}
	// 游离 tool("orphan_16") 被清理；developer 提示被重排到 tool("call_1") 之后（且被规范化为 system）；
	// 第二轮重复的 call_1 被同步改名为 call_1__wb2。
	wantRoles := []string{"system", "user", "assistant", "tool", "system", "user", "assistant", "tool"}
	if len(sent.Messages) != len(wantRoles) {
		t.Fatalf("sent messages count = %d, want %d: %s", len(sent.Messages), len(wantRoles), captured)
	}
	for i, wantRole := range wantRoles {
		if sent.Messages[i].Role != wantRole {
			t.Fatalf("sent.messages[%d].role = %q, want %q", i, sent.Messages[i].Role, wantRole)
		}
	}
	if sent.Messages[2].ToolCalls[0].ID != "call_1" || sent.Messages[3].ToolCallID != "call_1" {
		t.Fatalf("first turn tool pair broken: %+v", sent.Messages[2:4])
	}
	if sent.Messages[6].ToolCalls[0].ID != "call_1__wb2" || sent.Messages[7].ToolCallID != "call_1__wb2" {
		t.Fatalf("second turn duplicate id not renamed: %+v", sent.Messages[6:8])
	}
}

// WorkBuddy 仍返回 400 / code=11148 时：
//  1. 标记 outboundGateRejected=true 触发 .upstream 出站报文补录；
//  2. 不进入 11128 风控退避重试（sameCandidateRetryDelay 返回 false）；
//  3. 由 IsWorkBuddyToolHistoryFailure 精准命中，供 attemptChannel 免扣健康分、直接结束本渠道尝试。
func TestWorkBuddy11148MarkedForUpstreamDumpAndNoRetry(t *testing.T) {
	var calls atomic.Int32
	relay, candidate := transientHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":11148,"msg":"tool calls and tool results do not match, please start a new conversation and retry","extError":{"param":"messages[16].tool_call_id"}}`))
	}))
	candidate.ChannelType = "workbuddy"
	candidate.UpstreamName = "hy4.1-flash"

	settings := transientHTTPSettings()
	settings.NonStreamTimeoutSeconds = 5
	writer := httptest.NewRecorder()
	result, _, err := relay.attempt(context.Background(), writer, http.Header{}, protocol.ChatCompletionsEndpoint, []byte(`{"model":"hy4.1-flash","messages":[{"role":"user","content":"hi"}]}`), candidate, false, 11, 42, settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1", calls.Load())
	}
	if result.status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", result.status)
	}
	if !result.outboundGateRejected || len(result.outboundBody) == 0 {
		t.Fatalf("11148 should capture outbound body for diagnosis: rejected=%t len=%d", result.outboundGateRejected, len(result.outboundBody))
	}
	if !channel.IsWorkBuddyToolHistoryFailure(candidate.ChannelType, result.status, result.body, result.errorMessage) {
		t.Fatalf("11148 must be recognized as tool history failure, errorMessage=%q", result.errorMessage)
	}
	if _, retry := sameCandidateRetryDelay(attemptOptions{throttleRetry: true, riskControlRetry: true, transientRetry: true}, 0, channelAttempt{candidate: candidate, result: result}, nil); retry {
		t.Fatal("11148 must never trigger same-candidate backoff retry")
	}
	if !strings.Contains(string(clientVisibleErrorBody(result)), "11148") {
		t.Fatalf("client visible error must preserve 11148 context: %s", clientVisibleErrorBody(result))
	}
}

// 同一对话连续两轮发往 WorkBuddy（如 hy4.1-flash）时，X-Conversation-ID 必须保持一致以复用上游前缀缓存，
// 同时 X-Conversation-Request-ID 与 X-Conversation-Message-ID 保持每请求唯一。
func TestWorkBuddyAttemptKeepsStableConversationIDAcrossTurns(t *testing.T) {
	var seenConvIDs, seenReqIDs []string
	relay, candidate := transientHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenConvIDs = append(seenConvIDs, r.Header.Get("X-Conversation-ID"))
		seenReqIDs = append(seenReqIDs, r.Header.Get("X-Conversation-Request-ID"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"好的"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8008,"completion_tokens":16,"total_tokens":8024,"prompt_tokens_details":{"cached_tokens":0},"prompt_cache_hit_tokens":7936}}`))
	}))
	candidate.ChannelType = "workbuddy"
	candidate.PublicName = "hy4.1-flash"
	candidate.UpstreamName = "hy4.1-flash"

	settings := transientHTTPSettings()
	settings.NonStreamTimeoutSeconds = 5

	turn1 := []byte(`{"model":"hy4.1-flash","messages":[{"role":"system","content":"规则"},{"role":"user","content":"分析代码"}]}`)
	turn2 := []byte(`{"model":"hy4.1-flash","messages":[{"role":"system","content":"规则"},{"role":"user","content":"分析代码"},{"role":"assistant","content":"好的"},{"role":"user","content":"继续"}]}`)

	r1, _, err := relay.attempt(context.Background(), httptest.NewRecorder(), http.Header{}, protocol.ChatCompletionsEndpoint, turn1, candidate, false, 11, 42, settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	r2, _, err := relay.attempt(context.Background(), httptest.NewRecorder(), http.Header{}, protocol.ChatCompletionsEndpoint, turn2, candidate, false, 11, 42, settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(seenConvIDs) != 2 || seenConvIDs[0] == "" || seenConvIDs[0] != seenConvIDs[1] {
		t.Fatalf("X-Conversation-ID across turns = %v, want identical non-empty ID", seenConvIDs)
	}
	if seenReqIDs[0] == seenReqIDs[1] {
		t.Fatalf("X-Conversation-Request-ID must refresh per turn: %v", seenReqIDs)
	}
	if r1.tokens.CachedInput == nil || *r1.tokens.CachedInput != 7936 || r2.tokens.CachedInput == nil || *r2.tokens.CachedInput != 7936 {
		t.Fatalf("cached input should fall back from zero details to prompt_cache_hit_tokens: r1=%v r2=%v", r1.tokens.CachedInput, r2.tokens.CachedInput)
	}
}

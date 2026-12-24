package channel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func assertWorkBuddyToolHistoryValid(t *testing.T, body []byte) {
	t.Helper()
	var payload struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode sanitized body: %v", err)
	}
	globalIDs := make(map[string]bool)
	expected := make(map[string]bool)
	for i, msg := range payload.Messages {
		switch msg.Role {
		case "assistant":
			if len(expected) > 0 {
				t.Fatalf("messages[%d]: previous assistant tool_calls unanswered: %v", i, expected)
			}
			for _, call := range msg.ToolCalls {
				if call.ID == "" {
					t.Fatalf("messages[%d]: empty tool_call id", i)
				}
				if globalIDs[call.ID] {
					t.Fatalf("messages[%d]: duplicate global tool_call id %q", i, call.ID)
				}
				globalIDs[call.ID] = true
				expected[call.ID] = true
			}
		case "tool":
			if !expected[msg.ToolCallID] {
				t.Fatalf("messages[%d]: unexpected tool_call_id %q, expected=%v", i, msg.ToolCallID, expected)
			}
			delete(expected, msg.ToolCallID)
		default:
			if len(expected) > 0 {
				t.Fatalf("messages[%d] (role=%q): interrupted pending tool_calls: %v", i, msg.Role, expected)
			}
		}
	}
	if len(expected) > 0 {
		t.Fatalf("trailing unanswered tool_calls: %v", expected)
	}
	if second, changed := SanitizeWorkBuddyToolHistory(body); changed || !bytes.Equal(second, body) {
		t.Fatalf("SanitizeWorkBuddyToolHistory must be idempotent, changed=%t", changed)
	}
}

func TestSanitizeWorkBuddyToolHistoryNoopWhenAlreadyValid(t *testing.T) {
	input := []byte(`{"model":"hy4.1-flash","messages":[{"role":"system","content":"规则"},{"role":"user","content":"查天气"},{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"weather","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_1","content":"晴"},{"role":"assistant","content":"天气晴朗"}],"stream":true}`)
	got, changed := SanitizeWorkBuddyToolHistory(input)
	if changed {
		t.Fatalf("valid history should not be modified, got: %s", got)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("valid history bytes changed")
	}
	assertWorkBuddyToolHistoryValid(t, got)
}

func TestSanitizeWorkBuddyToolHistoryRepacksInterleavedNoticesAndUserMessages(t *testing.T) {
	// 还原典型 11148 形态：system/developer 提示与附带图片的 user 消息插在并行 tool 结果中间。
	input := []byte(`{"model":"hy4.1-flash","messages":[
		{"role":"user","content":"执行两个工具"},
		{"role":"assistant","content":null,"tool_calls":[
			{"id":"c1","type":"function","function":{"name":"exec","arguments":"{}"}},
			{"id":"c2","type":"function","function":{"name":"fetch","arguments":"{}"}}
		]},
		{"role":"developer","content":"hook notice"},
		{"role":"tool","tool_call_id":"c1","content":"ok1"},
		{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/1.png"}}]},
		{"role":"system","content":"mid notice"},
		{"role":"tool","tool_call_id":"c2","content":"ok2"},
		{"role":"user","content":"继续"}
	]}`)

	got, changed := SanitizeWorkBuddyToolHistory(input)
	if !changed {
		t.Fatal("interleaved notices must trigger repacking")
	}
	assertWorkBuddyToolHistoryValid(t, got)

	var parsed struct {
		Messages []struct {
			Role       string          `json:"role"`
			ToolCallID string          `json:"tool_call_id"`
			Content    json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatal(err)
	}
	wantRoles := []string{"user", "assistant", "tool", "tool", "developer", "user", "system", "user"}
	if len(parsed.Messages) != len(wantRoles) {
		t.Fatalf("messages count = %d, want %d: %s", len(parsed.Messages), len(wantRoles), got)
	}
	for i, wantRole := range wantRoles {
		if parsed.Messages[i].Role != wantRole {
			t.Fatalf("messages[%d].role = %q, want %q", i, parsed.Messages[i].Role, wantRole)
		}
	}
	if parsed.Messages[2].ToolCallID != "c1" || parsed.Messages[3].ToolCallID != "c2" {
		t.Fatalf("tool order broken: %q, %q", parsed.Messages[2].ToolCallID, parsed.Messages[3].ToolCallID)
	}
}

func TestSanitizeWorkBuddyToolHistoryMergesBackToBackToolAssistants(t *testing.T) {
	input := []byte(`{"model":"hy4.1-flash","messages":[
		{"role":"user","content":"并行执行"},
		{"role":"assistant","content":"先看日志","reasoning_content":"思考1","tool_calls":[{"id":"c1","type":"function","function":{"name":"logs","arguments":"{}"}}]},
		{"role":"assistant","content":"再抓网页","reasoning_content":"思考2","tool_calls":[{"id":"c2","type":"function","function":{"name":"fetch","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"c1","content":"log ok"},
		{"role":"tool","tool_call_id":"c2","content":"fetch ok"}
	]}`)

	got, changed := SanitizeWorkBuddyToolHistory(input)
	if !changed {
		t.Fatal("back-to-back assistant tool_calls must be merged")
	}
	assertWorkBuddyToolHistoryValid(t, got)

	var parsed struct {
		Messages []struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Messages) != 4 {
		t.Fatalf("messages count = %d, want 4: %s", len(parsed.Messages), got)
	}
	merged := parsed.Messages[1]
	if len(merged.ToolCalls) != 2 || merged.ToolCalls[0].ID != "c1" || merged.ToolCalls[1].ID != "c2" {
		t.Fatalf("merged tool_calls = %+v", merged.ToolCalls)
	}
	if merged.Content != "先看日志\n\n再抓网页" {
		t.Fatalf("merged content = %q", merged.Content)
	}
	if merged.ReasoningContent != "思考1\n\n思考2" {
		t.Fatalf("merged reasoning_content = %q", merged.ReasoningContent)
	}
}

func TestSanitizeWorkBuddyToolHistoryDedupesCrossTurnAndSameGroupIDs(t *testing.T) {
	// 跨轮次重复 call_1 + 同组内重复 call_dup + 已有 call_1__wb2 避撞测试。
	input := []byte(`{"model":"hy4.1-flash","messages":[
		{"role":"user","content":"第1轮"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"a","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"r1"},
		{"role":"assistant","content":"完成1"},
		{"role":"user","content":"第2轮"},
		{"role":"assistant","content":null,"tool_calls":[
			{"id":"call_1","type":"function","function":{"name":"b","arguments":"{}"}},
			{"id":"call_1__wb2","type":"function","function":{"name":"c","arguments":"{}"}},
			{"id":"call_dup","type":"function","function":{"name":"d1","arguments":"{}"}},
			{"id":"call_dup","type":"function","function":{"name":"d2","arguments":"{}"}}
		]},
		{"role":"tool","tool_call_id":"call_1","content":"r2"},
		{"role":"tool","tool_call_id":"call_1__wb2","content":"r_reserved"},
		{"role":"tool","tool_call_id":"call_dup","content":"rd1"},
		{"role":"tool","tool_call_id":"call_dup","content":"rd2"}
	]}`)

	got, changed := SanitizeWorkBuddyToolHistory(input)
	if !changed {
		t.Fatal("duplicate tool_call_ids must be renamed")
	}
	assertWorkBuddyToolHistoryValid(t, got)

	var parsed struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			Content    string `json:"content"`
			ToolCalls  []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatal(err)
	}
	turn2 := parsed.Messages[5]
	// 原有的 call_1__wb2 已存在于历史中，第2轮冲突的 call_1 必须避开它，落到 call_1__wb3。
	if turn2.ToolCalls[0].ID != "call_1__wb3" || parsed.Messages[6].ToolCallID != "call_1__wb3" || parsed.Messages[6].Content != "r2" {
		t.Fatalf("cross-turn rename mismatch: call=%q tool=%q content=%q", turn2.ToolCalls[0].ID, parsed.Messages[6].ToolCallID, parsed.Messages[6].Content)
	}
	if turn2.ToolCalls[1].ID != "call_1__wb2" || parsed.Messages[7].ToolCallID != "call_1__wb2" {
		t.Fatalf("existing unique id should stay intact: call=%q tool=%q", turn2.ToolCalls[1].ID, parsed.Messages[7].ToolCallID)
	}
	if turn2.ToolCalls[2].ID != "call_dup" || turn2.ToolCalls[3].ID != "call_dup__wb2" ||
		parsed.Messages[8].ToolCallID != "call_dup" || parsed.Messages[9].ToolCallID != "call_dup__wb2" {
		t.Fatalf("same-group duplicate rename mismatch: calls=%+v tools=[%q,%q]", turn2.ToolCalls, parsed.Messages[8].ToolCallID, parsed.Messages[9].ToolCallID)
	}
}

func TestSanitizeWorkBuddyToolHistoryCleansOrphansAndPreservesTextAssistants(t *testing.T) {
	input := []byte(`{"model":"hy4.1-flash","messages":[
		{"role":"system","content":"sys"},
		{"role":"tool","tool_call_id":"orphan_head","content":"裁剪残留"},
		{"role":"user","content":"开始"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"aborted_empty","type":"function","function":{"name":"x","arguments":"{}"}}]},
		{"role":"assistant","content":"我先说明情况","tool_calls":[{"id":"aborted_with_text","type":"function","function":{"name":"y","arguments":"{}"}}]},
		{"role":"user","content":"继续"},
		{"role":"assistant","content":null,"tool_calls":[
			{"id":"ok_call","type":"function","function":{"name":"ok","arguments":"{}"}},
			{"id":"missing_result","type":"function","function":{"name":"miss","arguments":"{}"}}
		]},
		{"role":"tool","tool_call_id":"ok_call","content":"good"},
		{"role":"tool","tool_call_id":"ok_call","content":"duplicate_result"},
		{"role":"tool","tool_call_id":"stray_tail","content":"orphan_tail"}
	]}`)

	got, changed := SanitizeWorkBuddyToolHistory(input)
	if !changed {
		t.Fatal("orphan tool calls and results must be cleaned")
	}
	assertWorkBuddyToolHistoryValid(t, got)

	var parsed struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    string          `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
			ToolCalls  json.RawMessage `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatal(err)
	}
	// 期望结果：system, user("开始"), assistant("我先说明情况", 无 tool_calls), user("继续"), assistant(ok_call), tool(ok_call)
	wantRoles := []string{"system", "user", "assistant", "user", "assistant", "tool"}
	if len(parsed.Messages) != len(wantRoles) {
		t.Fatalf("messages count = %d, want %d: %s", len(parsed.Messages), len(wantRoles), got)
	}
	for i, wantRole := range wantRoles {
		if parsed.Messages[i].Role != wantRole {
			t.Fatalf("messages[%d].role = %q, want %q", i, parsed.Messages[i].Role, wantRole)
		}
	}
	if parsed.Messages[2].Content != "我先说明情况" || len(parsed.Messages[2].ToolCalls) != 0 {
		t.Fatalf("assistant with text should drop only tool_calls: %+v", parsed.Messages[2])
	}
	if parsed.Messages[5].ToolCallID != "ok_call" || parsed.Messages[5].Content != "good" {
		t.Fatalf("first valid tool result should be kept: %+v", parsed.Messages[5])
	}
}

func TestSanitizeWorkBuddyToolHistoryRespectsTurnBoundary(t *testing.T) {
	// 前一轮的未完成 tool_call 不能跨过下一条 assistant 去抢后一轮的结果。
	input := []byte(`{"model":"hy4.1-flash","messages":[
		{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},
		{"role":"user","content":"换个问题"},
		{"role":"assistant","content":null,"tool_calls":[{"id":"c2","type":"function","function":{"name":"g","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"c2","content":"ok2"}
	]}`)

	got, changed := SanitizeWorkBuddyToolHistory(input)
	if !changed {
		t.Fatal("unanswered earlier call must be cleaned")
	}
	assertWorkBuddyToolHistoryValid(t, got)

	var parsed struct {
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatal(err)
	}
	wantRoles := []string{"user", "assistant", "tool"}
	if len(parsed.Messages) != len(wantRoles) {
		t.Fatalf("messages count = %d, want %d: %s", len(parsed.Messages), len(wantRoles), got)
	}
	for i, wantRole := range wantRoles {
		if parsed.Messages[i].Role != wantRole {
			t.Fatalf("messages[%d].role = %q, want %q", i, parsed.Messages[i].Role, wantRole)
		}
	}
}

func TestIsWorkBuddyToolHistoryFailure(t *testing.T) {
	rawBody := []byte(`{"code":11148,"msg":"tool calls and tool results do not match, please start a new conversation and retry"}`)
	if !IsWorkBuddyToolHistoryFailure("workbuddy", http.StatusBadRequest, rawBody, "") {
		t.Fatal("workbuddy 400 with code=11148 body must be recognized")
	}
	if !IsWorkBuddyToolHistoryFailure("workbuddy", http.StatusBadRequest, nil, `error: code=11148 msg="tool calls and tool results do not match"`) {
		t.Fatal("workbuddy 400 with code=11148 errorMessage must be recognized")
	}
	if IsWorkBuddyToolHistoryFailure("openai", http.StatusBadRequest, rawBody, "") {
		t.Fatal("non-workbuddy channel must not match")
	}
	if IsWorkBuddyToolHistoryFailure("workbuddy", http.StatusInternalServerError, rawBody, "") {
		t.Fatal("non-400 status must not match")
	}
	gate11128 := []byte(`{"code":11128,"msg":"request illegal"}`)
	if IsWorkBuddyToolHistoryFailure("workbuddy", http.StatusBadRequest, gate11128, "code=11128") {
		t.Fatal("11128 gate rejection must not be classified as 11148 tool history error")
	}
}

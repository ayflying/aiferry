package channel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// WorkBuddy 工具调用历史兼容与 11148 根治层。
//
// WHY。WorkBuddy（CodeBuddy 网关）对 /chat/completions 的 messages 执行严格的工具配对校验，
// 不满足即返回 HTTP 400 / code=11148（"tool calls and tool results do not match"），且标明
// retry:false。长对话、多模型切换、上下文压缩或客户端插桩会产生四类常见断裂形态：
//  1. 并行调用被拆成多条背靠背的 assistant(tool_calls) 消息；
//  2. assistant(tool_calls) 与其对应 role=tool 结果之间被插入了 system/developer/user 提示；
//  3. 跨轮次或同组内出现重复的 tool_call_id；
//  4. 中断、重试或上下文裁剪后留下孤立的 tool_calls 或游离的 role=tool 结果。
//
// HOW。出站前按「合并背靠背 assistant → 重排夹杂消息 → 重复 ID 同步重命名 → 清理孤立与重复项」
// 四步顺序修复；无任何改动时原样返回输入字节，天然幂等。

type workBuddyToolMessage struct {
	raw       json.RawMessage
	fields    map[string]json.RawMessage
	role      string
	toolCalls []map[string]json.RawMessage
	toolID    string
	dirty     bool
}

// SanitizeWorkBuddyToolHistory 在发往 WorkBuddy 前修复工具调用历史配对问题。
// 返回 false 表示消息历史已满足配对约束或无需改写，调用方可直接沿用原请求体字节。
func SanitizeWorkBuddyToolHistory(body []byte) ([]byte, bool) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return body, false
	}
	var rawMessages []json.RawMessage
	if err := json.Unmarshal(payload["messages"], &rawMessages); err != nil || len(rawMessages) == 0 {
		return body, false
	}

	msgs := parseWorkBuddyToolMessages(rawMessages)
	changed := false

	var stepChanged bool
	msgs, stepChanged = mergeWorkBuddyToolCallAssistants(msgs)
	changed = changed || stepChanged

	msgs, stepChanged = repackWorkBuddyToolResultBlocks(msgs)
	changed = changed || stepChanged

	msgs, stepChanged = dedupeWorkBuddyToolCallIDs(msgs)
	changed = changed || stepChanged

	msgs, stepChanged = cleanupWorkBuddyUnmatchedTools(msgs)
	changed = changed || stepChanged

	if !changed {
		return body, false
	}
	encodedMessages := make([]json.RawMessage, 0, len(msgs))
	for _, msg := range msgs {
		encodedMessages = append(encodedMessages, msg.encode())
	}
	payload["messages"], _ = json.Marshal(encodedMessages)
	result, err := json.Marshal(payload)
	if err != nil {
		return body, false
	}
	return result, true
}

// IsWorkBuddyToolHistoryFailure 判断上游拒绝是否属于 WorkBuddy 工具历史配对错误（code=11148）。
// 该错误由请求体历史结构决定，更换同渠道密钥或备用地址必然重演，不应重试或扣减账号健康分。
func IsWorkBuddyToolHistoryFailure(channelType string, status int, body []byte, errorMessage string) bool {
	if channelType != "workbuddy" || status != http.StatusBadRequest {
		return false
	}
	if bytes.Contains(body, []byte(`"code":11148`)) ||
		bytes.Contains(body, []byte(`"code": 11148`)) ||
		bytes.Contains(body, []byte(`code=11148`)) {
		return true
	}
	lowerBody := strings.ToLower(string(body))
	if strings.Contains(lowerBody, "tool calls and tool results do not match") {
		return true
	}
	lowerMsg := strings.ToLower(errorMessage)
	return strings.Contains(lowerMsg, "code=11148") ||
		strings.Contains(lowerMsg, "tool calls and tool results do not match")
}

func parseWorkBuddyToolMessages(rawMessages []json.RawMessage) []*workBuddyToolMessage {
	msgs := make([]*workBuddyToolMessage, 0, len(rawMessages))
	for _, raw := range rawMessages {
		item := &workBuddyToolMessage{raw: raw}
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) == nil && fields != nil {
			item.fields = fields
			var role string
			_ = json.Unmarshal(fields["role"], &role)
			item.role = strings.ToLower(strings.TrimSpace(role))
			if item.role == "assistant" {
				item.toolCalls = parseToolCallObjects(fields["tool_calls"])
			} else if item.role == "tool" {
				var id string
				_ = json.Unmarshal(fields["tool_call_id"], &id)
				item.toolID = strings.TrimSpace(id)
			}
		}
		msgs = append(msgs, item)
	}
	return msgs
}

func parseToolCallObjects(raw json.RawMessage) []map[string]json.RawMessage {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return nil
	}
	calls := make([]map[string]json.RawMessage, 0, len(items))
	for _, item := range items {
		var obj map[string]json.RawMessage
		if json.Unmarshal(item, &obj) == nil && obj != nil {
			calls = append(calls, obj)
		}
	}
	return calls
}

func (m *workBuddyToolMessage) hasToolCalls() bool {
	return m.role == "assistant" && len(m.toolCalls) > 0
}

func (m *workBuddyToolMessage) setToolCalls(calls []map[string]json.RawMessage) {
	m.toolCalls = calls
	if len(calls) == 0 {
		delete(m.fields, "tool_calls")
	} else {
		m.fields["tool_calls"], _ = json.Marshal(calls)
	}
	m.dirty = true
}

func (m *workBuddyToolMessage) setToolCallID(id string) {
	m.toolID = id
	m.fields["tool_call_id"], _ = json.Marshal(id)
	m.dirty = true
}

func (m *workBuddyToolMessage) encode() json.RawMessage {
	if !m.dirty || m.fields == nil {
		return m.raw
	}
	encoded, err := json.Marshal(m.fields)
	if err != nil {
		return m.raw
	}
	return encoded
}

func toolCallObjectID(call map[string]json.RawMessage) string {
	var id string
	_ = json.Unmarshal(call["id"], &id)
	return strings.TrimSpace(id)
}

func setToolCallObjectID(call map[string]json.RawMessage, id string) {
	call["id"], _ = json.Marshal(id)
}

// mergeWorkBuddyToolCallAssistants 合并背靠背且都携带 tool_calls 的 assistant 消息。
// 部分转换路径会把并行工具调用拆成多条相邻 assistant，导致上游校验工具组归属失败。
func mergeWorkBuddyToolCallAssistants(msgs []*workBuddyToolMessage) ([]*workBuddyToolMessage, bool) {
	out := make([]*workBuddyToolMessage, 0, len(msgs))
	changed := false
	for _, msg := range msgs {
		if msg.hasToolCalls() && len(out) > 0 && out[len(out)-1].hasToolCalls() {
			prev := out[len(out)-1]
			mergedCalls := append(prev.toolCalls, msg.toolCalls...)
			prev.setToolCalls(mergedCalls)
			mergeOptionalMessageContent(prev, msg)
			mergeOptionalStringField(prev, msg, "reasoning_content")
			mergeOptionalStringField(prev, msg, "reasoning")
			changed = true
			continue
		}
		out = append(out, msg)
	}
	if !changed {
		return msgs, false
	}
	return out, true
}

func mergeOptionalMessageContent(target, incoming *workBuddyToolMessage) {
	if !hasNonEmptyJSONContent(incoming.fields["content"]) {
		return
	}
	if !hasNonEmptyJSONContent(target.fields["content"]) {
		target.fields["content"] = incoming.fields["content"]
		target.dirty = true
		return
	}
	var leftText, rightText string
	if json.Unmarshal(target.fields["content"], &leftText) == nil &&
		json.Unmarshal(incoming.fields["content"], &rightText) == nil {
		target.fields["content"], _ = json.Marshal(leftText + "\n\n" + rightText)
		target.dirty = true
		return
	}
	parts := append(contentToParts(target.fields["content"]), contentToParts(incoming.fields["content"])...)
	if len(parts) > 0 {
		target.fields["content"], _ = json.Marshal(parts)
		target.dirty = true
	}
}

func contentToParts(raw json.RawMessage) []json.RawMessage {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		part, _ := json.Marshal(map[string]string{"type": "text", "text": text})
		return []json.RawMessage{part}
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) == nil {
		return parts
	}
	return nil
}

func mergeOptionalStringField(target, incoming *workBuddyToolMessage, field string) {
	var right string
	if json.Unmarshal(incoming.fields[field], &right) != nil || strings.TrimSpace(right) == "" {
		return
	}
	var left string
	if json.Unmarshal(target.fields[field], &left) != nil || strings.TrimSpace(left) == "" {
		target.fields[field] = incoming.fields[field]
		target.dirty = true
		return
	}
	target.fields[field], _ = json.Marshal(left + "\n\n" + right)
	target.dirty = true
}

// repackWorkBuddyToolResultBlocks 把夹在 assistant(tool_calls) 与其对应 tool 结果之间的
// 插入消息（system/developer 提示、拆出的图片 user 消息等）挪到本批 tool 结果之后。
// 扫描严格限定在遇到下一条 assistant 之前，绝不跨越对话轮次边界。
func repackWorkBuddyToolResultBlocks(msgs []*workBuddyToolMessage) ([]*workBuddyToolMessage, bool) {
	out := make([]*workBuddyToolMessage, 0, len(msgs))
	changed := false
	for i := 0; i < len(msgs); {
		if !msgs[i].hasToolCalls() {
			out = append(out, msgs[i])
			i++
			continue
		}
		wantCounts := make(map[string]int, len(msgs[i].toolCalls))
		for _, call := range msgs[i].toolCalls {
			if id := toolCallObjectID(call); id != "" {
				wantCounts[id]++
			}
		}
		if len(wantCounts) == 0 {
			out = append(out, msgs[i])
			i++
			continue
		}
		// 先向前探测到下一条 assistant 为止，确定本轮最后一个匹配 tool 结果的位置，
		// 仅重排该区间内被夹住的消息；区间外的后续 user/system 消息保持原位不动。
		remaining := make(map[string]int, len(wantCounts))
		for id, count := range wantCounts {
			remaining[id] = count
		}
		lastMatch := -1
		matchedIdx := make(map[int]bool)
		for j := i + 1; j < len(msgs); j++ {
			if msgs[j].role == "assistant" {
				break
			}
			if msgs[j].role == "tool" && msgs[j].toolID != "" && remaining[msgs[j].toolID] > 0 {
				remaining[msgs[j].toolID]--
				matchedIdx[j] = true
				lastMatch = j
			}
		}
		if lastMatch == -1 {
			out = append(out, msgs[i])
			i++
			continue
		}
		out = append(out, msgs[i])
		var results, deferred []*workBuddyToolMessage
		for j := i + 1; j <= lastMatch; j++ {
			if matchedIdx[j] {
				if len(deferred) > 0 {
					changed = true
				}
				results = append(results, msgs[j])
			} else {
				deferred = append(deferred, msgs[j])
			}
		}
		out = append(out, results...)
		out = append(out, deferred...)
		i = lastMatch + 1
	}
	if !changed {
		return msgs, false
	}
	return out, true
}

// dedupeWorkBuddyToolCallIDs 消除跨轮次与同组内重复的 tool_call_id：按组内顺序 1-to-1
// 匹配 tool 结果，若 ID 已被前序调用占用，则同步改写 call.id 与对应 tool.tool_call_id。
func dedupeWorkBuddyToolCallIDs(msgs []*workBuddyToolMessage) ([]*workBuddyToolMessage, bool) {
	allKnown := make(map[string]bool)
	for _, msg := range msgs {
		if msg.hasToolCalls() {
			for _, call := range msg.toolCalls {
				if id := toolCallObjectID(call); id != "" {
					allKnown[id] = true
				}
			}
		} else if msg.role == "tool" && msg.toolID != "" {
			allKnown[msg.toolID] = true
		}
	}

	used := make(map[string]bool)
	changed := false
	for i := 0; i < len(msgs); i++ {
		if !msgs[i].hasToolCalls() {
			continue
		}
		// 收集紧随当前 assistant 的连续 tool 消息段。
		toolEnd := i + 1
		for toolEnd < len(msgs) && msgs[toolEnd].role == "tool" {
			toolEnd++
		}
		consumedTool := make([]bool, toolEnd-(i+1))
		callsChanged := false
		for _, call := range msgs[i].toolCalls {
			oldID := toolCallObjectID(call)
			if oldID == "" {
				continue
			}
			// 在紧随的连续 tool 段中找第一条尚未配对的同 ID 结果。
			matchOffset := -1
			for offset := 0; offset < len(consumedTool); offset++ {
				if !consumedTool[offset] && msgs[i+1+offset].toolID == oldID {
					matchOffset = offset
					break
				}
			}
			if matchOffset == -1 {
				// 找不到配对结果的孤立 call 留给 cleanup 阶段处理。
				continue
			}
			consumedTool[matchOffset] = true
			if !used[oldID] {
				used[oldID] = true
				continue
			}
			newID := nextUniqueWorkBuddyCallID(oldID, used, allKnown)
			used[newID] = true
			allKnown[newID] = true
			setToolCallObjectID(call, newID)
			msgs[i+1+matchOffset].setToolCallID(newID)
			callsChanged = true
			changed = true
		}
		if callsChanged {
			msgs[i].setToolCalls(msgs[i].toolCalls)
		}
		i = toolEnd - 1
	}
	return msgs, changed
}

func nextUniqueWorkBuddyCallID(base string, used, allKnown map[string]bool) string {
	for seq := 2; ; seq++ {
		candidate := fmt.Sprintf("%s__wb%d", base, seq)
		if !used[candidate] && !allKnown[candidate] {
			return candidate
		}
	}
}

// cleanupWorkBuddyUnmatchedTools 强制每条 assistant.tool_calls 与紧随其后的连续 role=tool
// 严格一一配对：移除没有结果的孤立 tool_calls、游离的孤儿 role=tool 与同组重复结果。
func cleanupWorkBuddyUnmatchedTools(msgs []*workBuddyToolMessage) ([]*workBuddyToolMessage, bool) {
	out := make([]*workBuddyToolMessage, 0, len(msgs))
	changed := false
	for i := 0; i < len(msgs); {
		msg := msgs[i]
		if msg.role == "tool" {
			// 未紧跟在带 tool_calls 的 assistant 之后，属于游离孤儿结果，直接剔除。
			changed = true
			i++
			continue
		}
		if !msg.hasToolCalls() {
			out = append(out, msg)
			i++
			continue
		}
		toolEnd := i + 1
		for toolEnd < len(msgs) && msgs[toolEnd].role == "tool" {
			toolEnd++
		}
		// 统计紧随 tool 块中出现过的非空 tool_call_id。
		availableResults := make(map[string]bool, toolEnd-(i+1))
		for j := i + 1; j < toolEnd; j++ {
			if msgs[j].toolID != "" {
				availableResults[msgs[j].toolID] = true
			}
		}
		keptCalls := make([]map[string]json.RawMessage, 0, len(msg.toolCalls))
		keptCallIDs := make(map[string]bool, len(msg.toolCalls))
		for _, call := range msg.toolCalls {
			id := toolCallObjectID(call)
			if id == "" || keptCallIDs[id] || !availableResults[id] {
				changed = true
				continue
			}
			keptCallIDs[id] = true
			keptCalls = append(keptCalls, call)
		}
		keptTools := make([]*workBuddyToolMessage, 0, len(keptCallIDs))
		emittedToolIDs := make(map[string]bool, len(keptCallIDs))
		for j := i + 1; j < toolEnd; j++ {
			id := msgs[j].toolID
			if id == "" || !keptCallIDs[id] || emittedToolIDs[id] {
				changed = true
				continue
			}
			emittedToolIDs[id] = true
			keptTools = append(keptTools, msgs[j])
		}
		if len(keptCalls) != len(msg.toolCalls) {
			msg.setToolCalls(keptCalls)
		}
		if len(keptCalls) > 0 {
			out = append(out, msg)
			out = append(out, keptTools...)
		} else if assistantHasVisiblePayload(msg) {
			// 孤立 tool_calls 清空后若仍带正文或思考内容，保留为普通 assistant 消息。
			out = append(out, msg)
		} else {
			// 仅剩空壳 assistant 时移除，避免向严格上游发送空消息。
			changed = true
		}
		i = toolEnd
	}
	if !changed {
		return msgs, false
	}
	return out, true
}

func assistantHasVisiblePayload(msg *workBuddyToolMessage) bool {
	if msg.fields == nil {
		return false
	}
	if hasNonEmptyJSONContent(msg.fields["content"]) {
		return true
	}
	for _, field := range []string{"reasoning_content", "reasoning", "refusal"} {
		var text string
		if json.Unmarshal(msg.fields[field], &text) == nil && strings.TrimSpace(text) != "" {
			return true
		}
	}
	return false
}

func hasNonEmptyJSONContent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var text string
	if json.Unmarshal(trimmed, &text) == nil {
		return strings.TrimSpace(text) != ""
	}
	var parts []json.RawMessage
	if json.Unmarshal(trimmed, &parts) == nil {
		return len(parts) > 0
	}
	return true
}

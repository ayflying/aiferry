package protocol

import (
	"encoding/json"
	"strings"
	"time"
)

func responsesResponseToChat(body []byte) []byte {
	source, err := decodeProtocolObject(body)
	if err != nil {
		return body
	}
	message := map[string]any{"role": "assistant"}
	var (
		content   strings.Builder
		refusal   string
		toolCalls []any
	)
	for _, value := range arrayValue(source["output"]) {
		item, ok := objectValue(value)
		if !ok {
			continue
		}
		switch stringValue(item["type"]) {
		case "message":
			for _, partValue := range arrayValue(item["content"]) {
				part, ok := objectValue(partValue)
				if !ok {
					continue
				}
				switch stringValue(part["type"]) {
				case "output_text", "input_text", "text":
					content.WriteString(stringValue(part["text"]))
				case "refusal":
					refusal += stringValue(part["refusal"])
				}
			}
		case "function_call":
			// call_id 是与 function_call_output 对应的键；部分上游只填了条目 id，
			// 缺失时回退到 id，避免工具调用拿到空 id 后客户端无法回填结果。
			toolCalls = append(toolCalls, map[string]any{
				"id":   stringOr(item["call_id"], stringValue(item["id"])),
				"type": "function",
				"function": map[string]any{
					"name":      stringValue(item["name"]),
					"arguments": stringValue(item["arguments"]),
				},
			})
		}
	}
	if content.Len() > 0 || len(toolCalls) == 0 {
		message["content"] = content.String()
	} else {
		message["content"] = nil
	}
	if refusal != "" {
		message["refusal"] = refusal
	}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
	}
	finishReason := "stop"
	if len(toolCalls) > 0 {
		finishReason = "tool_calls"
	} else if stringValue(source["status"]) == "incomplete" {
		finishReason = "length"
	}
	target := map[string]any{
		"id":      stringValue(source["id"]),
		"object":  "chat.completion",
		"created": protocolCreated(source, "created_at"),
		"model":   stringValue(source["model"]),
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finishReason}},
	}
	if usage, ok := objectValue(source["usage"]); ok {
		target["usage"] = responseUsageToChat(usage)
	}
	result, err := json.Marshal(target)
	if err != nil {
		return body
	}
	return result
}

func chatResponseToResponses(body []byte) []byte {
	source, err := decodeProtocolObject(body)
	if err != nil {
		return body
	}
	output := make([]any, 0)
	for _, value := range arrayValue(source["choices"]) {
		choice, ok := objectValue(value)
		if !ok {
			continue
		}
		message, ok := objectValue(choice["message"])
		if !ok {
			continue
		}
		content := chatContentToResponseOutput(message["content"])
		if refusal := stringValue(message["refusal"]); refusal != "" {
			content = append(content, map[string]any{"type": "refusal", "refusal": refusal})
		}
		output = append(output, map[string]any{"type": "message", "role": stringOr(message["role"], "assistant"), "status": "completed", "content": content})
		for _, toolValue := range arrayValue(message["tool_calls"]) {
			tool, ok := objectValue(toolValue)
			if !ok {
				continue
			}
			function, _ := objectValue(tool["function"])
			output = append(output, map[string]any{"type": "function_call", "call_id": stringValue(tool["id"]), "name": stringValue(function["name"]), "arguments": stringValue(function["arguments"]), "status": "completed"})
		}
	}
	// 上游 Chat 回包没有任何可交付的输出（choices 缺失或为空、message 不成形）时，
	// 不能合成一个「已成功完成、output 为空」的 Responses 响应。Codex 等客户端会把它
	// 当成结构化错误原样展示（error: created_at=... id="" model="" object="response"
	// output=[] status="completed"），既没有可读原因，也无法据此重试。这里改为返回
	// 明确的错误体，让客户端拿到可读的失败原因。
	if len(output) == 0 {
		return encodeProtocolError(upstreamEmptyCompletionMessage)
	}
	target := map[string]any{
		"id":         stringOr(source["id"], generatedResponseID()),
		"object":     "response",
		"created_at": protocolCreated(source, "created"),
		"status":     "completed",
		"model":      stringValue(source["model"]),
		"output":     output,
	}
	if usage, ok := objectValue(source["usage"]); ok {
		target["usage"] = chatUsageToResponse(usage)
	}
	result, err := json.Marshal(target)
	if err != nil {
		return body
	}
	return result
}

// upstreamEmptyCompletionMessage 是「上游 Chat 回包没有产生任何输出」时对外的失败原因。
// 文案要能直接指向可操作的方向：这是上游/渠道侧的空回包，不是客户端请求有误。
const upstreamEmptyCompletionMessage = "上游返回了空响应：Chat Completions 回包中没有 choices 或消息内容，无法转换为 Responses 输出"

// encodeProtocolError 生成 OpenAI 风格的错误体。协议转换层发现无法交付的响应时用它
// 替换结果，客户端据此展示可读的失败原因而不是一个畸形的成功响应。
func encodeProtocolError(message string) []byte {
	result, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "upstream_error",
			"code":    "empty_completion",
		},
	})
	if err != nil {
		return []byte(`{"error":{"message":"` + upstreamEmptyCompletionMessage + `","type":"upstream_error","code":"empty_completion"}}`)
	}
	return result
}

// generatedResponseID 在没有上游 id 时给出一个稳定前缀的响应标识，避免客户端拿到空 id。
func generatedResponseID() string {
	return "resp_aiferry"
}

func chatContentToResponseOutput(value any) []any {
	if text, ok := value.(string); ok {
		return []any{map[string]any{"type": "output_text", "text": text}}
	}
	result := make([]any, 0)
	for _, itemValue := range arrayValue(value) {
		item, ok := objectValue(itemValue)
		if !ok {
			continue
		}
		if stringValue(item["type"]) == "text" {
			result = append(result, map[string]any{"type": "output_text", "text": stringValue(item["text"])})
			continue
		}
		result = append(result, item)
	}
	return result
}

func responseUsageToChat(usage map[string]any) map[string]any {
	target := copyProtocolFields(usage, "total_tokens")
	if value, exists := usage["input_tokens"]; exists {
		target["prompt_tokens"] = value
	}
	if value, exists := usage["output_tokens"]; exists {
		target["completion_tokens"] = value
	}
	if details, ok := objectValue(usage["input_tokens_details"]); ok {
		target["prompt_tokens_details"] = details
	}
	return target
}

func chatUsageToResponse(usage map[string]any) map[string]any {
	target := copyProtocolFields(usage, "total_tokens")
	if value, exists := usage["prompt_tokens"]; exists {
		target["input_tokens"] = value
	}
	if value, exists := usage["completion_tokens"]; exists {
		target["output_tokens"] = value
	}
	var inputDetails map[string]any
	if details, ok := objectValue(usage["prompt_tokens_details"]); ok {
		inputDetails = make(map[string]any, len(details))
		for k, v := range details {
			inputDetails[k] = v
		}
	}
	// 部分 Chat 上游（如混元 / DeepSeek / WorkBuddy）在顶层给出 prompt_cache_hit_tokens，
	// 而 prompt_tokens_details 缺失或 cached_tokens 为 0；转 Responses 时补齐到
	// input_tokens_details.cached_tokens，避免 Responses 客户端看到 0 缓存命中。
	if hit, ok := positiveJSONNumber(usage["prompt_cache_hit_tokens"]); ok {
		if _, hasPositive := positiveJSONNumber(inputDetails["cached_tokens"]); !hasPositive {
			if inputDetails == nil {
				inputDetails = make(map[string]any, 1)
			}
			inputDetails["cached_tokens"] = hit
		}
	}
	if len(inputDetails) > 0 {
		target["input_tokens_details"] = inputDetails
	}
	return target
}

func positiveJSONNumber(value any) (any, bool) {
	switch number := value.(type) {
	case float64:
		return value, number > 0
	case int:
		return value, number > 0
	case int64:
		return value, number > 0
	case uint64:
		return value, number > 0
	default:
		return nil, false
	}
}

func protocolCreated(payload map[string]any, field string) int64 {
	if value, ok := payload[field].(float64); ok && value > 0 {
		return int64(value)
	}
	return time.Now().Unix()
}

# 协议自动转换（Chat Completions / Responses / Anthropic Messages）

## 什么时候会转换

客户端端点与上游端点不一致时，网关自动转换请求与响应，客户端不需要感知：

| 客户端请求 | 上游端点 | 转换方向 |
| --- | --- | --- |
| `/v1/chat/completions` | `/responses` | `chat_to_responses`（GPT 系模型或声明原生 Responses 的渠道默认走这条） |
| `/v1/responses` | `/chat/completions` | `responses_to_chat`（Responses 客户端访问只提供 Chat 能力的上游，如 `opencode_go`、`commandcode` 等） |
| `/v1/chat/completions` | `/v1/messages`（或渠道 `messagesPath`） | `chat_to_anthropic`（Chat 客户端访问 Anthropic Messages 上游或命中全局 `messagesModels` 名单的模型） |
| `/v1/responses` | `/v1/messages`（或渠道 `messagesPath`） | `responses_to_anthropic`（Responses 客户端访问 Anthropic Messages 上游或命中全局 `messagesModels` 名单的模型） |

只有在「首选方案失败且错误表明端点不被支持」时才会回退到直通（见 `protocol.ShouldFallback`）。
失败日志与用量明细里会记录实际使用的转换方向。

### Anthropic Messages 目标路由与路径覆盖

- **渠道类型声明**：渠道类型的 `protocol.messagesPath` 可声明自定义相对路径或完整 URL（例如聚合网关把 Messages 挂在独立前缀下），留空时缺省为 `/v1/messages`。
- **全局模型名单**：在「系统设置 → 路由可靠性」中配置 `messagesModels`（支持 `claude-*` 这类前缀通配或精确模型名）；启用协议转换的渠道命中名单后会自动经 `chat_to_anthropic` / `responses_to_anthropic` 转发，无需逐个修改渠道类型。
- 转换代码位于 `internal/logic/protocol/anthropic_request.go`、`anthropic_response.go` 与 `anthropic_stream.go`，完整覆盖文本、思考块（`thinking`）、工具调用与流式 SSE 事件映射。

## 开关：关闭协议转换

转换由 `internal/logic/relay/protocol_attempt.go` 的 `attempt` 按两级开关决定：

| 级别 | 位置 | 语义 |
| --- | --- | --- |
| 全局 | 系统设置 → 协议转换（`protocolConversionEnabled`，存 `system_settings` 的 `channel_resilience`） | 默认启用；关闭后所有渠道直连客户端声明的端点 |
| 渠道 | 渠道 → 高级配置 → 协议转换（`advanced_config.protocolConversion`） | 三态：`null` 跟随系统、`true` 强制启用、`false` 强制关闭 |

渠道级优先于全局。关闭时 `preferredProtocolPlan` 直接返回 `protocol.DirectPlan`，
且 `attempt` **不再回退到转换端点**——`AlternatePlan` 给出的备选端点必然要求转换，
继续回退等于绕过开关。因此若某上游只支持 Responses 端点，关闭后它的 Chat 请求会直接
收到该端点的原始错误，而不是被默默转成 Chat 再重试。

用途是排查「转换引入的问题」。典型场景：客户端报工具调用参数序列化异常
（多个并行调用的参数被拼成一个 JSON、工具名对不上）。关掉开关后用同一 prompt 复测，
若恢复正常即可确认问题出在转换环节；若仍异常，则问题在上游或客户端。

读取失败一律按未声明处理（fail-open）：系统设置缺字段时默认 `true`，渠道类型配置
读取异常时回退按模型名推断，都不阻断转发。

## 两种协议的形态差异

同一段对话，两种协议的表示方式完全不同：

| 语义 | Chat Completions | Responses |
| --- | --- | --- |
| 助手文本 | `assistant` 消息的 `content` | `message` 输入项（`content` 为 `output_text` 数组） |
| 工具调用 | 挂在 `assistant` 消息的 `tool_calls` 数组 | 独立的 `function_call` 输入项（`call_id` + `name` + `arguments`） |
| 工具结果 | `role=tool` 消息（`tool_call_id`） | 独立的 `function_call_output` 输入项（`call_id`） |
| 思考内容 | `reasoning_content` / `reasoning` 字段 | 独立的 `reasoning` 输入项（`summary` / `content`） |

Chat 侧「一次工具调用」是 assistant 消息的一部分，Responses 侧则被拆成平级的多个输入项，
因此转换时要解决**拆分与合并**两个方向的问题。

## 实现要点

转换代码集中在 `internal/logic/protocol/`：`request.go`（请求，`responsesInputToChat` /
`chatToolCallsToResponses`）、`response.go`、`stream.go`、`protocol.go`（计划与入口）。

`responsesInputToChat` 的规则：

1. **`function_call` → assistant 的 `tool_calls`**。`call_id` 是与 `function_call_output`
   对应的键（`id` 仅在客户端只填了 `id` 时兜底），两边的 id 必须一一对应，否则上游会报
   「工具结果找不到对应的工具调用」。
2. **合并**。相邻的 `function_call`（并行调用）合成一条 assistant 消息的多个 `tool_calls`；
   紧邻其前的 assistant 文本消息也一并合并，还原成 Chat 里「content + tool_calls」的单条消息。
3. **`reasoning` 输入项回填成 `reasoning_content`**。挂到随后那条 assistant 消息上：开启思考的
   上游（DeepSeek/Kimi 等）要求发生过工具调用后必须原样回传思考，否则直接 400。只写标准字段
   `reasoning_content`，不回写聚合方言 `reasoning`；`summary` 与 `content` 两种形态都认，
   内容为空时不写字段（对非思考模型保持无副作用）。
4. **工具调用 id 兜底**。上游 `call_id` 缺失时回退条目 `id`；Chat 侧 `tool_calls[].id` 缺失时
   按出现顺序补 `call_aiferry_N`，两端 id 必须一致，否则客户端回填结果时找不到对应调用。
5. **未知输入项直接跳过**。`local_shell_call`、`computer_call` 等在 Chat 侧没有对应形态，
   跳过它们；早期实现会把它们降级成 `{"role":"user","content":null}`，等于往对话里注入一条空
   用户消息，破坏对话结构。

### 流式响应的并行工具调用

`responsesToChat` 把 Responses 的平级 `function_call` 输出项还原成 Chat 的
`tool_calls[]` 增量，两个约束必须同时满足，否则客户端会把并行调用读错：

1. **下标从 0 起连续分配**，不能照搬上游 `output_index`。Responses 的 `output_index`
   会把 message、reasoning 等输出项一起计入，透传会在客户端留下空洞。
2. **`item.id` 与 `call_id` 作为别名指向同一个下标**。`response.output_item.added`
   同时带 `item.id` 与 `call_id`，而部分上游的 `response.function_call_arguments.delta`
   只带 `item_id`、不带 `call_id`。只认单一键会把同一次调用的「名称」与「参数」算成
   两次调用、落到两个下标上：客户端看到的是多个工具的参数被拼进一个 JSON
   （`Unexpected non-whitespace character after JSON`），且工具名对不上
   （`Tool not found in agent cli`）。

工具名每个调用只发送一次：上游会重复下发 `output_item.added`，重复发送会让客户端把
`function.name` 按增量拼成 `PowerShellPowerShell`。

### 流式响应的思考内容

思考内容在两个方向都要转换，否则 Codex 这类 Responses 客户端接思考模型时看不到思考过程：

| 方向 | 上游事件 / 字段 | 客户端收到的形态 |
| --- | --- | --- |
| 上游是 Responses | `response.reasoning_summary_text.delta`、`response.reasoning_text.delta` | `choices[0].delta.reasoning_content` |
| 上游是 Chat | `choices[0].delta.reasoning_content`（或 `reasoning`） | `response.reasoning_summary_text.delta` + 收尾的 `output_item.done` |

`output_index` 的分配规则：思考项先到就占 0、消息项顺延到 1，工具调用再从 2 起；
少数上游先发正文后补思考时顺序反转，此时由 `reasoningAfterMessage` 记录，`output` 数组
顺序与下标同步反转。思考项未申报时不产生任何 reasoning 事件，非思考模型行为保持原样。

## 验证

```bash
go test ./internal/logic/protocol/...
```

覆盖用例：`TestResponsesRequestToChat`、`TestResponsesToolContinuationToChatRestoresToolCalls`、
`TestResponsesUnknownInputItemDoesNotBecomeUserMessage`、`TestChatToolContinuationToResponsesIncludesFunctionCallItems`
（反向转换）、`TestResponsesStreamDoesNotRepeatToolName`、`TestResponsesStreamKeepsParallelToolIndexes`、
`TestResponsesStreamMatchesToolArgumentsByItemID`（delta 只带 item_id 时的下标一致性）、
`TestResponsesReasoningBackfillsReasoningContent`、`TestResponsesReasoningAcceptsContentParts`、
`TestResponsesEmptyReasoningWritesNothing`、`TestResponsesReasoningDeltasBecomeChatReasoningContent`、
`TestChatReasoningContentBecomesResponsesReasoning`、`TestChatWithoutReasoningSkipsReasoningItem`、
`TestChatAggregateReasoningDialectIsConverted`、`TestChatReasoningShiftsToolOutputIndex`、
`TestResponsesToolCallFallsBackToItemID`、`TestChatToolCallsToResponsesFillsMissingID`。

开关相关：`TestProtocolConversionDisabledPinsClientEndpoint`（relay 侧）、
`TestParseAdvancedConfigProtocolConversionThreeStates`（渠道配置三态解析）。

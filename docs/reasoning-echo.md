# thinking 模式的思考字段与正文污染守卫

## 思考字段透传规则

网关对思考内容不做存储或回填，所有模型共用统一透传路径：

- **请求侧**：客户端历史中的 `reasoning_content` / `reasoning` 原样透传，不读 Redis 存档、不补空串、不改名；Responses 转 Chat 时将 `reasoning` 输入项还原为对应 assistant 消息的 `reasoning_content`（见 `docs/protocol-conversion.md`）。
- **响应侧**：上游返回的思考字段原样交付客户端；历史渠道 JSON 中残留的 `reasoningToContent` 字段在解析时静默丢弃（`internal/logic/channel/advanced.go`）。

## 正文污染守卫（`internal/logic/relay/content_guard.go`）

仅对上游 `/chat/completions` 响应生效，避免上游把客户端内部协议标记写进正文后污染后续会话历史：

- **拦截范围**：正文开头（忽略前导空白，兼容 `\u003c` 转义尖括号与分片截断）出现客户端内部标记或摘要信封——如 `<tool_result …>`、`<tool_calls>`、`<tool invoke …>`、`｜…｜` DSML 标记、`<summary>…</summary>` 等——判定为上游坏响应，不交付给客户端，交回候选循环切换或重试。
- **刻意放行**：`<compacted-summary>` 为客户端上下文压缩的正常产物，不拦截；思考标签（`<thinking>` / `<analysis>`）不再搬移或改写。
- **覆盖场景**：无论上游是否同时返回了非空 `reasoning_content`，均会检查一次正文首段形态；流式响应在确认安全前做有界缓冲，避免已下发脏数据导致客户端中断。

相关单测见 `internal/logic/relay/content_guard_test.go`、`content_guard_analysis_test.go`。

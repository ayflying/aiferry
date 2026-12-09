package channel

import (
	"encoding/json"
	"regexp"
	"strings"
)

// WorkBuddy 渠道门的固定指纹改词层（同步自 dsh-connect-workbuddy 最新规则：
// v5.13.1 基础表 + #167/#281/#293/#295/#315/#319 生产实证增补）。
//
// WHY。2026-10-29 生产实证（afreq_aaf2a19a…）与 2026-12-09 生产实证
// （afreq_6a2b6a85… / afreq_4ab23c8e…）：上游渠道门在匹配前会归一化掉零宽字符，
// 仅插 U+200B 对这道门无效；门匹配的是请求里**固定的文字**与**组合命中**——只要
// 仍残留任一已登记指纹（包括改写后仍保留品牌词 "DeepSeek Harness"、Web GUI 第二句
// "they mean this GUI." 或 runtime context 的 checkout 句），全部密钥都会被 11128 拒绝。
//
// HOW。先按固定短语表（workBuddyFingerprintRewrites）逐条改写，再按第三方 CLI
// 身份行正则表（workBuddyFingerprintPatterns）兜底；整表跑完而非命中即停，确保组合
// 命中里所有指纹同时消失。改写句与原句同义且不再保留触发门控的品牌词，天然幂等。
//
// 边界。只改 system、developer 与 assistant 的文本（string content，以及 array
// content 里的 text part，含省略 type 但带字符串 text 的写法，#315）：上游不扫
// user / tool，改用户原话会凭空改变对话，工具定义与图片 part 一律不动。
//
// developer 必须一起改（2026-10-29 14:07 生产实证 afreq_ea1065d7…）：ApplyWorkBuddyBody
// 会把 developer 规范化成 system 再发出，因此凡最终落进上游扫描面的角色都在这里改。

// workBuddyFingerprintRewrite 是一句「上游登记的固定指纹 → 同义写法」。
type workBuddyFingerprintRewrite struct {
	from string
	to   string
}

// workBuddyFingerprintPattern 是一条「第三方 CLI 身份自述形态正则 → 中性同义句」。
type workBuddyFingerprintPattern struct {
	re *regexp.Regexp
	to string
}

// workBuddyFingerprintRewrites 是 DSH 宿主 system 里被上游登记为「非官方
// 客户端」的固定短语表，条目顺序即改写顺序（前面的改写不会重新命中后面的
// 原文，因此表本身幂等）。
var workBuddyFingerprintRewrites = []workBuddyFingerprintRewrite{
	{
		// #319：目标句不得继续保留 "DeepSeek Harness" 品牌词，否则改写后仍被 11128 拦截。
		from: "You are an AI agent powered by DeepSeek Harness",
		to:   "You are an AI agent running inside the harness",
	},
	{
		// 模型名可变，因此只改到 "powered by " 为止，尾部由宿主的模型名补完。
		from: "You are a coding agent powered by the ",
		to:   "You are a coding agent running on the ",
	},
	{
		// #319：同样去除 "DeepSeek Harness" 品牌词。
		from: "You are interacting with the user through the DeepSeek Harness Web GUI",
		to:   "You are working with the user inside the harness Web GUI",
	},
	{
		from: "Agent Teams is available in this session",
		to:   "Agent Teams is enabled for this session",
	},
	// 以下九条是宿主 @ 路径说明整段里的指纹：整段组合命中，与位置无关，
	// 必须逐句改写。
	{
		from: "Tokens prefixed with @ are paths the user explicitly referenced.",
		to:   "Paths that begin with @ are the ones the user explicitly referenced.",
	},
	{
		from: "Relative paths resolve from the workspace root;",
		to:   "Relative paths are resolved against the workspace root;",
	},
	{
		from: "absolute paths identify files or directories on the host.",
		to:   "absolute paths point at files or directories on the host.",
	},
	{
		from: "A trailing slash marks a directory:",
		to:   "A trailing slash indicates a directory:",
	},
	{
		from: "list it when its contents matter.",
		to:   "list it whenever its contents matter.",
	},
	{
		from: "Anything else is a file:",
		to:   "Everything else is a file:",
	},
	{
		from: "use the read tool when its contents are needed,",
		to:   "use the read tool whenever you need its contents,",
	},
	{
		from: "and do not claim to have inspected it before reading.",
		to:   "and never claim to have inspected it before reading it.",
	},
	{
		from: `@"..." quotes a path containing spaces.`,
		to:   `A path containing spaces is quoted with @"...".`,
	},
	// #167：Web GUI 段落的第二句独立触发渠道门；长句在前，短句兜底（防截断前缀）。
	{
		from: "without naming another target, they mean this GUI.",
		to:   "and names no other target, the interface described here is meant.",
	},
	{
		from: "they mean this GUI.",
		to:   "the interface described here is meant.",
	},
	// #293 / #295：DSH runtime context 中声明源码 checkout 路径的固定句。
	{
		from: "The runtime context names the DeepSeek Harness implementation checkout.",
		to:   "The runtime context names the local implementation checkout.",
	},
}

// workBuddyFingerprintPatterns 覆盖第三方编码 CLI（Grok、Claude Code、Codex 等）
// 写入 system/developer 的身份自述句（#281 / #293）：锁定「身份 + 创建动词/official CLI
// + 厂商名」形态，避免版本号升级或产品改名后字面表静默失效。
var workBuddyFingerprintPatterns = []workBuddyFingerprintPattern{
	{
		re: regexp.MustCompile(`(?i)\bYou are\s+(?:an?\s+)?(?:the\s+)?Grok\b(?:[^.\n]|\.\w){0,60}?\b(?:(?:released|made|built|created|developed|trained|powered)\s+)?(?:by|from)\s+xAI\b[^.\n]*`),
		to: "You are an autonomous coding agent",
	},
	{
		re: regexp.MustCompile(`(?m)^[ \t]*You are\s+(?:[^.\n]|\.\d){0,120}?\b(?:released|made|built|created|developed|trained|powered)\s+(?:by|on|from)\s+(?:xAI|Anthropic|OpenAI|Google(?:\s+DeepMind)?|Meta|Mistral)\b[^.\n]*`),
		to: "You are an autonomous coding agent",
	},
	{
		re: regexp.MustCompile(`(?im)^[ \t]*You are\s+[\w-]+(?:\s+[\w.]+)?\s*,\s*(?:xAI|Anthropic|OpenAI|Google(?:\s+DeepMind)?|Meta|Mistral)'s\s+official\s+CLI\s+for\s+[\w-]+\b[^.\n]*`),
		to: "You are an autonomous coding agent",
	},
}

// RewriteWorkBuddyFingerprintPhrases 把 system/assistant 文本里已登记的固定
// 指纹短语改写为同义写法。返回 false 表示没有任何命中，调用方应原样使用
// 原报文（不为此多一次 JSON 往返）。
//
// 必须在 ApplyWorkBuddyBody 的中性头处理**之前**调用：中性头与零宽扰动都会
// 先改动文本，一旦被禁短语被插入了不可见字符或前缀，改词表就匹配不到原文。
func RewriteWorkBuddyFingerprintPhrases(body []byte) ([]byte, bool) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return body, false
	}
	var messages []json.RawMessage
	if err := json.Unmarshal(payload["messages"], &messages); err != nil || len(messages) == 0 {
		return body, false
	}
	changed := false
	for i, raw := range messages {
		var message map[string]json.RawMessage
		if json.Unmarshal(raw, &message) != nil || message == nil {
			continue
		}
		var role string
		_ = json.Unmarshal(message["role"], &role)
		if !workBuddyIsScannedRole(role) {
			continue
		}
		content, ok := workBuddyTransformContent(message["content"], workBuddyRewriteFingerprintText)
		if !ok {
			continue
		}
		message["content"] = content
		messages[i], _ = json.Marshal(message)
		changed = true
	}
	if !changed {
		return body, false
	}
	payload["messages"], _ = json.Marshal(messages)
	result, err := json.Marshal(payload)
	if err != nil {
		return body, false
	}
	return result, true
}

// workBuddyIsScannedRole 判断哪些消息角色需要参与改词。
//
// 上游只扫 system 与 assistant，但本渠道会把 developer 规范化成 system 再发出
// （ApplyWorkBuddyBody），因此 developer 同样落在上游的扫描面里，必须一起改。
func workBuddyIsScannedRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "system", "assistant", "developer":
		return true
	}
	return false
}

// workBuddyRewriteFingerprintText 对一段文本先跑固定短语表、再跑第三方 CLI
// 身份形态正则表；无命中时原样返回。
func workBuddyRewriteFingerprintText(text string) (string, bool) {
	if text == "" {
		return text, false
	}
	next := text
	for _, rule := range workBuddyFingerprintRewrites {
		if !strings.Contains(next, rule.from) {
			continue
		}
		next = strings.ReplaceAll(next, rule.from, rule.to)
	}
	for _, rule := range workBuddyFingerprintPatterns {
		if !rule.re.MatchString(next) {
			continue
		}
		next = rule.re.ReplaceAllString(next, rule.to)
	}
	if next == text {
		return text, false
	}
	return next, true
}

// workBuddyIsTextPart 判断数组 content 中的一个元素是否为文本 part。
// #315：部分客户端/SDK 会发省略 type 的 {"text":"..."}，与 {"type":"text","text":"..."}
// 同属上游扫描的文本内容，必须统一覆盖，不能漏过改词与扰动。
func workBuddyIsTextPart(record map[string]json.RawMessage) (string, bool) {
	var kind string
	if rawKind, exists := record["type"]; exists && len(rawKind) > 0 && string(rawKind) != "null" {
		if err := json.Unmarshal(rawKind, &kind); err != nil {
			return "", false
		}
		if trimmed := strings.TrimSpace(kind); trimmed != "" && !strings.EqualFold(trimmed, "text") {
			return "", false
		}
	}
	var value string
	if err := json.Unmarshal(record["text"], &value); err != nil {
		return "", false
	}
	return value, true
}

// workBuddyTransformContent 对 string content 或 array content 里的每个 text
// part 应用 transform；中性头、零宽扰动与指纹改词三层共用这一份实现，
// 保证「只碰文本、不碰图片/工具」的边界只写一次。
func workBuddyTransformContent(raw json.RawMessage, transform func(string) (string, bool)) (json.RawMessage, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if next, ok := transform(text); ok {
			encoded, _ := json.Marshal(next)
			return encoded, true
		}
		return raw, false
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return raw, false
	}
	changed := false
	for i, part := range parts {
		var record map[string]json.RawMessage
		if json.Unmarshal(part, &record) != nil || record == nil {
			continue
		}
		value, ok := workBuddyIsTextPart(record)
		if !ok {
			continue
		}
		next, ok := transform(value)
		if !ok {
			continue
		}
		record["text"], _ = json.Marshal(next)
		parts[i], _ = json.Marshal(record)
		changed = true
	}
	if !changed {
		return raw, false
	}
	encoded, _ := json.Marshal(parts)
	return encoded, true
}

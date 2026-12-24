package relay

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/logic/channel"
	"github.com/yunloli/aiferry/internal/logic/system"
	"github.com/yunloli/aiferry/internal/logic/usage"
)

// newAttemptFlowStep snapshots one attempt for the usage-log call flow. The
// status/error are kept so the admin UI can expand a failed step and show why
// the gateway moved on to the next candidate. Errors are redacted and capped —
// full bodies stay in the request's failure log.
func newAttemptFlowStep(channelName string, result attemptResult) usage.AttemptFlowStep {
	step := usage.AttemptFlowStep{
		ChannelName:  channelName,
		Endpoint:     result.upstreamEndpoint,
		DurationMs:   result.latency.Milliseconds(),
		FirstTokenMs: result.firstTokenMs,
	}
	if result.status != 0 && (result.status < http.StatusOK || result.status >= http.StatusMultipleChoices) {
		status := uint(result.status)
		step.Status = &status
		step.Error = truncateFailureLog(redactFailureText(result.errorMessage), 240)
	}
	return step
}

// attemptFlowSteps 组装一次上游调用对应的调用流程步骤：协议回退时首跳的失败在前，
// 本次端点调用的结果在后。返回的步数同时是「上游尝试次数」的计数依据——协议回退
// 代表网关真实发出过两次上游请求，必须按两次计入。
func attemptFlowSteps(channelName string, result attemptResult) []usage.AttemptFlowStep {
	steps := make([]usage.AttemptFlowStep, 0, len(result.precedingFlow)+1)
	steps = append(steps, result.precedingFlow...)
	return append(steps, newAttemptFlowStep(channelName, result))
}

// candidateAttemptPasses 是单次请求允许的候选尝试轮数：第一轮按常规规则，第二轮仅在第一轮
// 「零上游尝试」时作为兜底（忽略组合冷却）触发，因此上限为 2。
const candidateAttemptPasses = 2

// candidateThrottleRetryDelay 是最后一个候选遭遇 429 限流后、再次发起尝试前的退避时长。
// 上游限流文案通常建议「稍后重试」（OpenRouter 等聚合上游的共享池限流即如此），1.5 秒足以
// 错开突发的配额窗口，又不会让已经等过的客户端明显变慢。
const candidateThrottleRetryDelay = 1500 * time.Millisecond

// attemptOptions 控制单次候选尝试的可选行为。throttleRetry、riskControlRetry 与 transientRetry 开关
// 都只服务「已经无路可走」的兜底场景，正常的多候选切换流程一律使用零值；
// concurrencyWaitWindow 则由 Handle 按候选位置为每个候选分别设置。
type attemptOptions struct {
	// ignoreComboCooldown 为真时不做「模型 × 密钥」组合冷却过滤。两个来源：其一，「本次
	// 请求的全部候选都在组合冷却中、零上游尝试就会直接失败」的兜底轮；其二，同候选退避
	// 重试一旦启动，后续挑选必须绕过组合冷却（见 attemptChannel 内的 bypassComboCooldown）。
	ignoreComboCooldown bool
	// concurrencyWaitWindow 是本候选渠道的全部密钥并发额度占满时，允许在该渠道排队等待的
	// 时长。只有最后一个候选传 keyConcurrencyWaitWindow（已无同优先级或低优先级渠道可换，
	// 给「稍后腾出空位」一次自愈机会），其余候选传 0：立即切换到下一个候选，避免把每个
	// 候选的排队时间叠加到客户端延迟上。
	concurrencyWaitWindow time.Duration
	// throttleRetry 为真时允许对 429 在同一候选同一密钥上退避重试一次。仅由最后一个候选
	// 携带：上游明确建议稍后重试时给最后一条路一次自愈机会；仍有候选可切换时不额外放大限流。
	throttleRetry bool
	// riskControlRetry 为真时允许对上游内容风控的概率性拦截（如 workbuddy 渠道的 11128
	// 「request illegal」）在同一候选同一密钥上退避重试（2s/8s 共 2 次机会，见
	// retry_policy.go 的 0.6.25 观测说明）。同样仅由最后一个候选携带：仍有候选可切换时
	// 保持换候选语义。推理内容校验等确定性 400 不带风控签名，不会被误判为可重试。
	riskControlRetry bool
	// transientRetry 仅在最后候选耗尽其它路径后，为暂时性 5xx 提供有界退避重试。
	transientRetry bool
}

type channelAttempt struct {
	candidate Candidate
	result    attemptResult
	handled   bool
	attempts  int
	flow      []usage.AttemptFlowStep
	// concurrencyExhausted 表示本次尝试根本没发出上游请求：渠道全部密钥的并发额度
	// 都占满且等待窗口内没有空位。该情况由网关本地判定，不参与渠道失败评分。
	concurrencyExhausted bool
	// skipReason 是本次尝试在选凭证阶段被跳过时的具体原因（渠道层直接给出，例如
	// 「3 把密钥在该模型下全部处于组合冷却」）。仅在从未发出上游请求时非空，
	// 供 Handle 组装「零尝试」诊断文案，避免事后按渠道重查得出相矛盾的结论。
	skipReason string
	// channelDead 表示本次尝试命中了「自动禁用状态码」或「失败关键词」：失败被判定
	// 为渠道/密钥侧不可用（maybeAutoDisable 会按同一套规则处理禁用），本渠道剩余的
	// 备用地址与密钥不再尝试，直接交还外层切换下一候选渠道。
	channelDead bool
}

// attemptChannel keeps retries inside one channel until no usable upstream key
// remains. Those retries do not consume the cross-channel failover budget.
func (s *sRelay) attemptChannel(ctx context.Context, writer http.ResponseWriter, incomingHeaders http.Header, endpoint string, body []byte, candidate Candidate, stream bool, userID, apiKeyID uint64, settings adminapi.SystemResilienceSettingsInput, excluded map[uint64]struct{}, sensitiveDataRestorer *sensitiveDataRestorer, options attemptOptions) channelAttempt {
	candidate.ReasoningEffort = requestReasoningEffort(body)
	last := channelAttempt{candidate: candidate}
	sameCandidateRetries := 0
	// bypassComboCooldown 是传给 acquireKeySlot 的组合冷却旁路：初始值来自兜底轮开关；
	// 同候选退避重试一旦启动就保持为真——拦截/限流失败本身会扣组合健康分（失败 -20，
	// 扣到 0 触发 5 分钟隔离），连续被拦可能恰好把分数扣到 0 并隔离该组合，把升级退避
	// 的后续尝试全部挡在「组合冷却」外空转（0.6.10 生产实证：11:52 请求 2 次真实尝试
	// + 51.5s 空等后失败，退避时长 1.5+5+15+30 恰好等于请求总时长）。旁路只跳过冷却
	// 过滤与低分加权，不改绑定与密钥材料；仅由「上游明确建议重发/稍后重试」的最后候选
	// 退避路径启用，bounded 且上游自身即建议重试。
	bypassComboCooldown := options.ignoreComboCooldown
	for {
		// 占额度必须与选密钥一起做：同渠道其它密钥还有空位时直接换密钥，
		// 全部占满才排队等待，避免把同一个密钥的等待强加给整个渠道。
		credential, release, err := s.acquireKeySlot(ctx, apiKeyID, candidate, excluded, bypassComboCooldown, options.concurrencyWaitWindow)
		if err != nil {
			// 上游以 429 限流（例如 OpenRouter 共享池的「请稍后重试」），或以内容风控的
			// 概率性拦截拒绝（如 workbuddy 渠道的 11128「request illegal」，上游 displayTips
			// 明确建议「请重新发送」），而本候选已没有别的密钥或备用地址可换：按各自节奏
			// 退避再试，把上游的建议落地；暂时性 5xx 也给有界自愈机会。
			// 只由最后一个候选启用；客户端已断开时不再发起上游请求，按原错误路径收尾。
			if delay, ok := sameCandidateRetryDelay(options, sameCandidateRetries, last, ctx.Err()); ok {
				sameCandidateRetries++
				delete(excluded, last.candidate.ChannelCredentialID)
				// 重试期间的挑选必须绕过组合冷却：健康分被本次失败扣到 0 时，
				// 冷却会把后续尝试挡在门外，退避窗口全部空转。
				bypassComboCooldown = true
				if waitForRetry(ctx, delay) {
					continue
				}
			}
			if errors.Is(err, ErrChannelConcurrencyExhausted) {
				last.concurrencyExhausted = true
				// 该渠道从未发出上游请求，跳过原因按本地限流记录，供 Handle 组装
				// 「零上游尝试」的诊断文案时区分「并发占满」与冷却/凭证不可用。
				last.skipReason = concurrencyExhaustedSkipReason
				last.result = attemptResult{status: http.StatusTooManyRequests, errorMessage: err.Error(), attemptFlow: last.flow}
				return last
			}
			if last.result.status == 0 {
				last.result.status = http.StatusBadGateway
				last.result.errorMessage = err.Error()
				last.result.body = openAIError("upstream_error", err.Error())
			}
			last.skipReason = credentialSkipReasonFromError(err)
			last.result.attemptFlow = last.flow
			return last
		}
		current := candidate
		current.ChannelCredentialID = credential.ID
		current.APIKeyCipher = credential.APIKeyCipher
		// 单把密钥的尝试放在闭包里，用 defer 归还额度：即使上游调用 panic，
		// 也不会让这把密钥的额度永久丢失（额度泄漏只能靠重启进程恢复）。
		last = func() channelAttempt {
			defer release()
			attempted := last
			for _, baseURL := range candidateBaseURLs(current) {
				current.BaseURL = baseURL
				attemptStartedAt := time.Now()
				attemptWriter := writer
				if !stream {
					attemptWriter = nil
				}
				result, _, attemptErr := s.attempt(ctx, attemptWriter, incomingHeaders, endpoint, body, current, stream, userID, apiKeyID, settings, sensitiveDataRestorer)
				result.latency = time.Since(attemptStartedAt)
				if attemptErr != nil {
					result = failedAttemptResult(result, attemptErr.Error())
					result.timedOut = isUpstreamTimeout(attemptErr)
				}
				// WorkBuddy 11148（工具历史配对不匹配）属于请求体级确定性 400，而非账号/密钥故障：
				// 不记入账号健康分与自动禁用，避免把整池健康密钥误伤冷却；同时直接结束本渠道尝试，
				// 跳过剩余备用地址与同渠道密钥，有其它非 WorkBuddy 候选渠道时交由外层切换兜底，
				// 否则立即透传上游 400 原文给客户端。
				toolHistoryRejected := channel.IsWorkBuddyToolHistoryFailure(current.ChannelType, result.status, result.body, result.errorMessage)
				// 未写出响应的失败在每次真实尝试后记分；已写出的截流交由外层处理。
				if !toolHistoryRejected && !result.wroteBytes && !result.writerFailed && ctx.Err() == nil && (result.status != http.StatusOK || attemptErr != nil) {
					s.maybeAutoDisable(ctx, settings, current, result)
				}
				steps := attemptFlowSteps(current.ChannelName, result)
				flow := append(attempted.flow, steps...)
				attempted = channelAttempt{candidate: current, result: result, attempts: attempted.attempts + len(steps), flow: flow}
				if attemptCompleted(attempted.result, attemptErr, stream) {
					attempted.handled = true
					break
				}
				if toolHistoryRejected {
					attempted.channelDead = true
					break
				}
				if scope := classifyDisableFailure(attempted.result, settings); scope != failureScopeRetryable {
					// 账号/密钥级禁用失败（401/402/403/429 或余额/配额/令牌类关键词）：
					// 同一把密钥试备用地址无意义，立刻退出本密钥的备用地址循环，交由外层
					// 拉黑本密钥并继续尝试同渠道其余健康密钥；
					// 渠道/接口级禁用失败（如 404 或协议类关键词）：换本渠道其余密钥也会
					// 重演，标记 channelDead 直接切往下一候选渠道。
					if scope == failureScopeChannel {
						attempted.channelDead = true
					}
					break
				}
			}
			return attempted
		}()
		if last.handled {
			last.result.attemptFlow = last.flow
			return last
		}
		if last.channelDead {
			// 禁用类失败默认直接跳渠道；仅最后一个候选的限流、风控沿用原有例外——
			// 上游限流建议「稍后重试」、风控提示「请重新发送」，按各自节奏退避重试，
			// 机会用尽仍命中再跳。
			if delay, ok := sameCandidateRetryDelay(options, sameCandidateRetries, last, ctx.Err()); ok {
				sameCandidateRetries++
				last.channelDead = false
				// 同上：重试期间的挑选绕过组合冷却，避免健康分归零隔离让退避空转。
				bypassComboCooldown = true
				if waitForRetry(ctx, delay) {
					continue
				}
			}
			last.result.attemptFlow = last.flow
			return last
		}
		excluded[current.ChannelCredentialID] = struct{}{}
	}
}

func candidateBaseURLs(candidate Candidate) []string {
	urls := make([]string, 0, len(candidate.BackupBaseURLs)+1)
	seen := make(map[string]struct{}, len(candidate.BackupBaseURLs)+1)
	for _, value := range append([]string{candidate.BaseURL}, candidate.BackupBaseURLs...) {
		value = strings.TrimRight(strings.TrimSpace(value), "/")
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		urls = append(urls, value)
	}
	return urls
}

func attemptCompleted(result attemptResult, attemptErr error, stream bool) bool {
	// Chat/Responses relay requests are expected to return HTTP 200. Any other
	// status is an upstream error and must remain in the retry/failover decision.
	if result.wroteBytes || result.writerFailed {
		// 已输出或下游写入失败（可能已提交响应头）都不能重放，只能就地收尾。
		return true
	}
	if attemptErr != nil || result.status != http.StatusOK {
		return false
	}
	if stream && !result.streamCompleted {
		// 流式响应没有任何内容落地也没等到结束标记，等同一次失败的上游调用，
		// 允许继续尝试下一个候选。
		return false
	}
	return true
}

type failureScope uint8

const (
	// failureScopeRetryable 表示普通失败：留在完整重试链（备用地址 → 换密钥 → 换候选渠道）。
	failureScopeRetryable failureScope = iota
	// failureScopeCredential 表示单把密钥/单账号失效（如 401 过期、402 欠费、403 封禁、
	// 429 账号配额或余额/令牌关键词）：跳过当前密钥剩余备用地址，拉黑该密钥后继续尝试
	// 同渠道其余健康密钥；若本渠道无更多密钥再切往下一候选渠道。
	failureScopeCredential
	// failureScopeChannel 表示整条渠道/接口失效（如 404 或非账号类失败关键词）：
	// 换同渠道其余密钥大概率重演，直接跳过本渠道切往下一候选渠道。
	failureScopeChannel
)

// credentialScopedFailureKeywords 识别命中 FailureKeywords 后属于「单个上游账号/密钥」而非
// 「整条渠道」的特征词（全小写）。多密钥渠道里一把密钥就是一个独立账号（如 WorkBuddy 多账号），
// 单把账号过期、欠费或用完配额不应连坐跳过同渠道里其余满血密钥。
var credentialScopedFailureKeywords = []string{
	"credit balance",
	"insufficient account balance",
	"insufficient balance",
	"insufficient_quota",
	"exceeded your current quota",
	"daily usage limit",
	"rate limit",
	"security token",
	"invalid api key",
	"incorrect api key",
	"account is not authorized",
	"organization has been disabled",
	"余额",
	"欠费",
	"额度",
	"配额",
	"套餐",
}

// classifyDisableFailure 按管理员配置的禁用规则判定一次失败的影响范围：
//   - 未命中 DisableStatusCodes 且未命中 FailureKeywords → failureScopeRetryable；
//   - 命中禁用规则且属于单账号/单密钥级（401/402/403/429 或余额/配额/令牌类关键词）
//     → failureScopeCredential（只停止当前密钥的备用地址，继续换本渠道其余密钥）；
//   - 命中禁用规则且属于渠道/接口级（如 404、5xx 或管理员自定义协议/会话关键词）
//     → failureScopeChannel（整渠道跳过）。
func classifyDisableFailure(result attemptResult, settings adminapi.SystemResilienceSettingsInput) failureScope {
	if result.wroteBytes {
		// 已经向客户端写出内容的结果由 attemptCompleted 就地收尾，不参与重试分类。
		return failureScopeRetryable
	}
	statusMatched := result.status >= http.StatusBadRequest && system.MatchesStatusCodeRules(settings.DisableStatusCodes, result.status)
	keywordMatched := matchesFailureKeyword(result.errorMessage, settings.FailureKeywords)
	if !statusMatched && !keywordMatched {
		return failureScopeRetryable
	}
	if isCredentialScopedDisable(result.status, result.errorMessage) {
		return failureScopeCredential
	}
	return failureScopeChannel
}

func matchesFailureKeyword(errorMessage string, keywords []string) bool {
	message := strings.ToLower(errorMessage)
	if message == "" {
		return false
	}
	for _, keyword := range keywords {
		trimmed := strings.ToLower(strings.TrimSpace(keyword))
		if trimmed != "" && strings.Contains(message, trimmed) {
			return true
		}
	}
	return false
}

func isCredentialScopedDisable(status int, errorMessage string) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
		return true
	}
	message := strings.ToLower(errorMessage)
	if message == "" {
		return false
	}
	for _, marker := range credentialScopedFailureKeywords {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// channelDeadFailure 判定一次失败是否意味着「当前渠道已不可用，应整渠道跳过」。
func channelDeadFailure(result attemptResult, settings adminapi.SystemResilienceSettingsInput) bool {
	return classifyDisableFailure(result, settings) == failureScopeChannel
}

// credentialSkipReasonFromError 从选凭证失败的错误里取出可直接展示的原因。渠道层能区分
// 「模型 × 密钥组合冷却」「渠道级凭证冷却」「无启用密钥」「本次请求已排除全部密钥」等具体
// 情形；不认识的错误（数据库、Redis、上下文取消）返回空串，由调用方兜底，不把内部错误
// 原文写进面向排障的文案。
func credentialSkipReasonFromError(err error) string {
	var unavailable *channel.CredentialUnavailableError
	if errors.As(err, &unavailable) {
		return unavailable.Reason
	}
	return ""
}

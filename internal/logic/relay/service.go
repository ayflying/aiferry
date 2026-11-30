package relay

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/yunloli/aiferry/internal/logic/apikey"
	"github.com/yunloli/aiferry/internal/logic/app"
	"github.com/yunloli/aiferry/internal/logic/channel"
	"github.com/yunloli/aiferry/internal/logic/channeltype"
	"github.com/yunloli/aiferry/internal/logic/iplocation"
	mailservice "github.com/yunloli/aiferry/internal/logic/mail"
	"github.com/yunloli/aiferry/internal/logic/modelmetadata"
	"github.com/yunloli/aiferry/internal/logic/pricingcache"
	"github.com/yunloli/aiferry/internal/logic/system"
	"github.com/yunloli/aiferry/internal/logic/usage"
	"github.com/yunloli/aiferry/internal/logic/user"
)

const maxRequestBody = 16 << 20

type sRelay struct {
	app        *app.Service
	usage      *usage.Service
	resilience *system.Service
	users      *user.Service
	prices     *pricingcache.Service
	mail       *mailservice.Service
	channels   *channel.Service
	types      *channeltype.Service
	locations  *iplocation.Service
	// slots 按「渠道 × 密钥」统计在途转发请求，实现渠道的并发限制。
	slots *keySlots
}

type Candidate struct {
	ChannelModelID      uint64 `orm:"channel_model_id"`
	ChannelID           uint64 `orm:"channel_id"`
	ChannelName         string `orm:"channel_name"`
	ChannelType         string `orm:"channel_type"`
	BaseURL             string `orm:"base_url"`
	BackupBaseURLs      []string
	ChannelCredentialID uint64
	APIKeyCipher        string
	// ManagementKeyCipher 是渠道管理密钥密文，供 authType=management_key 的
	// 渠道类型使用；与渠道类型声明的鉴权规则一起交给渠道层统一处理。
	ManagementKeyCipher string
	OrganizationID      string `orm:"organization_id"`
	ProjectID           string `orm:"project_id"`
	ProxyURLCipher      string `orm:"proxy_url_cipher"`
	DirectHTTP          bool   `json:"-" orm:"-"`
	AdvancedConfig      string `orm:"advanced_config"`
	Priority            int    `orm:"priority"`
	Weight              uint   `orm:"weight"`
	PublicName          string `orm:"public_name"`
	UpstreamName        string `orm:"upstream_name"`
	// ClosedWindow 是该渠道模型的定时关闭时段原始 JSON。关闭判定随时间变化，
	// 因此缓存里保存原值，由每次请求实时判定是否落在关闭时段内。
	ClosedWindow string `json:"closedWindow,omitempty"`
	// ConcurrencyLimit 是该渠道每把上游密钥的转发并发上限，0 表示不限制。
	// 它是渠道高级配置项，随路由缓存一起传递；渠道写操作会递增路由版本号，
	// 因此修改后无需等待缓存过期即生效。
	ConcurrencyLimit int `json:"concurrencyLimit,omitempty"`
	// HealthScore 是渠道模型健康分快照，参与加权随机排序：分数低于阈值时按比例
	// 降权，让持续出错的渠道逐步让出流量。用指针区分「分数确实是 0」与「旧路由
	// 缓存未携带该字段」，nil 表示未知并按不降权处理。
	HealthScore *int `json:"healthScore,omitempty"`
	GroupIDs    []uint64
	// CreatedByUserID 是渠道创建者；旧缓存缺字段为 0，需强制回源。
	CreatedByUserID uint64 `json:"createdByUserId,omitempty"`
	ReasoningEffort string `orm:"-"`
}

type Model struct {
	Metadata modelmetadata.Metadata `json:"metadata"`
	ID       string                 `json:"id"`
	Object   string                 `json:"object"`
	Created  int64                  `json:"created"`
	OwnedBy  string                 `json:"owned_by"`
}

type ModelList struct {
	Object string  `json:"object"`
	Data   []Model `json:"data"`
}

type attemptResult struct {
	status               int
	body                 []byte
	tokens               usage.TokenUsage
	firstTokenMs         *int64
	errorMessage         string
	latency              time.Duration
	headers              http.Header
	wroteBytes           bool
	timedOut             bool
	upstreamEndpoint     string
	protocolConversion   string
	responseText         string
	responseModel        string
	streamCompleted      bool
	responseHasToolCalls bool
	attemptFlow          []usage.AttemptFlowStep
	// precedingFlow 保存本次尝试在协议回退前的那次上游请求（首跳）。协议回退是网关
	// 对同一候选发起的第二次真实上游调用，两次都必须出现在调用流程里；只保留最终
	// 结果会让用户在详情里看到「上游尝试 N 次」却不知道网关换过端点重试并自愈。
	precedingFlow []usage.AttemptFlowStep
	// writerFailed 表示向客户端写响应时写入失败。这通常意味着下游客户端已经断开，
	// 与上游故障无关，因此不参与渠道与模型的失败评分。
	writerFailed bool
	// outboundBody 是这一跳真正发往上游的请求体（已改词、已扰动）。常规报文记录保存
	// 的是客户端原体，看不出改写是否生效；只在渠道门拒绝时落盘它，才能定位究竟是哪句
	// 文本仍然撞门。
	outboundBody []byte
	// outboundGateRejected 表示上游以渠道门校验（响应 code=11128）拒绝了这一跳。命中时
	// 同一候选不再重试：重试只会继续喂「账号级拦截窗口」，还会白占一次尝试额度。
	outboundGateRejected bool
	// reasoningContent / reasoningField / reasoningToolCallIDs 是上游本轮返回的思考内容、
	// 其字段名（方言）以及绑定的工具调用 id，用于按需回传给要求回传思考内容的 thinking 模式上游。
	reasoningContent     string
	reasoningField       string
	reasoningToolCallIDs []string
	// payloadCapture 聚合流式响应中实际写给客户端的正文与思考（客户端视角），供收发
	// 报文落盘读取；非流式为 nil，由 service 层直接取 body。
	payloadCapture *payloadStreamCapture
}

func New(appSvc *app.Service, usageSvc *usage.Service, resilienceSvc *system.Service, userSvc *user.Service, priceCache *pricingcache.Service, mailSvc *mailservice.Service, channelSvc *channel.Service, channelTypeSvc *channeltype.Service, locationSvc *iplocation.Service) *sRelay {
	return &sRelay{app: appSvc, usage: usageSvc, resilience: resilienceSvc, users: userSvc, prices: priceCache, mail: mailSvc, channels: channelSvc, types: channelTypeSvc, locations: locationSvc, slots: newKeySlots()}
}

func (s *sRelay) Handle(ctx context.Context, writer http.ResponseWriter, incomingHeaders http.Header, clientIP, gatewayHost, endpoint string, body []byte, key apikey.AuthKey) error {
	if len(body) > maxRequestBody {
		return gerror.New("request body exceeds 16 MiB")
	}
	if !gjson.ValidBytes(body) {
		return gerror.New("request body must be valid JSON")
	}
	if endpoint == "/rerank" {
		if err := validateRerankRequest(body); err != nil {
			return err
		}
	}
	securitySettings, err := s.resilience.GetSensitiveWordSettings(ctx)
	if err != nil {
		return err
	}
	body, incomingHeaders = redactGatewayRequest(body, incomingHeaders, gatewayHost, securitySettings)
	if err := s.resilience.CheckSensitivePrompt(ctx, endpoint, body); err != nil {
		return err
	}
	body, sensitiveDataRestorer, err := redactSensitiveDataWithRestore(body, securitySettings)
	if err != nil {
		return err
	}
	requestedModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	if requestedModel == "" {
		return gerror.New("model is required")
	}
	isStream := gjson.GetBytes(body, "stream").Bool()
	if endpoint == "/chat/completions" && isStream {
		body, _ = sjson.SetBytes(body, "stream_options.include_usage", true)
	}
	candidates, err := s.routeWithPolicy(ctx, key, requestedModel)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		// 无可用渠道属于无痕失败（尚未进入转发循环，不会写用量），必须留日志便于排障。
		g.Log().Warningf(ctx, "relay %s: no available channel for model %s (model auto-disabled, channel inactive, or group policy filtered)", clientIP, requestedModel)
		return gerror.Wrapf(ErrNoAvailableChannel, "no available channel for model %s", requestedModel)
	}
	// 全部候选都是本人创建的渠道时跳过余额预检：自有渠道只统计、不实扣，余额为 0 也应可调用。
	if s.candidatesRequireBalanceCheck(candidates) && !candidatesAllOwnedBy(candidates, key.UserId) {
		if err = s.users.CheckBalance(ctx, key.UserId); err != nil {
			return err
		}
	}
	// 会话粘性：同一段连续对话固定同一套候选顺序与上游密钥（见 conversation_affinity.go）。
	// 优先级/权重只在第一次对话时按加权随机定下来，后续请求沿用记忆，避免在多条同权重
	// 渠道之间来回跳；坏掉的渠道不在候选里，自然落到备用，恢复后靠记忆顺序自动回到首选。
	conversationKey := conversationKeyForRequest(incomingHeaders, body, key.Id)
	if conversationKey != "" {
		affinityKey := conversationAffinityRedisKey(key.Id, requestedModel, conversationKey)
		if pinned := s.readConversationChannelAffinity(ctx, affinityKey); len(pinned) > 0 {
			candidates = applyConversationChannelAffinity(candidates, pinned)
		} else if channelIDs := candidateChannelIDs(candidates); len(channelIDs) > 0 {
			s.writeConversationChannelAffinity(ctx, affinityKey, channelIDs)
		}
		ctx = channel.WithConversationAffinity(ctx, conversationKey)
	}
	requestID := newRequestID()
	startedAt := time.Now()
	settings, settingsErr := s.resilience.Get(ctx)
	if settingsErr != nil {
		settings = system.DefaultResilienceSettings()
	}
	var (
		last                attemptResult
		lastCandidate       Candidate
		attempts            int
		attemptFlow         []usage.AttemptFlowStep
		excludedCredentials = make(map[uint64]struct{})
		// skipReasons 记录每个候选渠道在选凭证阶段被跳过的真实原因（按渠道去重取最后一次），
		// 供「零上游尝试」时写出与实际过滤条件一致的诊断文案。
		skipReasons = make(map[uint64]string, len(candidates))
		// 渠道门拒绝（11128）时真正发往上游的报文，失败收尾时单独落盘，便于定位剩余指纹。
		gatePayload          []byte
		gatePayloadStatus    int
		gatePayloadCandidate Candidate
	)
	// 最多两轮候选尝试：第一轮按常规规则（处于组合冷却的密钥在选密钥阶段会被排除）。若第一轮
	// 「零尝试」——全部候选都在选密钥阶段被跳过，说明本次请求每个候选的密钥组合都处于冷却中
	// ——再跑一轮兜底并忽略组合冷却放行，把「零尝试直接失败」变成至少一次真实上游尝试。
	for pass := 0; pass < candidateAttemptPasses && attempts == 0; pass++ {
		if pass > 0 {
			g.Log().Warningf(ctx, "relay %s: model %s: every candidate was skipped before any upstream attempt, retrying once with combo cooldown ignored", clientIP, requestedModel)
		}
		for index := range candidates {
			// 候选列表按优先级从高到低排列，最后一个候选是唯一无路可换的位置：只有它才在
			// 并发额度占满时排队等待，其余候选一律立即切换到下一个候选——同优先级渠道会
			// 先被轮完，全部占满后才轮到降低优先级的候选。
			isLastCandidate := index == len(candidates)-1
			for {
				outcome := s.attemptChannel(ctx, writer, incomingHeaders, endpoint, body, candidates[index], isStream, key.UserId, key.Id, settings, excludedCredentials, sensitiveDataRestorer, attemptOptions{
					ignoreComboCooldown: pass > 0,
					// 只有最后一个候选才允许对限流、风控与暂时性 5xx 退避重试：仍有候选可切换时
					// 保持原有的「换个候选立刻重试」语义，不给上游额外放大限流压力。
					throttleRetry:    isLastCandidate,
					riskControlRetry: isLastCandidate,
					transientRetry:   isLastCandidate,
					// 并发额度占满时同样只有最后一跳排队：中间候选立即改投下一个候选，
					// 避免把每个候选的 60 秒排队时间叠加到客户端延迟上。
					concurrencyWaitWindow: candidateConcurrencyWaitWindow(isLastCandidate),
				})
				if outcome.concurrencyExhausted {
					// 该渠道每把密钥的并发额度都占满。这是网关本地限流而非上游故障：
					// 不写用量、不参与渠道失败评分（默认禁用状态码含 429）。
					channelName := candidates[index].ChannelName
					if !isLastCandidate {
						// 还有别的候选渠道可用（同优先级优先，其次降低优先级）：立即改投，
						// 并记下跳过原因供「零上游尝试」的 503 文案区分本地限流与冷却。
						skipReasons[candidates[index].ChannelID] = outcome.skipReason
						g.Log().Warningf(ctx, "relay %s: channel %s (#%d) key concurrency exhausted for model %s, failing over to the next candidate", clientIP, channelName, candidates[index].ChannelID, requestedModel)
						break
					}
					// 最后一个候选已用完整等待窗口排过队，仍未腾出空位：以 429 让客户端稍后重试。
					g.Log().Warningf(ctx, "relay %s: channel %s (#%d) key concurrency exhausted for model %s", clientIP, channelName, candidates[index].ChannelID, requestedModel)
					return gerror.Wrapf(ErrChannelConcurrencyExhausted, "channel %s (#%d) key concurrency exhausted", channelName, candidates[index].ChannelID)
				}
				if outcome.attempts == 0 && outcome.skipReason != "" {
					// 第二轮（忽略组合冷却）仍失败时会覆盖第一轮的原因——最终阻塞请求的
					// 真实条件在那时才是准确的。
					skipReasons[candidates[index].ChannelID] = outcome.skipReason
				}
				attempts += outcome.attempts
				if outcome.attempts > 0 {
					last = outcome.result
					lastCandidate = outcome.candidate
					attemptFlow = append(attemptFlow, outcome.result.attemptFlow...)
					if last.outboundGateRejected && len(last.outboundBody) > 0 {
						gatePayload, gatePayloadStatus, gatePayloadCandidate = last.outboundBody, last.status, lastCandidate
					}
				}
				if !outcome.handled {
					break
				}
				candidate := outcome.candidate
				result := outcome.result
				if !result.wroteBytes && s.missingBillableUsage(candidate, endpoint, result) {
					last = failedAttemptResult(result, ErrUpstreamUsageNotBillable.Error())
					lastCandidate = candidate
					s.maybeAutoDisable(ctx, settings, candidate, last)
					excludedCredentials[candidate.ChannelCredentialID] = struct{}{}
					continue
				}
				result.attemptFlow = attemptFlow
				if recordErr := s.record(ctx, requestID, key, candidate, clientIP, endpoint, requestedModel, isStream, attempts, startedAt, result); recordErr != nil {
					if !result.wroteBytes && errors.Is(recordErr, ErrUpstreamUsageNotBillable) {
						last = failedAttemptResult(result, recordErr.Error())
						lastCandidate = candidate
						s.maybeAutoDisable(ctx, settings, candidate, last)
						excludedCredentials[candidate.ChannelCredentialID] = struct{}{}
						continue
					}
					if !isStream {
						status, code, message := http.StatusInternalServerError, "accounting_error", "用量记账失败"
						if user.IsInsufficientBalance(recordErr) {
							status, code, message = http.StatusPaymentRequired, "insufficient_balance", recordErr.Error()
						}
						s.writeBufferedResponse(writer, status, openAIError(code, message), http.Header{"Content-Type": []string{"application/json"}})
					}
					return nil
				}
				// 流式响应在写出内容后被截断：客户端拿到的是半截回答，不能算成功，
				// 也无法再切换候选重放。客户端主动断开（写入失败或请求上下文取消）
				// 属于下游行为，不参与渠道与模型的失败评分。
				truncated := streamTruncated(isStream, result)
				success := !truncated && result.status >= http.StatusOK && result.status < http.StatusMultipleChoices && result.errorMessage == "" && !result.timedOut
				switch {
				case truncated && !result.writerFailed && ctx.Err() == nil:
					// 流式响应被客户端截断：上游已出过内容，作为一次失败计入组合健康分。
					s.maybeAutoDisable(ctx, settings, candidate, failedAttemptResult(result, streamTruncatedReason))
				case success:
					s.resilience.ClearAutoDisableFailures(ctx, candidate.ChannelCredentialID)
					// 成功请求按上游响应速度加分：响应越快，模型健康分增长越多。
					// 必须带上实际的 ChannelCredentialID，使成功加分与失败扣分落在同一组合上，
					// 否则成功路径缺密钥会落到 (model, 0) 幽灵组合，与失败组合错配造成双计。
					_, _ = s.resilience.ApplyModelHealthScore(ctx, settings, system.ModelDisableInput{
						ChannelID:           candidate.ChannelID,
						ChannelCredentialID: candidate.ChannelCredentialID,
						ModelID:             candidate.ChannelModelID,
						Source:              system.AutoDisableSourceRelayRequest,
						Status:              result.status,
						Latency:             result.latency,
					})
				}
				// 收发报文落盘：非流式存还原后的完整响应体，流式存客户端视角的聚合内容。
				var payloadResponse json.RawMessage
				if isStream {
					payloadResponse = payloadAggregatedResponse(result)
				} else {
					responseBody := result.body
					if result.status >= http.StatusOK && result.status < http.StatusMultipleChoices {
						responseBody = sensitiveDataRestorer.restoreBufferedResponse(responseBody)
					}
					s.writeBufferedResponse(writer, result.status, responseBody, result.headers)
					payloadResponse = json.RawMessage(responseBody)
				}
				s.savePayloadLog(requestID, candidate, requestedModel, endpoint, isStream, attempts, body, result, payloadResponse)
				s.scheduleModelQualityAnalysis(ctx, requestID, candidate, requestedModel, endpoint, body, isStream, settings.ModelQualityDetectionEnabled, result)
				return nil
			}
		}
	}
	if attempts > 0 {
		last = failedAttemptResult(last, "All eligible channels failed")
		last.attemptFlow = attemptFlow
		if recordErr := s.record(ctx, requestID, key, lastCandidate, clientIP, endpoint, requestedModel, isStream, attempts, startedAt, last); recordErr != nil {
			g.Log().Errorf(ctx, "record failed request %s: %v", requestID, recordErr)
		}
		s.finishFailedRequest(writer, requestID, lastCandidate, requestedModel, endpoint, isStream, attempts, body, last, sensitiveDataRestorer)
		if len(gatePayload) > 0 {
			s.saveUpstreamPayloadLog(requestID, gatePayloadCandidate, requestedModel, gatePayloadStatus, gatePayload)
		}
		return nil
	} else {
		last = failedAttemptResult(last, "All eligible channels failed")
		// attempts==0 意味着所有候选渠道在选凭证阶段就被跳过（组合冷却、凭证冷却或无可用
		// 密钥），忽略组合冷却的兜底轮也没能发出任何上游请求。请求从未到达上游、也不会出现
		// 在用量列表里。这里补一条用量记录（503）+ WARN 日志，避免客户端看到 503 而管理端
		// 查无此请求。渠道信息取第一个候选（仅为落库展示），计费按未定价处理，不会扣费。
		last.attemptFlow = attemptFlow
		last.status = http.StatusServiceUnavailable
		last.body = openAIError("server_error", retryableAvailabilityMessage)
		lastCandidate = candidates[0]
		lastCandidate.ChannelCredentialID = 0
		lastCandidate.APIKeyCipher = ""
		requestID := newRequestID()
		startedAt := time.Now()
		skippedBy := summarizeCandidateSkips(candidates, skipReasons)
		last.errorMessage = "全部候选渠道在选凭证阶段被跳过：" + skippedBy
		if recordErr := s.record(ctx, requestID, key, lastCandidate, clientIP, endpoint, requestedModel, isStream, 0, startedAt, last); recordErr != nil {
			g.Log().Errorf(ctx, "record no-attempt request %s: %v", requestID, recordErr)
		}
		g.Log().Warningf(ctx, "relay %s: request rejected before any upstream attempt (model %s, candidates %d, skip reasons: %s)", clientIP, requestedModel, len(candidates), skippedBy)
	}
	return gerror.Wrap(ErrEligibleChannelsExhausted, "all eligible channels failed")
}

package usage

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/shopspring/decimal"

	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/logic/system"
	"github.com/yunloli/aiferry/internal/model/do"
)

type sUsage struct {
	location IPLocator
	settings *system.Service
}

type TokenUsage struct {
	Input       *uint64 `json:"input"`
	CachedInput *uint64 `json:"cachedInput"`
	CacheWrite  *uint64 `json:"cacheWrite"`
	CacheMiss   *uint64 `json:"cacheMiss"`
	ImageInput  *uint64 `json:"imageInput"`
	AudioInput  *uint64 `json:"audioInput"`
	Output      *uint64 `json:"output"`
	AudioOutput *uint64 `json:"audioOutput"`
	Total       *uint64 `json:"total"`
}

type PriceRates struct {
	Input       *float64
	CachedInput *float64
	CacheWrite  *float64
	Output      *float64
	ImageInput  *float64
	AudioInput  *float64
	AudioOutput *float64
	Request     *float64
}

type AttemptFlowStep struct {
	ChannelName string `json:"channelName"`
	// Endpoint 是这一步实际请求的上游端点（如 /responses、/chat/completions）。
	// 协议回退会在同一渠道内产生多个步骤，端点说明每一跳的去向。
	Endpoint     string `json:"endpoint,omitempty"`
	DurationMs   int64  `json:"durationMs"`
	FirstTokenMs *int64 `json:"firstTokenMs,omitempty"`
	Status       *uint  `json:"status,omitempty"`
	Error        string `json:"error,omitempty"`
}

type RecordInput struct {
	RequestID           string
	UserID              uint64
	APIKeyID            uint64
	ChannelID           uint64
	ChannelCredentialID uint64
	Endpoint            string
	UpstreamEndpoint    string
	ProtocolConversion  string
	ClientIP            string
	IPLocation          string
	RequestedModel      string
	UpstreamModel       string
	ReasoningEffort     string
	HealthScoreAtRequest *int
	HTTPStatus          int
	Stream              bool
	Tokens              TokenUsage
	EstimatedCost       *decimal.Decimal
	BillingDetails      *BillingBreakdown
	DurationMs          int64
	FirstTokenMs        *int64
	Attempts            int
	AttemptFlow         []AttemptFlowStep
	ErrorMessage        string
}

type Summary struct {
	Requests       int64    `json:"requests" orm:"requests"`
	Successes      int64    `json:"successes" orm:"successes"`
	InputTokens    uint64   `json:"inputTokens" orm:"input_tokens"`
	OutputTokens   uint64   `json:"outputTokens" orm:"output_tokens"`
	TotalTokens    uint64   `json:"totalTokens" orm:"total_tokens"`
	EstimatedCost  *float64 `json:"estimatedCost" orm:"estimated_cost"`
	AverageLatency float64  `json:"averageLatency" orm:"average_latency"`
}

type TrendPoint struct {
	Bucket        string   `json:"bucket" orm:"bucket"`
	Requests      int64    `json:"requests" orm:"requests"`
	InputTokens   uint64   `json:"inputTokens" orm:"input_tokens"`
	OutputTokens  uint64   `json:"outputTokens" orm:"output_tokens"`
	EstimatedCost *float64 `json:"estimatedCost" orm:"estimated_cost"`
}

type Breakdown struct {
	Name          string   `json:"name" orm:"name"`
	Requests      int64    `json:"requests" orm:"requests"`
	TotalTokens   uint64   `json:"totalTokens" orm:"total_tokens"`
	EstimatedCost *float64 `json:"estimatedCost" orm:"estimated_cost"`
}

type CostDistributionPoint struct {
	Bucket        string  `json:"bucket" orm:"bucket"`
	EstimatedCost float64 `json:"estimatedCost" orm:"estimated_cost"`
}

type RecentCostModel struct {
	Name   string                  `json:"name"`
	Points []CostDistributionPoint `json:"points"`
}

type RecentCostDistribution struct {
	TotalEstimatedCost float64           `json:"totalEstimatedCost"`
	BucketUnit         string            `json:"bucketUnit"`
	Models             []RecentCostModel `json:"models"`
}

type Dashboard struct {
	Summary         Summary                `json:"summary"`
	Trend           []TrendPoint           `json:"trend"`
	TrendBucketUnit string                 `json:"trendBucketUnit"`
	ByModel         []Breakdown            `json:"byModel"`
	ByChannel       []Breakdown            `json:"byChannel"`
	RecentCost      RecentCostDistribution `json:"recentCost"`
}

type UserSummary struct {
	Days          int     `json:"days"`
	Requests      int64   `json:"requests" orm:"requests"`
	Successes     int64   `json:"successes" orm:"successes"`
	InputTokens   uint64  `json:"inputTokens" orm:"input_tokens"`
	OutputTokens  uint64  `json:"outputTokens" orm:"output_tokens"`
	TotalTokens   uint64  `json:"totalTokens" orm:"total_tokens"`
	EstimatedCost float64 `json:"estimatedCost" orm:"estimated_cost"`
}

type LogView struct {
	Id                     uint64            `json:"id" orm:"id"`
	RequestId              string            `json:"requestId" orm:"request_id"`
	UserId                 uint64            `json:"userId" orm:"user_id"`
	APIKeyId               uint64            `json:"-" orm:"api_key_id"`
	ChannelId              uint64            `json:"-" orm:"channel_id"`
	ChannelCredentialId    uint64            `json:"-" orm:"channel_credential_id"`
	UserName               string            `json:"userName" orm:"user_name"`
	APIKeyName             string            `json:"apiKeyName" orm:"api_key_name"`
	ChannelName            string            `json:"channelName" orm:"channel_name"`
	ChannelCredentialIndex uint              `json:"channelCredentialIndex" orm:"channel_credential_index"`
	// ChannelCredentialRemark 是渠道密钥的自定义备注，为空表示该密钥没有备注。
	// 只做展示补充，不参与筛选与计费，缺失时前端继续显示渠道名与序号。
	ChannelCredentialRemark string           `json:"channelCredentialRemark" orm:"-"`
	Endpoint               string            `json:"endpoint" orm:"endpoint"`
	UpstreamEndpoint       string            `json:"upstreamEndpoint" orm:"upstream_endpoint"`
	ProtocolConversion     string            `json:"protocolConversion" orm:"protocol_conversion"`
	ClientIP               string            `json:"clientIp" orm:"client_ip"`
	IPLocation             string            `json:"ipLocation" orm:"ip_location"`
	RequestedModel         string            `json:"requestedModel" orm:"requested_model"`
	UpstreamModel          string            `json:"upstreamModel" orm:"upstream_model"`
	ReasoningEffort        string            `json:"reasoningEffort" orm:"reasoning_effort"`
	HealthScoreAtRequest  *int              `json:"modelHealthScore,omitempty" orm:"health_score_at_request"`
	HttpStatus             uint              `json:"httpStatus" orm:"http_status"`
	IsStream               int               `json:"isStream" orm:"is_stream"`
	InputTokens            *uint64           `json:"inputTokens" orm:"input_tokens"`
	CachedInputTokens      *uint64           `json:"cachedInputTokens" orm:"cached_input_tokens"`
	OutputTokens           *uint64           `json:"outputTokens" orm:"output_tokens"`
	TotalTokens            *uint64           `json:"totalTokens" orm:"total_tokens"`
	EstimatedCost          *float64          `json:"estimatedCost" orm:"estimated_cost"`
	BillingDetailsJSON     string            `json:"-" orm:"billing_details_json"`
	BillingDetails         *BillingBreakdown `json:"billingDetails,omitempty" orm:"-"`
	DurationMs             uint64            `json:"durationMs" orm:"duration_ms"`
	FirstTokenMs           *uint64           `json:"firstTokenMs" orm:"first_token_ms"`
	Attempts               uint              `json:"attempts" orm:"attempts"`
	AttemptFlowJSON        string            `json:"-" orm:"attempt_flow_json"`
	AttemptFlow            []AttemptFlowStep `json:"attemptFlow" orm:"-"`
	ErrorMessage           string            `json:"errorMessage" orm:"error_message"`
	CreatedAt              time.Time         `json:"createdAt" orm:"created_at"`
}

type LogSummary struct {
	Requests      int64   `json:"requests" orm:"requests"`
	EstimatedCost float64 `json:"estimatedCost" orm:"estimated_cost"`
}

type LogPage struct {
	Items    []LogView  `json:"items"`
	Summary  LogSummary `json:"summary"`
	StartAt  time.Time  `json:"startAt"`
	EndAt    time.Time  `json:"endAt"`
	Total    int        `json:"total"`
	Page     int        `json:"page"`
	PageSize int        `json:"pageSize"`
}

func New(location IPLocator, settings ...*system.Service) *sUsage {
	service := &sUsage{location: location}
	if len(settings) > 0 {
		service.settings = settings[0]
	}
	return service
}

func (s *sUsage) timeLocation(ctx context.Context) *time.Location {
	if s.settings == nil {
		return time.Local
	}
	location, err := time.LoadLocation(s.settings.TimeZone(ctx))
	if err != nil {
		return time.Local
	}
	return location
}

func (s *sUsage) Record(ctx context.Context, input RecordInput) error {
	input.IPLocation = s.resolveIPLocation(input.ClientIP, input.IPLocation)
	data := do.UsageLogs{
		RequestId:          input.RequestID,
		UserId:             input.UserID,
		ApiKeyId:           input.APIKeyID,
		ChannelId:          input.ChannelID,
		Endpoint:           input.Endpoint,
		UpstreamEndpoint:   input.UpstreamEndpoint,
		ProtocolConversion: input.ProtocolConversion,
		ClientIp:           input.ClientIP,
		IpLocation:         input.IPLocation,
		RequestedModel:     input.RequestedModel,
		UpstreamModel:      input.UpstreamModel,
		HttpStatus:         input.HTTPStatus,
		IsStream:           boolInt(input.Stream),
		DurationMs:         input.DurationMs,
		Attempts:           input.Attempts,
		ErrorMessage:       truncate(input.ErrorMessage, 1024),
	}
	if input.ReasoningEffort != "" {
		data.ReasoningEffort = input.ReasoningEffort
	}
	if input.HealthScoreAtRequest != nil {
		data.HealthScoreAtRequest = *input.HealthScoreAtRequest
	}
	if input.ChannelCredentialID > 0 {
		data.ChannelCredentialId = input.ChannelCredentialID
	} else {
		data.ChannelCredentialId = gdb.Raw("NULL")
	}
	if input.APIKeyID == 0 {
		data.ApiKeyId = gdb.Raw("NULL")
	}
	if input.ClientIP == "" {
		data.ClientIp = gdb.Raw("NULL")
	}
	if input.IPLocation == "" {
		data.IpLocation = gdb.Raw("NULL")
	}
	if input.Tokens.Input != nil {
		data.InputTokens = *input.Tokens.Input
	}
	if input.Tokens.CachedInput != nil {
		data.CachedInputTokens = *input.Tokens.CachedInput
	}
	if input.Tokens.Output != nil {
		data.OutputTokens = *input.Tokens.Output
	}
	if input.Tokens.Total != nil {
		data.TotalTokens = *input.Tokens.Total
	}
	if input.EstimatedCost != nil {
		data.EstimatedCost = *input.EstimatedCost
	}
	if input.BillingDetails != nil {
		encoded, err := input.BillingDetails.JSON()
		if err != nil {
			return gerror.Wrap(err, "encode billing details")
		}
		data.BillingDetailsJson = encoded
	}
	if input.FirstTokenMs != nil {
		data.FirstTokenMs = *input.FirstTokenMs
	}
	if len(input.AttemptFlow) > 0 {
		encoded, err := json.Marshal(input.AttemptFlow)
		if err != nil {
			return gerror.Wrap(err, "encode attempt flow")
		}
		data.AttemptFlowJson = string(encoded)
	}
	_, err := dao.UsageLogs.Ctx(ctx).Data(data).Insert()
	return gerror.Wrap(err, "record usage")
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

type Service = sUsage

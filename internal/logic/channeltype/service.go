package channeltype

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/config"
	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/logic/cache"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

const (
	AdapterNone        = "none"
	AdapterOpenAICosts = "openai_costs"
	AdapterSub2API     = "sub2api_usage"
	AdapterNewAPI      = "newapi_balance"
	AdapterCustomJSON  = "custom_json"
	AdapterQiniuCosts  = "qiniu_costs"
	AdapterSiliconFlow = "siliconflow_balance"
	AdapterOpenRouter  = "openrouter_credits"
	AdapterZhipuQuota  = "zhipu_coding_plan"
	AdapterOpenCodeGo = "opencode_go_usage"
	AdapterCodexUsage = "codex_usage"
	AdapterVolcAFP    = "volcengine_afp"
	AdapterWorkBuddy  = "workbuddy_credits"
	// AdapterQiniuUsage remains supported for custom types created before 0.5.18.
	AdapterQiniuUsage  = "qiniu_usage"
	AdapterNewAPIRatio = "newapi_ratio"

	// 登录适配器：声明渠道支持"登录换取凭据"而不是手工填写密钥。
	AdapterLoginNone         = "none"
	AdapterLoginExternalLink = "external_link"
	AdapterLoginCodexDevice  = "codex_device"

	ValueTypeCost  = "cost"
	ValueTypeUsage = "usage"

	AuthNone          = "none"
	AuthChannelKey    = "channel_key"
	AuthManagementKey = "management_key"
)

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,63}$`)

type ModelConfig struct {
	Method       string `json:"method"`
	Path         string `json:"path"`
	ListPath     string `json:"listPath"`
	IDPath       string `json:"idPath"`
	AuthType     string `json:"authType"`
	HeaderName   string `json:"headerName"`
	HeaderPrefix string `json:"headerPrefix"`
}

type CostConfig struct {
	Adapter        string `json:"adapter"`
	ValueType      string `json:"valueType"`
	Method         string `json:"method"`
	Path           string `json:"path"`
	AuthType       string `json:"authType"`
	HeaderName     string `json:"headerName"`
	HeaderPrefix   string `json:"headerPrefix"`
	UsedPath       string `json:"usedPath"`
	RemainingPath  string `json:"remainingPath"`
	CurrencyPath   string `json:"currencyPath"`
	FixedCurrency  string `json:"fixedCurrency"`
	UsagePath      string `json:"usagePath"`
	UsageUnit      string `json:"usageUnit"`
	UsageType      string `json:"usageType"`
	UsageDimension string `json:"usageDimension"`
}

// IsUsageCost 判断该费用配置是「计数口径（额度/积分/Token 用量）」而不是金额。
// 计数口径的数值不能乘汇率、不能参与金额提醒与金额汇总。
func IsUsageCost(config CostConfig) bool {
	return config.ValueType == ValueTypeUsage || config.Adapter == AdapterQiniuUsage || config.Adapter == AdapterWorkBuddy
}

type PricingConfig struct {
	Adapter              string `json:"adapter"`
	Method               string `json:"method"`
	Path                 string `json:"path"`
	AuthType             string `json:"authType"`
	HeaderName           string `json:"headerName"`
	HeaderPrefix         string `json:"headerPrefix"`
	ListPath             string `json:"listPath"`
	ModelPath            string `json:"modelPath"`
	NamePath             string `json:"namePath"`
	CurrencyPath         string `json:"currencyPath"`
	ConditionsPath       string `json:"conditionsPath"`
	RatesPath            string `json:"ratesPath"`
	InputPricePath       string `json:"inputPricePath"`
	CachedInputPricePath string `json:"cachedInputPricePath"`
	CacheWritePricePath  string `json:"cacheWritePricePath"`
	OutputPricePath      string `json:"outputPricePath"`
	ImageInputPricePath  string `json:"imageInputPricePath"`
	AudioInputPricePath  string `json:"audioInputPricePath"`
	AudioOutputPricePath string `json:"audioOutputPricePath"`
	RequestPricePath     string `json:"requestPricePath"`
}

type EndpointConfig struct {
	Method         string `json:"method"`
	Path           string `json:"path"`
	RequestBody    string `json:"requestBody"`
	SupportsStream bool   `json:"supportsStream"`
	AuthType       string `json:"authType"`
	HeaderName     string `json:"headerName"`
	HeaderPrefix   string `json:"headerPrefix"`
}

// ProtocolConfig 声明渠道的协议端点偏好。零值表示按模型名自动推断：
// gpt-* 走上游 /responses，其余模型走 /chat/completions。
type ProtocolConfig struct {
	// ChatCompletionsOnly 表示该上游只提供 Chat Completions 端点，全部模型都
	// 直连 /chat/completions，不再按 gpt-* 前缀转投上游 /responses。
	// 适用于 Command Code 这类只暴露单一 OpenAI 兼容端点的聚合上游：
	// 先转投 /responses 必然失败再回退，等于每次请求多一次上游往返。
	ChatCompletionsOnly bool `json:"chatCompletionsOnly"`
	// MessagesPath 声明 Anthropic Messages 端点地址：相对路径（拼在渠道
	// 根地址后）或完整 URL。聚合网关常把 Messages 挂在与 Chat 不同的路径
	// 前缀下（如 opencode zen 的 …/zen/v1/messages），相对路径表达不了，
	// 因此允许完整 URL。留空回退缺省 /v1/messages。
	MessagesPath string `json:"messagesPath"`
	// MessagesModels 声明走 Anthropic Messages 协议的模型名单：`前缀-*`
	// 通配（如 union-*）或精确名（如 qwen3.7-max）。只在命中名单时把该
	// 模型的请求与测试切往 Messages 端点，其余模型不受影响。
	MessagesModels []string `json:"messagesModels"`
	// ForceUpstreamStream 声明该上游只接受流式 chat completions 请求：客户端以
	// 非流式方式请求时，转发层把请求体改成 stream=true，再把上游 SSE 聚合回
	// 非流式 JSON。WorkBuddy 系（copilot.tencent.com）的非流式请求会被网关直接
	// 400 且不返回响应体，属于硬性要求，不是可选优化。
	ForceUpstreamStream bool `json:"forceUpstreamStream"`
	// RerankModels 声明使用标准 /rerank 端点的模型名单，支持 `前缀-*` 通配或精确名。
	// auto 测试模式命中时优先选择 rerank；同时按模型名中的 rerank 关键字识别。
	RerankModels []string `json:"rerankModels"`
}

type Config struct {
	BaseURL   string                    `json:"baseUrl"`
	Models    ModelConfig               `json:"models"`
	Costs     CostConfig                `json:"costs"`
	Pricing   PricingConfig             `json:"pricing"`
	Audio     AudioConfig               `json:"audio"`
	Video     VideoConfig               `json:"video"`
	Quota     QuotaConfig               `json:"quota"`
	Login     LoginConfig               `json:"login"`
	Protocol  ProtocolConfig            `json:"protocol"`
	Endpoints map[string]EndpointConfig `json:"endpoints"`
}

// LoginConfig 声明渠道类型的登录方式。adapter 决定登录形态，而登录形态由各平台
// 官方方式决定：
//
//	external_link —— 浏览器外链 SSO。服务端先向平台申请一次性登录地址，把地址交给
//	管理员在浏览器打开（微信扫码、账号密码、企业 SSO 均由平台登录页自行决定），
//	服务端只轮询换票，因此不依赖登录时所在设备的任何本地组件。
//
// adapter 留空或 "none" 表示该渠道类型不支持登录，凭据只能手工填写密钥。
type LoginConfig struct {
	// Adapter 登录适配器：external_link 外链登录或 codex_device 设备授权。
	Adapter string `json:"adapter"`
	// Platform 传给平台登录接口的 platform 参数（如 workbuddy）。
	Platform string `json:"platform"`
	// PrefixPath 登录接口在 /v2 之后的路径前缀（如 /plugin）。
	PrefixPath string `json:"prefixPath"`
}

// QuotaConfig 声明渠道类型的套餐额度查询能力（如 GLM Coding Plan 的
// 5 小时窗口、每周窗口与 MCP 月度调用）。adapter 留空或 "none" 表示不支持。
// quota.Path 相对渠道 API 根地址的 host 根解析（如根地址为
// https://open.bigmodel.cn/api/coding/paas/v4，路径 /api/monitor/usage/quota/limit
// 解析为 https://open.bigmodel.cn/api/monitor/usage/quota/limit）。
type QuotaConfig struct {
	Adapter      string `json:"adapter"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	AuthType     string `json:"authType"`
	HeaderName   string `json:"headerName"`
	HeaderPrefix string `json:"headerPrefix"`
}

// AudioConfig 声明渠道的音频接口形态：
// adapter "openai"（默认）走标准 /audio/speech、/audio/transcriptions；
// adapter "chat" 表示上游没有独立音频端点，TTS/ASR 通过 chat completions 承载（如小米 MiMo）。
type AudioConfig struct {
	Adapter string `json:"adapter"`
}

// 音频适配器取值。
const (
	AudioAdapterOpenAI = "openai"
	AudioAdapterChat   = "chat"
)

// VideoConfig 声明渠道的视频接口形态：
// adapter "openai"（默认）走标准 /videos 创建与查询；
// adapter "minimax" 走 MiniMax 私有协议（/v2/video_generation，content 数组载荷）；
// adapter "volcengine_ark" 走火山方舟内容生成任务协议（/contents/generations/tasks）。
type VideoConfig struct {
	Adapter string `json:"adapter"`
}

// 视频适配器取值。
const (
	VideoAdapterOpenAI        = "openai"
	VideoAdapterMiniMax       = "minimax"
	VideoAdapterVolcengineArk = "volcengine_ark"
)

type View struct {
	Id        uint64    `json:"id"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	Config    Config    `json:"config"`
	Status    int       `json:"status"`
	BuiltIn   int       `json:"builtIn"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type sChannelType struct {
	builtins       *config.BuiltinRegistry
	redis          cache.Cache
	builtinConfigs map[string]Config
}

func New(builtins *config.BuiltinRegistry, store cache.Cache) *sChannelType {
	parsed := make(map[string]Config)
	if builtins != nil {
		for _, item := range builtins.ChannelTypes {
			if cfg, err := ParseConfig(item.Config); err == nil {
				parsed[item.Code] = cfg
			}
		}
	}
	return &sChannelType{builtins: builtins, redis: store, builtinConfigs: parsed}
}

func (s *sChannelType) builtinConfig(item config.BuiltinChannelType) (Config, error) {
	if cfg, ok := s.builtinConfigs[item.Code]; ok {
		return cloneConfig(cfg), nil
	}
	return ParseConfig(item.Config)
}

func cloneConfig(cfg Config) Config {
	if len(cfg.Endpoints) > 0 {
		copied := make(map[string]EndpointConfig, len(cfg.Endpoints))
		for k, v := range cfg.Endpoints {
			copied[k] = v
		}
		cfg.Endpoints = copied
	}
	return cfg
}

func ValidateBuiltins(builtins *config.BuiltinRegistry) error {
	for _, item := range builtins.ChannelTypes {
		if _, err := ParseConfig(item.Config); err != nil {
			return gerror.Wrapf(err, "invalid built-in channel type %s", item.Code)
		}
	}
	return nil
}

func DefaultConfig() Config {
	return Config{
		BaseURL: "https://api.openai.com/v1",
		Models: ModelConfig{
			Method: "GET", Path: "/models", ListPath: "data", IDPath: "id",
			AuthType: AuthChannelKey, HeaderName: "Authorization", HeaderPrefix: "Bearer ",
		},
		Costs: CostConfig{
			Adapter: AdapterOpenAICosts, ValueType: ValueTypeCost, Method: "GET", Path: "/organization/costs",
			AuthType: AuthManagementKey, HeaderName: "Authorization", HeaderPrefix: "Bearer ", FixedCurrency: "USD",
		},
		Pricing: PricingConfig{Adapter: AdapterNone, Method: "GET", AuthType: AuthChannelKey, HeaderName: "Authorization", HeaderPrefix: "Bearer "},
		Audio:   AudioConfig{Adapter: AudioAdapterOpenAI},
		Video:   VideoConfig{Adapter: VideoAdapterOpenAI},
		Endpoints: map[string]EndpointConfig{
			"chatCompletions":       defaultEndpoint("POST", "/chat/completions", "json", true),
			"responses":             defaultEndpoint("POST", "/responses", "json", true),
			"embeddings":            defaultEndpoint("POST", "/embeddings", "json", false),
			"rerank":                defaultEndpoint("POST", "/rerank", "json", false),
			"imagesGenerations":     defaultEndpoint("POST", "/images/generations", "json", false),
			"imagesEdits":           defaultEndpoint("POST", "/images/edits", "multipart", false),
			"audioSpeech":           defaultEndpoint("POST", "/audio/speech", "json", false),
			"audioTranscriptions":   defaultEndpoint("POST", "/audio/transcriptions", "multipart", false),
			"audioTranslations":     defaultEndpoint("POST", "/audio/translations", "multipart", false),
			"videoGenerations":      defaultEndpoint("POST", "/videos", "json", false),
			"videoRetrieve":         defaultEndpoint("GET", "/videos/{video_id}", "none", false),
			"videoContent":          defaultEndpoint("GET", "/videos/{video_id}/content", "none", false),
			"videoRemix":            defaultEndpoint("POST", "/videos/{video_id}/remix", "multipart", false),
			"moderations":           defaultEndpoint("POST", "/moderations", "json", false),
			"files":                 defaultEndpoint("POST", "/files", "multipart", false),
			"batches":               defaultEndpoint("POST", "/batches", "json", false),
			"fineTuningJobs":        defaultEndpoint("POST", "/fine_tuning/jobs", "json", false),
			"realtimeSessions":      defaultEndpoint("POST", "/realtime/sessions", "json", false),
			"realtimeClientSecrets": defaultEndpoint("POST", "/realtime/client_secrets", "json", false),
		},
	}
}

func defaultEndpoint(method, path, requestBody string, supportsStream bool) EndpointConfig {
	return EndpointConfig{
		Method: method, Path: path, RequestBody: requestBody, SupportsStream: supportsStream,
		AuthType: AuthChannelKey, HeaderName: "Authorization", HeaderPrefix: "Bearer ",
	}
}

func (s *sChannelType) List(ctx context.Context) ([]View, error) {
	rows := make([]entity.ChannelTypes, 0)
	if err := dao.ChannelTypes.Ctx(ctx).
		Where(dao.ChannelTypes.Columns().BuiltIn, 0).
		OrderAsc(dao.ChannelTypes.Columns().Name).
		Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "list channel types")
	}
	views := make([]View, 0, len(s.builtins.ChannelTypes)+len(rows))
	for _, item := range s.builtins.ChannelTypes {
		view, err := toView(builtinEntity(item))
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	for _, row := range rows {
		view, err := toView(row)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *sChannelType) Get(ctx context.Context, id uint64) (entity.ChannelTypes, Config, error) {
	if item, exists := s.builtins.ChannelTypeByID(id); exists {
		row := builtinEntity(item)
		parsed, err := s.builtinConfig(item)
		return row, parsed, err
	}
	var row entity.ChannelTypes
	if err := dao.ChannelTypes.Ctx(ctx).Where(dao.ChannelTypes.Columns().Id, id).Where(dao.ChannelTypes.Columns().BuiltIn, 0).Scan(&row); err != nil {
		return row, Config{}, gerror.Wrap(err, "find channel type")
	}
	if row.Id == 0 {
		return row, Config{}, gerror.New("channel type not found")
	}
	config, err := ParseConfig([]byte(row.ConfigJson))
	return row, config, err
}

// 自定义渠道类型缓存：非内置类型 GetByCode 默认查库，而音频转发热路径
// （AudioAdapterFor）每请求都会调用。自定义类型极少变更，用 5 分钟 TTL
// 缓存；写路径（Create/Update/SetStatus/Delete）主动失效，TTL 兜底。
const customTypeCacheTTL = 5 * time.Minute

func customTypeCacheKey(code string) string {
	return "aiferry:channel-type:" + code
}

func (s *sChannelType) invalidateCustomType(ctx context.Context, code string) {
	if s.redis == nil {
		return
	}
	_ = s.redis.Del(ctx, customTypeCacheKey(code)).Err()
}

// IsRetiredCode 防止残存渠道或路由缓存将旧订阅转成普通 API 请求。
func IsRetiredCode(code string) bool {
	return strings.EqualFold(strings.TrimSpace(code), "gemini_subscription")
}

func (s *sChannelType) GetByCode(ctx context.Context, code string) (entity.ChannelTypes, Config, error) {
	if IsRetiredCode(code) {
		return entity.ChannelTypes{}, Config{}, gerror.New("该渠道类型已停用")
	}
	if item, exists := s.builtins.ChannelTypeByCode(code); exists {
		row := builtinEntity(item)
		parsed, err := s.builtinConfig(item)
		return row, parsed, err
	}
	if s.redis != nil {
		if encoded, err := s.redis.Get(ctx, customTypeCacheKey(code)).Bytes(); err == nil {
			var row entity.ChannelTypes
			if err := json.Unmarshal(encoded, &row); err == nil && row.Id != 0 {
				config, parseErr := ParseConfig([]byte(row.ConfigJson))
				return row, config, parseErr
			}
			_ = s.redis.Del(ctx, customTypeCacheKey(code)).Err()
		}
	}
	var row entity.ChannelTypes
	if err := dao.ChannelTypes.Ctx(ctx).
		Where(dao.ChannelTypes.Columns().Code, strings.TrimSpace(code)).
		Where(dao.ChannelTypes.Columns().BuiltIn, 0).
		Scan(&row); err != nil {
		return row, Config{}, gerror.Wrap(err, "find channel type")
	}
	if row.Id == 0 {
		return row, Config{}, gerror.New("channel type not found")
	}
	config, err := ParseConfig([]byte(row.ConfigJson))
	if err != nil {
		return row, Config{}, err
	}
	if s.redis != nil {
		if encoded, err := json.Marshal(row); err == nil {
			_ = s.redis.Set(ctx, customTypeCacheKey(code), encoded, customTypeCacheTTL).Err()
		}
	}
	return row, config, nil
}

func (s *sChannelType) Create(ctx context.Context, input adminapi.ChannelTypeInput) (uint64, error) {
	name, code := strings.TrimSpace(input.Name), strings.TrimSpace(input.Code)
	if !codePattern.MatchString(code) {
		return 0, gerror.New("channel type code must start with a lowercase letter and contain only lowercase letters, numbers, underscores, or hyphens")
	}
	if IsRetiredCode(code) {
		return 0, gerror.New("该渠道类型代码已停用")
	}
	if _, exists := s.builtins.ChannelTypeByCode(code); exists {
		return 0, gerror.New("渠道类型代码已由本地内置配置占用")
	}
	config, err := ParseConfig(input.Config)
	if err != nil {
		return 0, err
	}
	encoded, _ := json.Marshal(config)
	id, err := dao.ChannelTypes.Ctx(ctx).Data(do.ChannelTypes{
		Name:       name,
		Code:       code,
		ConfigJson: string(encoded),
		Status:     1,
		BuiltIn:    0,
	}).InsertAndGetId()
	if err != nil {
		return 0, gerror.Wrap(err, "create channel type")
	}
	return uint64(id), nil
}

func (s *sChannelType) Update(ctx context.Context, id uint64, input adminapi.ChannelTypeInput) error {
	current, _, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if current.BuiltIn == 1 {
		return gerror.New("内置渠道类型由 manifest/builtins.json 管理")
	}
	if strings.TrimSpace(input.Code) != current.Code {
		return gerror.New("channel type code cannot be changed")
	}
	config, err := ParseConfig(input.Config)
	if err != nil {
		return err
	}
	encoded, _ := json.Marshal(config)
	if _, err = dao.ChannelTypes.Ctx(ctx).Where(dao.ChannelTypes.Columns().Id, id).Data(do.ChannelTypes{
		Name:       strings.TrimSpace(input.Name),
		ConfigJson: string(encoded),
	}).Update(); err != nil {
		return gerror.Wrap(err, "update channel type")
	}
	return nil
}

func (s *sChannelType) SetStatus(ctx context.Context, id uint64, status int) error {
	current, _, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if current.BuiltIn == 1 {
		return gerror.New("内置渠道类型由 manifest/builtins.json 管理")
	}
	if _, err := dao.ChannelTypes.Ctx(ctx).Where(dao.ChannelTypes.Columns().Id, id).Data(do.ChannelTypes{Status: normalizeStatus(status)}).Update(); err != nil {
		return gerror.Wrap(err, "update channel type status")
	}
	s.invalidateCustomType(ctx, current.Code)
	return nil
}

func (s *sChannelType) Delete(ctx context.Context, id uint64) error {
	current, _, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if current.BuiltIn == 1 {
		return gerror.New("内置渠道类型由 manifest/builtins.json 管理")
	}
	count, err := dao.Channels.Ctx(ctx).Where(dao.Channels.Columns().Type, current.Code).Count()
	if err != nil {
		return gerror.Wrap(err, "check channel type usage")
	}
	if count > 0 {
		return gerror.New("channel type is in use and cannot be deleted")
	}
	if _, err = dao.ChannelTypes.Ctx(ctx).Where(dao.ChannelTypes.Columns().Id, id).Delete(); err != nil {
		return gerror.Wrap(err, "delete channel type")
	}
	return nil
}

func normalizeStatus(value int) int {
	if value == 0 {
		return 0
	}
	return 1
}

func builtinEntity(item config.BuiltinChannelType) entity.ChannelTypes {
	return entity.ChannelTypes{Id: item.ID, Name: item.Name, Code: item.Code, ConfigJson: string(item.Config), Status: 1, BuiltIn: 1}
}

func toView(row entity.ChannelTypes) (View, error) {
	config, err := ParseConfig([]byte(row.ConfigJson))
	if err != nil {
		return View{}, gerror.Wrapf(err, "invalid config for channel type %s", row.Code)
	}
	return View{
		Id: row.Id, Name: row.Name, Code: row.Code, Config: config,
		Status: row.Status, BuiltIn: row.BuiltIn, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

type Service = sChannelType

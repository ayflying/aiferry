package channel

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/logic/channeltype"
	"github.com/yunloli/aiferry/internal/logic/system"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

type CredentialView struct {
	Id uint64 `json:"id"`
	// Index 是当前渠道存留密钥按创建顺序排列的序号，物理删除后重新编号。
	// 历史调用日志仍保留，但被删密钥的外键引用会置空。
	Index                  uint       `json:"index"`
	KeyPrefix              string     `json:"keyPrefix"`
	CanRelogin             bool       `json:"canRelogin"`
	AuthExpired            bool       `json:"authExpired,omitempty"`
	AuthExpiredReason      string     `json:"authExpiredReason,omitempty"`
	AuthExpiredAt          *time.Time `json:"authExpiredAt,omitempty"`
	TokenExpiresAt         *time.Time `json:"tokenExpiresAt,omitempty"`
	Remark                 string     `json:"remark"`
	HasManagementKey       bool       `json:"hasManagementKey"`
	Status                 int        `json:"status"`
	AutoDisabled           bool       `json:"autoDisabled"`
	AutoDisabledAt         *time.Time `json:"autoDisabledAt"`
	AutoDisabledReason     string     `json:"autoDisabledReason"`
	AutoDisabledStatusCode *uint      `json:"autoDisabledStatusCode"`
	LastCostUsed           *float64   `json:"lastCostUsed"`
	LastCostRemaining      *float64   `json:"lastCostRemaining"`
	LastCostCurrency       string     `json:"lastCostCurrency"`
	LastCostAt             *time.Time `json:"lastCostAt"`
	LastCostUsage          *float64   `json:"lastCostUsage,omitempty"`
	LastCostUsageUnit      string     `json:"lastCostUsageUnit,omitempty"`
	LastCostUsageType      string     `json:"lastCostUsageType,omitempty"`
	LastCostUsageDimension string     `json:"lastCostUsageDimension,omitempty"`
	CreatedAt              time.Time  `json:"createdAt"`
}

type RouteCredential struct {
	ID           uint64
	APIKeyCipher string
}

type credentialRow struct {
	Id                     uint64     `orm:"id"`
	ChannelId              uint64     `orm:"channel_id"`
	KeyPrefix              string     `orm:"key_prefix"`
	Remark                 string     `orm:"remark"`
	KeyHash                string     `orm:"key_hash"`
	ApiKeyCipher           string     `orm:"api_key_cipher"`
	ManagementKeyCipher    string     `orm:"management_key_cipher"`
	Status                 int        `orm:"status"`
	AutoDisabledAt         *time.Time `orm:"auto_disabled_at"`
	AutoDisabledReason     string     `orm:"auto_disabled_reason"`
	AutoDisabledStatusCode *uint      `orm:"auto_disabled_status_code"`
	AutoDisabledSource     string     `orm:"auto_disabled_source"`
	LastCostUsed           *float64   `orm:"last_cost_used"`
	LastCostRemaining      *float64   `orm:"last_cost_remaining"`
	LastCostCurrency       string     `orm:"last_cost_currency"`
	LastCostAt             *time.Time `orm:"last_cost_at"`
	CreatedAt              time.Time  `orm:"created_at"`
}

func (s *sChannel) CreateCredential(ctx context.Context, channelID uint64, input adminapi.ChannelCredentialInput) (uint64, error) {
	channel, err := s.GetOwned(ctx, channelID)
	if err != nil {
		return 0, err
	}
	_, typeConfig, err := s.types.GetByCode(ctx, channel.Type)
	if err != nil {
		return 0, err
	}
	remark, err := normalizeCredentialRemark(input.Remark)
	if err != nil {
		return 0, err
	}
	plainText := strings.TrimSpace(input.APIKey)
	if strings.HasPrefix(plainText, codexCredentialPrefix) {
		return 0, gerror.New("不允许手工导入内部登录凭据，请使用平台登录")
	}
	var data do.ChannelCredentials
	if typeConfig.Login.Adapter == channeltype.AdapterLoginCodexDevice {
		data, err = s.manualCodexCredentialData(channelID, plainText)
	} else {
		data, err = s.newCredentialData(plainText)
	}
	if err != nil {
		return 0, err
	}
	managementKey, err := s.encryptOptionalCredentialKey(input.ManagementKey)
	if err != nil {
		return 0, err
	}
	data.ManagementKeyCipher = managementKey
	data.Remark = remark
	exists, err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{ChannelId: channelID, KeyHash: data.KeyHash}).Count()
	if err != nil {
		return 0, gerror.Wrap(err, "check duplicate channel credential")
	}
	if exists > 0 {
		return 0, gerror.New("该渠道已添加相同密钥")
	}
	data.ChannelId = channelID
	id, err := dao.ChannelCredentials.Ctx(ctx).Data(data).InsertAndGetId()
	if err != nil {
		return 0, credentialInsertError(err)
	}
	s.InvalidateListCache(ctx)
	return uint64(id), s.invalidateRoutes(ctx)
}

func (s *sChannel) createCredentialTx(ctx context.Context, channelID uint64, value string) error {
	data, err := s.newCredentialData(value)
	if err != nil {
		return err
	}
	data.ChannelId = channelID
	if _, err = dao.ChannelCredentials.Ctx(ctx).Data(data).Insert(); err != nil {
		return gerror.Wrap(err, "create initial channel credential")
	}
	s.invalidateCredentialCache(ctx)
	return nil
}

func (s *sChannel) ListCredentials(ctx context.Context, channelID uint64) ([]CredentialView, error) {
	channel, err := s.GetOwned(ctx, channelID)
	if err != nil {
		return nil, err
	}
	_, channelTypeConfig, err := s.types.GetByCode(ctx, channel.Type)
	if err != nil {
		return nil, err
	}
	rows := make([]credentialRow, 0)
	if err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{ChannelId: channelID}).OrderAsc(dao.ChannelCredentials.Columns().Id).Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "list channel credentials")
	}
	indexes, err := s.credentialDisplayIndexes(ctx, channelID)
	if err != nil {
		return nil, err
	}
	views := make([]CredentialView, 0, len(rows))
	for _, row := range rows {
		if err := s.ensureCredentialMetadata(ctx, &row); err != nil {
			return nil, err
		}
		view := credentialView(row, channelTypeConfig.Costs)
		s.populateCredentialLoginView(&view, channelTypeConfig.Login.Adapter, row)
		s.populateCredentialExpiryView(ctx, &view, channelTypeConfig.Login.Adapter, row)
		view.Index = indexes[row.Id]
		views = append(views, view)
	}
	return views, nil
}

// RevealCredential 解密并返回单把上游密钥明文，仅供管理端「显示密钥」用。
// 调用方（控制器）必须先通过邮箱验证窗口检查；明文只经 HTTPS 响应下发，
// 不落日志、不缓存。
func (s *sChannel) RevealCredential(ctx context.Context, channelID, credentialID uint64) (string, error) {
	if err := s.ensureOwned(ctx, channelID); err != nil {
		return "", err
	}
	credential, err := s.credentialByID(ctx, channelID, credentialID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(credential.ApiKeyCipher) == "" {
		return "", gerror.New("该密钥未保存密文，无法恢复明文")
	}
	plainText, err := s.app.Secrets.Decrypt(credential.ApiKeyCipher)
	if err != nil {
		return "", gerror.Wrap(err, "decrypt channel credential")
	}
	if isRetiredCredential(plainText) {
		return "", gerror.New("该登录凭据已停用，无法显示")
	}
	if strings.HasPrefix(plainText, codexCredentialPrefix) {
		credential, err := decodeCodexCredential(plainText)
		if err != nil {
			return "", err
		}
		// 显示账号访问令牌，而非含刷新令牌与服务端密封信息的内部封装。
		return credential.AccessToken, nil
	}
	return plainText, nil
}

// credentialDisplayIndexes 按当前存留密钥的创建顺序计算展示序号。
// 与用量明细、模型质量查询使用相同排序；物理删除后不保留编号占位。
func (s *sChannel) credentialDisplayIndexes(ctx context.Context, channelID uint64) (map[uint64]uint, error) {
	columns := dao.ChannelCredentials.Columns()
	credentials := make([]entity.ChannelCredentials, 0)
	if err := dao.ChannelCredentials.Ctx(ctx).Unscoped().
		Fields(columns.Id).
		Where(columns.ChannelId, channelID).
		OrderAsc(columns.Id).
		Scan(&credentials); err != nil {
		return nil, gerror.Wrap(err, "load channel credential display indexes")
	}
	orderedIDs := make([]uint64, 0, len(credentials))
	for _, credential := range credentials {
		orderedIDs = append(orderedIDs, credential.Id)
	}
	return credentialDisplayIndexes(orderedIDs), nil
}

// credentialDisplayIndexes 把按 id 升序的存留密钥 ID 列表编成 1..N 的序号。
func credentialDisplayIndexes(orderedIDs []uint64) map[uint64]uint {
	indexes := make(map[uint64]uint, len(orderedIDs))
	for position, id := range orderedIDs {
		indexes[id] = uint(position + 1)
	}
	return indexes
}

// SetCredentialManagementKey 为单把凭证设置或清除管理密钥。传 nil 或空白
// 表示清除（回到渠道级回退）。管理密钥与推理密钥是两个独立凭据：推理密钥
// 用于请求转发，管理密钥用于该上游账号的用量/余额/额度查询。
func (s *sChannel) SetCredentialManagementKey(ctx context.Context, channelID, credentialID uint64, input adminapi.ChannelCredentialManagementKeyInput) error {
	if err := s.ensureOwned(ctx, channelID); err != nil {
		return err
	}
	credential, err := s.credentialByID(ctx, channelID, credentialID)
	if err != nil {
		return err
	}
	cipher, err := s.encryptOptionalCredentialKey(input.ManagementKey)
	if err != nil {
		return err
	}
	data := do.ChannelCredentials{}
	if cipher == "" {
		data.ManagementKeyCipher = gdb.Raw("NULL")
	} else {
		data.ManagementKeyCipher = cipher
	}
	if _, err = dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: credential.Id}).Data(data).Update(); err != nil {
		return gerror.Wrap(err, "update channel credential management key")
	}
	s.invalidateCredentialCache(ctx)
	s.InvalidateListCache(ctx)
	return nil
}

func (s *sChannel) SetCredentialStatus(ctx context.Context, channelID, credentialID uint64, input adminapi.ChannelCredentialStatusInput) error {
	if err := s.ensureOwned(ctx, channelID); err != nil {
		return err
	}
	credential, err := s.credentialByID(ctx, channelID, credentialID)
	if err != nil {
		return err
	}
	previousStatus := credential.Status
	data := credentialAutoDisableCleared()
	data.Status = boolStatus(input.Status)
	if _, err = dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: credential.Id}).Data(data).Update(); err != nil {
		return gerror.Wrap(err, "update channel credential status")
	}
	s.clearCredentialTransient(ctx, credential.Id)
	s.resilience.ResetCredentialRecoverySchedule(ctx, credential.Id)
	s.InvalidateListCache(ctx)
	if err = s.invalidateRoutes(ctx); err != nil {
		return err
	}
	// 一把密钥就是一个独立上游账号：管理端手动启停也要发信，与自动禁用同一套措辞。
	if previousStatus != boolStatus(input.Status) {
		s.resilience.NotifyCredentialStatusChange(ctx, system.CredentialStatusNotification{
			ChannelID:           channelID,
			CredentialID:        credential.Id,
			CredentialKeyPrefix: credential.KeyPrefix,
			Recovered:           boolStatus(input.Status) == 1,
			Manual:              true,
			Source:              "manual",
			Reason:              "管理端手动调整密钥状态",
		})
	}
	return nil
}

func (s *sChannel) DeleteCredential(ctx context.Context, channelID, credentialID uint64) error {
	if err := s.ensureOwned(ctx, channelID); err != nil {
		return err
	}
	credential, err := s.credentialByID(ctx, channelID, credentialID)
	if err != nil {
		return err
	}
	if err = dao.ChannelCredentials.Transaction(ctx, func(txCtx context.Context, _ gdb.TX) error {
		if _, deleteErr := dao.ApiKeyChannelCredentials.Ctx(txCtx).Where(do.ApiKeyChannelCredentials{ChannelCredentialId: credential.Id}).Delete(); deleteErr != nil {
			return gerror.Wrap(deleteErr, "remove channel credential bindings")
		}
		if _, deleteErr := dao.ChannelCredentialCostSnapshots.Ctx(txCtx).Where(do.ChannelCredentialCostSnapshots{ChannelCredentialId: credential.Id}).Delete(); deleteErr != nil {
			return gerror.Wrap(deleteErr, "remove channel credential cost snapshots")
		}
		if _, deleteErr := dao.ChannelModelCredentials.Ctx(txCtx).Where(do.ChannelModelCredentials{ChannelCredentialId: credential.Id}).Delete(); deleteErr != nil {
			return gerror.Wrap(deleteErr, "remove channel model credential states")
		}
		if _, deleteErr := dao.ChannelCredentials.Ctx(txCtx).Unscoped().Where(do.ChannelCredentials{Id: credential.Id}).Delete(); deleteErr != nil {
			return gerror.Wrap(deleteErr, "delete channel credential")
		}
		return nil
	}); err != nil {
		return err
	}
	s.clearCredentialTransient(ctx, credential.Id)
	s.InvalidateListCache(ctx)
	return s.invalidateRoutes(ctx)
}

func (s *sChannel) HasAvailableCredential(ctx context.Context, channelID uint64) (bool, error) {
	credentials, err := s.availableCredentials(ctx, channelID, nil)
	return len(credentials) > 0, err
}

func isMissingCredentialBindingError(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

// 凭证绑定缓存：SelectCredential 首次尝试（excluded==nil）会查询
// api_key_channel_credentials 确定密钥的固定绑定凭证。绑定关系本身只在
// 首次使用或重试切换时变化，属低频写，用 60 秒 TTL 缓存消除热路径查询。
// 绑定写入路径（bindFirstCredential/replaceCredentialBinding）会主动失效。
const credentialBindingCacheTTL = 60 * time.Second

func credentialBindingCacheKey(apiKeyID, channelID uint64) string {
	return fmt.Sprintf("aiferry:credential-binding:%d:%d", apiKeyID, channelID)
}

func (s *sChannel) readCredentialBindingCache(ctx context.Context, apiKeyID, channelID uint64) (entity.ApiKeyChannelCredentials, bool) {
	encoded, err := s.app.Redis.Get(ctx, credentialBindingCacheKey(apiKeyID, channelID)).Bytes()
	if err != nil {
		return entity.ApiKeyChannelCredentials{}, false
	}
	var binding entity.ApiKeyChannelCredentials
	if err := json.Unmarshal(encoded, &binding); err != nil || binding.ApiKeyId != apiKeyID {
		_ = s.app.Redis.Del(ctx, credentialBindingCacheKey(apiKeyID, channelID)).Err()
		return entity.ApiKeyChannelCredentials{}, false
	}
	return binding, true
}

func (s *sChannel) writeCredentialBindingCache(ctx context.Context, apiKeyID, channelID uint64, binding entity.ApiKeyChannelCredentials) {
	encoded, err := json.Marshal(binding)
	if err != nil {
		return
	}
	_ = s.app.Redis.Set(ctx, credentialBindingCacheKey(apiKeyID, channelID), encoded, credentialBindingCacheTTL).Err()
}

func (s *sChannel) invalidateCredentialBinding(ctx context.Context, apiKeyID, channelID uint64) {
	_ = s.app.Redis.Del(ctx, credentialBindingCacheKey(apiKeyID, channelID)).Err()
}

// SelectCredential 为本请求挑选一把上游密钥。modelID 用于读取「模型 × 凭证」组合的健康分
// 与冷却：处于组合冷却中的密钥被排除（冷却到期后可被真实流量探测恢复，不被 0 分永久排除）；
// 组合分数越低被选中的概率越低（低分加权），但不直接归零，仍为恢复探测保留窗口。
// 绑定亲和优先：若 apiKey 已绑定某券且它当前可选（未被排除、未冷却），直接复用，绑定亲和
// 不得绕过冷却。
//
// 会话粘性优先于键级绑定：请求带会话标识时（见 credential_affinity.go），同一段对话
// 始终用同一把密钥，新对话重新随机——键级绑定是「这个 API Key 的所有对话共用一把」，
// 与「新对话随机一把」相反，因此有会话标识时不再走绑定表。
func (s *sChannel) SelectCredential(ctx context.Context, apiKeyID, channelID, modelID uint64, excluded map[uint64]struct{}) (RouteCredential, error) {
	credentials, err := s.availableCredentials(ctx, channelID, nil)
	if err != nil {
		return RouteCredential{}, err
	}
	comboHealth := s.comboHealthByCredential(ctx, channelID, modelID)
	ignoreCooldown := ctx.Value(withoutCredentialComboCooldownKey{}) == true
	available := make([]credentialRow, 0, len(credentials))
	for _, credential := range credentials {
		if comboHealth[credential.Id].cooling && !ignoreCooldown {
			continue
		}
		available = append(available, credential)
	}
	if credential, ok := s.selectCredentialForConversation(ctx, channelID, modelID, available, excluded, comboHealth); ok {
		return credential, nil
	}
	afterExclusion := 0
	for _, credential := range credentials {
		if _, skip := excluded[credential.Id]; !skip {
			afterExclusion++
		}
	}
	usable := available[:0]
	for _, credential := range available {
		if _, skip := excluded[credential.Id]; !skip {
			usable = append(usable, credential)
		}
	}
	available = usable
	if len(available) == 0 {
		return RouteCredential{}, s.credentialUnavailableError(ctx, channelID, afterExclusion, len(excluded))
	}
	var binding entity.ApiKeyChannelCredentials
	if excluded == nil {
		cached, cachedOK := s.readCredentialBindingCache(ctx, apiKeyID, channelID)
		if cachedOK {
			binding = cached
		} else {
			if err = dao.ApiKeyChannelCredentials.Ctx(ctx).Where(do.ApiKeyChannelCredentials{ApiKeyId: apiKeyID, ChannelId: channelID}).Scan(&binding); err != nil && !isMissingCredentialBindingError(err) {
				return RouteCredential{}, gerror.Wrap(err, "load channel credential binding")
			}
			if binding.ChannelCredentialId > 0 {
				s.writeCredentialBindingCache(ctx, apiKeyID, channelID, binding)
			}
		}
		// 绑定亲和：仅当绑定凭证当前仍可选（已被上面的冷却过滤放过）时才复用，
		// 否则退化为加权随机选择，亲和不得绕过冷却。
		if binding.ChannelCredentialId > 0 {
			for _, credential := range available {
				if credential.Id == binding.ChannelCredentialId {
					return RouteCredential{ID: credential.Id, APIKeyCipher: credential.ApiKeyCipher}, nil
				}
			}
		}
	}
	selected := weightedSelect(available, comboHealth)
	if excluded == nil && binding.ChannelCredentialId == 0 {
		selected, err = s.bindFirstCredential(ctx, apiKeyID, channelID, selected, available)
		if err != nil {
			return RouteCredential{}, err
		}
	} else if err = s.replaceCredentialBinding(ctx, apiKeyID, channelID, selected.Id); err != nil {
		return RouteCredential{}, err
	}
	return RouteCredential{ID: selected.Id, APIKeyCipher: selected.ApiKeyCipher}, nil
}

// comboHealth 是单个「模型 × 凭证」组合的瞬时健康状态。
type comboHealth struct {
	score   int
	cooling bool
}

// comboHealthByCredential 读取某 (channel, model) 下各凭证组合的健康分与冷却状态。
// 返回以 channel_credential_id 为键的映射；缺失组合视为满分、未冷却。
func (s *sChannel) comboHealthByCredential(ctx context.Context, channelID, modelID uint64) map[uint64]comboHealth {
	result := make(map[uint64]comboHealth)
	if modelID == 0 {
		return result
	}
	rows := make([]entity.ChannelModelCredentials, 0)
	if err := dao.ChannelModelCredentials.Ctx(ctx).
		Where(do.ChannelModelCredentials{ChannelId: channelID, ChannelModelId: modelID}).
		Scan(&rows); err != nil {
		g.Log().Warningf(ctx, "load combo health for channel %d model %d: %v", channelID, modelID, err)
		return result
	}
	now := gtime.Now()
	for _, row := range rows {
		cooling := row.CooldownUntil != nil && row.CooldownUntil.After(now)
		result[row.ChannelCredentialId] = comboHealth{score: row.HealthScore, cooling: cooling}
	}
	return result
}

// weightedSelect 按组合健康分加权随机选择：分数越高权重越大，0 分仍保留极小被选中概率，
// 以便冷却到期后的真实流量能试探恢复（不被永久排除）。缺失组合按满分处理。
func weightedSelect(available []credentialRow, comboHealth map[uint64]comboHealth) credentialRow {
	if len(available) == 1 {
		return available[0]
	}
	weights := make([]int, len(available))
	total := 0
	for i, credential := range available {
		w := system.ModelHealthMaxScore
		if ch, ok := comboHealth[credential.Id]; ok {
			w = ch.score
		}
		if w < 1 {
			w = 1
		}
		weights[i] = w
		total += w
	}
	if total <= 0 {
		return available[mathrand.IntN(len(available))]
	}
	r := mathrand.IntN(total)
	for i, w := range weights {
		r -= w
		if r < 0 {
			return available[i]
		}
	}
	return available[len(available)-1]
}

func (s *sChannel) CredentialForTest(ctx context.Context, channelID, credentialID uint64) (RouteCredential, error) {
	if credentialID > 0 {
		credential, err := s.credentialByID(ctx, channelID, credentialID)
		if err != nil {
			return RouteCredential{}, err
		}
		return RouteCredential{ID: credential.Id, APIKeyCipher: credential.ApiKeyCipher}, nil
	}
	credentials, err := s.availableCredentials(ctx, channelID, nil)
	if err != nil {
		return RouteCredential{}, err
	}
	if len(credentials) == 0 {
		return RouteCredential{}, gerror.New("channel has no available upstream credential")
	}
	selected := credentials[mathrand.IntN(len(credentials))]
	return RouteCredential{ID: selected.Id, APIKeyCipher: selected.ApiKeyCipher}, nil
}

func (s *sChannel) clearCredentialTransient(ctx context.Context, credentialID uint64) {
	if s.app != nil && s.app.Redis != nil {
		_ = s.app.Redis.Del(
			ctx,
			system.CredentialFailureKey(credentialID),
			system.CredentialCooldownKey(credentialID),
			system.CredentialAuthExpiredKey(credentialID),
		).Err()
	}
	s.invalidateCredentialCache(ctx)
}

// 凭证可用性缓存：channel_credentials 表的可用密钥池在稳定状态下很少变化，
// 而转发热路径每个候选渠道都会调用 availableCredentials 扫描一次数据库。
// 采用"版本号嵌入缓存键"失效策略（与路由缓存一致）：写路径递增
// aiferry:credentials:version，版本号变化后旧键自然失效；TTL 仅作兜底。
// 缓存只存 status=1 的原始凭证行，冷却排除与重试排除（excluded）在每次
// 请求时实时执行，保证禁用恢复与负载均衡行为不变。
const (
	credentialCacheVersionKey = "aiferry:credentials:version"
	credentialCacheTTL        = 5 * time.Minute
)

type credentialCacheEntry struct {
	Credentials []credentialRow `json:"credentials"`
}

func credentialCacheKey(channelID uint64, version int64) string {
	return fmt.Sprintf("aiferry:credentials:%d:%d", channelID, version)
}

func (s *sChannel) credentialCacheVersion(ctx context.Context) int64 {
	version, err := s.app.Redis.Get(ctx, credentialCacheVersionKey).Int64()
	if err != nil {
		return 0
	}
	return version
}

func (s *sChannel) invalidateCredentialCache(ctx context.Context) {
	_ = s.app.Redis.Incr(ctx, credentialCacheVersionKey).Err()
}

func (s *sChannel) readCredentialCache(ctx context.Context, channelID uint64, version int64) ([]credentialRow, bool) {
	encoded, err := s.app.Redis.Get(ctx, credentialCacheKey(channelID, version)).Bytes()
	if err != nil {
		return nil, false
	}
	var entry credentialCacheEntry
	if err := json.Unmarshal(encoded, &entry); err != nil {
		_ = s.app.Redis.Del(ctx, credentialCacheKey(channelID, version)).Err()
		return nil, false
	}
	return entry.Credentials, true
}

func (s *sChannel) writeCredentialCache(ctx context.Context, channelID uint64, version int64, rows []credentialRow) {
	if len(rows) == 0 {
		return
	}
	encoded, err := json.Marshal(credentialCacheEntry{Credentials: rows})
	if err != nil {
		return
	}
	_ = s.app.Redis.Set(ctx, credentialCacheKey(channelID, version), encoded, credentialCacheTTL).Err()
}

func (s *sChannel) availableCredentials(ctx context.Context, channelID uint64, excluded map[uint64]struct{}) ([]credentialRow, error) {
	version := s.credentialCacheVersion(ctx)
	rows, ok := s.readCredentialCache(ctx, channelID, version)
	if !ok {
		rows = make([]credentialRow, 0)
		if err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{ChannelId: channelID, Status: 1}).OrderAsc(dao.ChannelCredentials.Columns().Id).Scan(&rows); err != nil {
			return nil, gerror.Wrap(err, "list available channel credentials")
		}
		s.writeCredentialCache(ctx, channelID, version, rows)
	}
	available := make([]credentialRow, 0, len(rows))
	for _, row := range rows {
		if _, skip := excluded[row.Id]; skip {
			continue
		}
		if cooling, _ := s.app.Redis.Exists(ctx, system.CredentialCooldownKey(row.Id)).Result(); cooling > 0 {
			continue
		}
		available = append(available, row)
	}
	return available, nil
}

func (s *sChannel) credentialByID(ctx context.Context, channelID, credentialID uint64) (credentialRow, error) {
	var row credentialRow
	if err := dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: credentialID, ChannelId: channelID}).Scan(&row); err != nil {
		return row, gerror.Wrap(err, "find channel credential")
	}
	if row.Id == 0 {
		return row, gerror.New("channel credential not found")
	}
	return row, nil
}

func (s *sChannel) bindFirstCredential(ctx context.Context, apiKeyID, channelID uint64, selected credentialRow, available []credentialRow) (credentialRow, error) {
	result, err := dao.ApiKeyChannelCredentials.Ctx(ctx).Data(do.ApiKeyChannelCredentials{
		ApiKeyId: apiKeyID, ChannelId: channelID, ChannelCredentialId: selected.Id,
	}).InsertIgnore()
	if err != nil {
		return credentialRow{}, gerror.Wrap(err, "create channel credential binding")
	}
	if inserted, _ := result.RowsAffected(); inserted > 0 {
		s.writeCredentialBindingCache(ctx, apiKeyID, channelID, entity.ApiKeyChannelCredentials{
			ApiKeyId: apiKeyID, ChannelId: channelID, ChannelCredentialId: selected.Id,
		})
		return selected, nil
	}

	var binding entity.ApiKeyChannelCredentials
	if err = dao.ApiKeyChannelCredentials.Ctx(ctx).Where(do.ApiKeyChannelCredentials{ApiKeyId: apiKeyID, ChannelId: channelID}).Scan(&binding); err != nil {
		return credentialRow{}, gerror.Wrap(err, "load concurrent channel credential binding")
	}
	s.writeCredentialBindingCache(ctx, apiKeyID, channelID, binding)
	for _, credential := range available {
		if credential.Id == binding.ChannelCredentialId {
			return credential, nil
		}
	}
	if err = s.replaceCredentialBinding(ctx, apiKeyID, channelID, selected.Id); err != nil {
		return credentialRow{}, err
	}
	return selected, nil
}

func (s *sChannel) replaceCredentialBinding(ctx context.Context, apiKeyID, channelID, credentialID uint64) error {
	if _, err := dao.ApiKeyChannelCredentials.Ctx(ctx).
		Where(do.ApiKeyChannelCredentials{ApiKeyId: apiKeyID, ChannelId: channelID}).
		Data(do.ApiKeyChannelCredentials{ChannelCredentialId: credentialID}).
		Update(); err != nil {
		return gerror.Wrap(err, "update channel credential binding")
	}
	s.writeCredentialBindingCache(ctx, apiKeyID, channelID, entity.ApiKeyChannelCredentials{
		ApiKeyId: apiKeyID, ChannelId: channelID, ChannelCredentialId: credentialID,
	})
	return nil
}

func (s *sChannel) ensureCredentialMetadata(ctx context.Context, row *credentialRow) error {
	if row.KeyPrefix != "" && row.KeyHash != "" {
		return nil
	}
	plainText, err := s.app.Secrets.Decrypt(row.ApiKeyCipher)
	if err != nil {
		return gerror.Wrap(err, "decrypt channel credential")
	}
	row.KeyPrefix = maskedCredentialPrefix(plainText)
	row.KeyHash = upstreamKeyHash(plainText)
	if _, err = dao.ChannelCredentials.Ctx(ctx).Where(do.ChannelCredentials{Id: row.Id}).Data(do.ChannelCredentials{KeyPrefix: row.KeyPrefix, KeyHash: row.KeyHash}).Update(); err != nil {
		return gerror.Wrap(err, "complete channel credential metadata")
	}
	return nil
}

func (s *sChannel) newCredentialData(value string) (do.ChannelCredentials, error) {
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, codexCredentialPrefix) || isRetiredCredential(trimmed) {
		return do.ChannelCredentials{}, gerror.New("不允许手工导入内部登录凭据，请使用平台登录")
	}
	cipherText, err := s.app.Secrets.Encrypt(strings.TrimSpace(value))
	if err != nil {
		return do.ChannelCredentials{}, err
	}
	return do.ChannelCredentials{
		KeyPrefix: maskedCredentialPrefix(value), KeyHash: upstreamKeyHash(value), ApiKeyCipher: cipherText, Status: 1,
	}, nil
}

// encryptOptionalCredentialKey 处理可选的密钥输入：未传（nil）返回空串表示
// 不改动；传入空白返回空串语义由调用方决定（创建时=不设置，更新时=清除）。
func (s *sChannel) encryptOptionalCredentialKey(value *string) (string, error) {
	if value == nil {
		return "", nil
	}
	plainText := strings.TrimSpace(*value)
	if plainText == "" {
		return "", nil
	}
	return s.app.Secrets.Encrypt(plainText)
}

// credentialAutoDisableCleared 返回「解除自动禁用」的更新字段。
//
// SQLite（open worker 使用内置 schema.sql）把 auto_disabled_status_code 建成
// NOT NULL DEFAULT 0，写 NULL 会触发约束失败；MySQL 允许 NULL，用 NULL 才能
// 让 CredentialView.AutoDisabledStatusCode 保持「无状态码」。两条部署路径都要
// 能正常恢复，因此按驱动类型选值，避免同一段清理逻辑在两个数据库上表现不同。
func credentialAutoDisableCleared() do.ChannelCredentials {
	var statusCode any = gdb.Raw("NULL")
	if dao.ChannelCredentials.DB().GetConfig().Type == "sqlite" {
		statusCode = 0
	}
	return do.ChannelCredentials{
		AutoDisabledAt:         gdb.Raw("NULL"),
		AutoDisabledReason:     gdb.Raw("NULL"),
		AutoDisabledStatusCode: statusCode,
		AutoDisabledSource:     gdb.Raw("NULL"),
	}
}

func credentialView(row credentialRow, config channeltype.CostConfig) CredentialView {
	view := CredentialView{
		Id: row.Id, KeyPrefix: row.KeyPrefix, Remark: row.Remark, HasManagementKey: row.ManagementKeyCipher != "", Status: row.Status, AutoDisabledReason: row.AutoDisabledReason,
		AutoDisabledStatusCode: row.AutoDisabledStatusCode, LastCostUsed: row.LastCostUsed, LastCostRemaining: row.LastCostRemaining,
		LastCostCurrency: row.LastCostCurrency, LastCostAt: row.LastCostAt, CreatedAt: row.CreatedAt,
	}
	if row.AutoDisabledAt != nil {
		view.AutoDisabled = true
		view.AutoDisabledAt = row.AutoDisabledAt
	}
	if channeltype.IsUsageCost(config) && row.LastCostUsed != nil {
		view.LastCostUsage = row.LastCostUsed
		view.LastCostUsageUnit = config.UsageUnit
		if view.LastCostUsageUnit == "" {
			view.LastCostUsageUnit = "kToken"
		}
		view.LastCostUsageType = config.UsageType
		if view.LastCostUsageType == "" {
			view.LastCostUsageType = "用量"
		}
		view.LastCostUsageDimension = config.UsageDimension
	}
	return view
}

func maskedCredentialPrefix(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "无密钥"
	}
	if len(value) <= 8 {
		return "已配置"
	}
	return value[:8] + "..."
}

func upstreamKeyHash(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return hex.EncodeToString(sum[:])
}

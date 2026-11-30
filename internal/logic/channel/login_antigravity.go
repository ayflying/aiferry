package channel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/logic/auth"
	"github.com/yunloli/aiferry/internal/logic/channeltype"
	"github.com/yunloli/aiferry/internal/model/entity"
)

// Antigravity 桥接自管 OAuth 的登录流程。
//
// 与 external_link 的区别：授权发生在 Google 页面上，回调落在管理员本机
// （官方客户端注册的固定回环地址 http://localhost:51121/oauth-callback），
// 桥接容器收不到这个回调，所以没有「服务端轮询换票」这一步——必须由管理员
// 把浏览器地址栏里的回调地址粘回平台，再转交桥接完成换票。
//
// 账号隔离原则：
//   - credentialID == 0（添加密钥 → 平台登录）：每次都生成全新的桥接令牌，先持
//     AGY_BRIDGE_PROVISION_SECRET 向桥接 POST /v1/accounts 独立鉴权建号，
//     待 Google 网页授权成功后再在 AiFerry 写入新凭据，绝不覆盖已有账号；
//   - credentialID != 0（行操作 → 重新登录）：只取该行自身的桥接令牌发起登录，
//     授权后只刷新桥接卷里对应账号的 Google 登录态，不新增凭据。

const agyLoginTTL = 10 * time.Minute

type agyLoginState struct {
	ChannelID      uint64              `json:"channelId"`
	UserID         uint64              `json:"userId"`
	TargetID       uint64              `json:"targetId,omitempty"`
	BridgeToken    string              `json:"bridgeToken,omitempty"`
	BridgeState    string              `json:"bridgeState"`
	ExpiresAt      int64               `json:"expiresAt"`
	TokenPersisted bool                `json:"tokenPersisted,omitempty"`
	CompletedEmail string              `json:"completedEmail,omitempty"`
	Result         *ChannelLoginResult `json:"result,omitempty"`
}

func antigravityBridgeEndpoint(baseURL, path string) (string, error) {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return "", gerror.New("渠道根地址不能为空")
	}
	return strings.TrimSuffix(trimmed, "/") + path, nil
}

func randomBridgeToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *sChannel) saveAgyLogin(ctx context.Context, state string, session agyLoginState) error {
	body, err := json.Marshal(session)
	if err != nil {
		return gerror.Wrap(err, "编码授权会话失败")
	}
	cipher, err := s.app.Secrets.Encrypt(string(body))
	if err != nil {
		return err
	}
	ttl := time.Until(time.Unix(session.ExpiresAt, 0))
	if ttl <= 0 {
		return gerror.New("Antigravity 登录授权已过期，请重新发起")
	}
	return s.app.Redis.Set(ctx, "aiferry:agy-login:"+state, cipher, ttl).Err()
}

func (s *sChannel) loadAgyLogin(ctx context.Context, state string) (agyLoginState, error) {
	cipher, err := s.app.Redis.Get(ctx, "aiferry:agy-login:"+state).Result()
	if err != nil {
		return agyLoginState{}, gerror.New("Antigravity 登录会话不存在或已过期，请重新发起")
	}
	plain, err := s.app.Secrets.Decrypt(cipher)
	if err != nil {
		return agyLoginState{}, gerror.New("读取 Antigravity 登录会话失败")
	}
	var session agyLoginState
	if json.Unmarshal([]byte(plain), &session) != nil {
		return agyLoginState{}, gerror.New("读取 Antigravity 登录会话失败")
	}
	return session, nil
}

func (s *sChannel) callAntigravityBridge(ctx context.Context, channel entity.Channels, path string, body []byte, bearer string) ([]byte, error) {
	endpoint, err := antigravityBridgeEndpoint(channel.BaseUrl, path)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, gerror.Wrap(err, "构造桥接请求失败")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+bearer)
	client, err := s.HTTPClientForChannel(ctx, channel)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, gerror.Wrap(err, "请求桥接接口失败")
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, gerror.Wrap(err, "读取桥接响应失败")
	}
	if response.StatusCode != http.StatusOK {
		return nil, gerror.Newf("桥接请求失败：%s", bridgeLoginMessage(payload))
	}
	return payload, nil
}

// bridgeLoginMessage 从桥接的错误响应里取可读信息；取不到时退回截断后的正文。
func bridgeLoginMessage(body []byte) string {
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil {
		if message := strings.TrimSpace(payload.Error.Message); message != "" {
			return message
		}
	}
	message := strings.TrimSpace(string(body))
	if message == "" {
		return "桥接返回了空响应"
	}
	if len(message) > 200 {
		message = message[:200]
	}
	return message
}

func (s *sChannel) resolveAntigravityLoginToken(ctx context.Context, channel entity.Channels, credentialID uint64) (string, error) {
	if credentialID != 0 {
		row, err := s.credentialByID(ctx, channel.Id, credentialID)
		if err != nil {
			return "", gerror.New("指定的凭据不存在，请刷新后重试")
		}
		plain, err := s.app.Secrets.Decrypt(row.ApiKeyCipher)
		if err != nil {
			return "", gerror.New("读取桥接令牌失败")
		}
		token := strings.TrimSpace(plain)
		if token == "" {
			return "", gerror.New("该凭据的桥接令牌为空，无法重新登录")
		}
		return token, nil
	}
	secret := strings.TrimSpace(s.app.Config.AgyBridgeProvisionSecret)
	if len(secret) < 32 {
		return "", gerror.New("未配置有效的 Antigravity 桥接签发密钥（AGY_BRIDGE_PROVISION_SECRET），请先在部署环境配置")
	}
	token, err := randomBridgeToken()
	if err != nil {
		return "", gerror.Wrap(err, "生成桥接令牌失败")
	}
	body, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		return "", gerror.Wrap(err, "编码签发请求失败")
	}
	if _, err = s.callAntigravityBridge(ctx, channel, "/accounts", body, secret); err != nil {
		return "", err
	}
	return token, nil
}

// startAntigravityBridgeLogin 让桥接生成一次授权，返回管理员要在浏览器打开的地址。
func (s *sChannel) startAntigravityBridgeLogin(ctx context.Context, channel entity.Channels, credentialID uint64) (ChannelLoginSession, error) {
	if s.app.Redis == nil {
		return ChannelLoginSession{}, gerror.New("登录授权需要可用的会话缓存")
	}
	current, ok := auth.CurrentUser(ctx)
	if !ok {
		return ChannelLoginSession{}, gerror.New("未登录")
	}
	bridgeToken, err := s.resolveAntigravityLoginToken(ctx, channel, credentialID)
	if err != nil {
		return ChannelLoginSession{}, err
	}
	body, err := s.callAntigravityBridge(ctx, channel, "/login/start", []byte("{}"), bridgeToken)
	if err != nil {
		return ChannelLoginSession{}, err
	}
	var payload struct {
		State     string `json:"state"`
		AuthURL   string `json:"authUrl"`
		ExpiresIn int    `json:"expiresIn"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ChannelLoginSession{}, gerror.New("桥接登录接口返回了无效 JSON")
	}
	if strings.TrimSpace(payload.State) == "" || strings.TrimSpace(payload.AuthURL) == "" {
		return ChannelLoginSession{}, gerror.New("桥接未返回登录状态或授权地址")
	}
	localState, err := randomBridgeToken()
	if err != nil {
		return ChannelLoginSession{}, gerror.Wrap(err, "生成授权会话失败")
	}
	session := agyLoginState{
		ChannelID:   channel.Id,
		UserID:      current.Id,
		TargetID:    credentialID,
		BridgeToken: bridgeToken,
		BridgeState: strings.TrimSpace(payload.State),
		ExpiresAt:   time.Now().Add(agyLoginTTL).Unix(),
	}
	if err = s.saveAgyLogin(ctx, localState, session); err != nil {
		return ChannelLoginSession{}, err
	}
	return ChannelLoginSession{State: localState, AuthURL: payload.AuthURL, ExpiresInSeconds: payload.ExpiresIn}, nil
}

func antigravityCredentialRemark(email string) string {
	if trimmed := strings.TrimSpace(email); trimmed != "" {
		return trimmed
	}
	return "网页授权自动创建"
}

// completeAntigravityBridgeLogin 把管理员粘回来的回调地址转交桥接完成换票。
func (s *sChannel) completeAntigravityBridgeLogin(ctx context.Context, channel entity.Channels, credentialID uint64, state, callbackURL string) (ChannelLoginResult, error) {
	if s.app.Redis == nil {
		return ChannelLoginResult{}, gerror.New("登录会话缓存不可用")
	}
	current, ok := auth.CurrentUser(ctx)
	if !ok {
		return ChannelLoginResult{}, gerror.New("未登录")
	}
	state = strings.TrimSpace(state)
	callbackURL = strings.TrimSpace(callbackURL)
	if state == "" {
		return ChannelLoginResult{}, gerror.New("登录状态不能为空")
	}
	session, err := s.loadAgyLogin(ctx, state)
	if err != nil {
		return ChannelLoginResult{}, err
	}
	if session.ChannelID != channel.Id || session.UserID != current.Id || session.TargetID != credentialID || session.ExpiresAt <= time.Now().Unix() {
		return ChannelLoginResult{}, gerror.New("Antigravity 登录会话无效或已过期，请重新发起")
	}
	if session.Result != nil {
		return *session.Result, nil
	}
	gate := fmt.Sprintf("aiferry:agy-login-lock:%s", state)
	acquired, err := s.app.Redis.SetNX(ctx, gate, "1", agyLoginTTL).Result()
	if err != nil {
		return ChannelLoginResult{}, gerror.New("锁定 Antigravity 登录会话失败")
	}
	if !acquired {
		return ChannelLoginResult{}, gerror.New("登录正在处理中，请稍候再试")
	}
	defer func() { _ = s.app.Redis.Del(ctx, gate).Err() }()

	session, err = s.loadAgyLogin(ctx, state)
	if err != nil {
		return ChannelLoginResult{}, err
	}
	if session.Result != nil {
		return *session.Result, nil
	}
	if !session.TokenPersisted {
		if session.TargetID != 0 {
			if _, err := s.credentialByID(ctx, channel.Id, session.TargetID); err != nil {
				return ChannelLoginResult{}, gerror.New("原凭据已不存在，请刷新后重试")
			}
		}
		requestBody, err := json.Marshal(map[string]string{"state": session.BridgeState, "input": callbackURL})
		if err != nil {
			return ChannelLoginResult{}, gerror.Wrap(err, "编码登录请求失败")
		}
		body, err := s.callAntigravityBridge(ctx, channel, "/login/complete", requestBody, session.BridgeToken)
		if err != nil {
			return ChannelLoginResult{}, err
		}
		var payload struct {
			Email     string `json:"email"`
			ExpiresAt string `json:"expiresAt"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return ChannelLoginResult{}, gerror.New("桥接登录接口返回了无效 JSON")
		}
		session.TokenPersisted = true
		session.CompletedEmail = strings.TrimSpace(payload.Email)
		if err = s.saveAgyLogin(ctx, state, session); err != nil {
			return ChannelLoginResult{}, gerror.New("Google 授权已完成，但登录会话缓存失败，请重试提交")
		}
	}

	credID := session.TargetID
	if session.TargetID == 0 {
		credID, err = s.CreateCredential(ctx, channel.Id, adminapi.ChannelCredentialInput{
			APIKey: session.BridgeToken,
			Remark: antigravityCredentialRemark(session.CompletedEmail),
		})
		if err != nil {
			return ChannelLoginResult{}, gerror.Wrap(err, "写入新账号凭据失败")
		}
	} else {
		if _, err := s.credentialByID(ctx, channel.Id, session.TargetID); err != nil {
			return ChannelLoginResult{}, gerror.New("原凭据已不存在，请刷新后重新添加")
		}
	}
	s.invalidateLoginCredentials(ctx)
	result := ChannelLoginResult{Status: "completed", CredentialID: credID, UID: session.CompletedEmail}
	session.Result = &result
	session.BridgeToken = ""
	if err = s.saveAgyLogin(ctx, state, session); err != nil {
		return ChannelLoginResult{}, gerror.New("凭据已保存，但登录结果缓存失败；请刷新凭据列表")
	}
	return result, nil
}

// CompleteChannelLogin 提交授权回调地址，完成一次桥接自管的登录。
// 只有声明了 antigravity_bridge 适配器的渠道类型可以调用。
func (s *sChannel) CompleteChannelLogin(ctx context.Context, channelID uint64, input adminapi.ChannelLoginCompleteInput) (ChannelLoginResult, error) {
	channel, config, err := s.loginContext(ctx, channelID)
	if err != nil {
		return ChannelLoginResult{}, err
	}
	if config.Login.Adapter != channeltype.AdapterLoginAntigravityBridge {
		return ChannelLoginResult{}, gerror.New("该渠道类型不支持提交授权回调地址")
	}
	var credentialID uint64
	if input.CredentialID != nil {
		credentialID = *input.CredentialID
		if credentialID == 0 {
			return ChannelLoginResult{}, gerror.New("重新登录需要有效的凭据 ID")
		}
	}
	return s.completeAntigravityBridgeLogin(ctx, channel, credentialID, input.State, input.CallbackURL)
}

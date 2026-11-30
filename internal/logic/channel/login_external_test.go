package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/sqlite/v2"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	adminapi "github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/config"
	"github.com/yunloli/aiferry/internal/logic/app"
	"github.com/yunloli/aiferry/internal/logic/auth"
	"github.com/yunloli/aiferry/internal/logic/cache"
	"github.com/yunloli/aiferry/internal/logic/channeltype"
	"github.com/yunloli/aiferry/internal/logic/secret"
)

type externalLoginRoundTrip func(*http.Request) (*http.Response, error)

func (f externalLoginRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

// externalLoginAuthenticator 只暴露测试需要的认证中间件入口。auth.New 返回的是
// 包内私有类型，测试无法直接声明，用最小接口接住即可。
type externalLoginAuthenticator interface {
	RequireUser(r *ghttp.Request)
}

// 外链登录重新登录的真实持久化链路：WorkBuddy 这类渠道的推理密钥就是登录换来的
// 明文 accessToken，过期后必须能在原凭据上刷新令牌，而不是删掉再加一条。
func TestExternalLoginReloginRefreshesCredential(t *testing.T) {
	ctx := context.Background()
	database := externalLoginTestDB(t)
	store, err := cache.NewSQLite(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	secrets := secret.New()
	oldCipher, err := secrets.Encrypt("token-old")
	if err != nil {
		t.Fatal(err)
	}
	manualCipher, err := secrets.Encrypt("token-manual")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"INSERT INTO channel_credentials(id,channel_id,key_prefix,key_hash,api_key_cipher,status,auto_disabled_at,auto_disabled_reason,auto_disabled_status_code,auto_disabled_source) " +
			"VALUES(101,10,'token-ol...','" + upstreamKeyHash("token-old") + "','" + oldCipher + "',0,'2026-01-01 00:00:00','上游返回 401',401,'relay_request')",
		"INSERT INTO channel_credentials(id,channel_id,key_prefix,key_hash,api_key_cipher,status) " +
			"VALUES(102,10,'token-ma...','" + upstreamKeyHash("token-manual") + "','" + manualCipher + "',0)",
	} {
		if _, err := database.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}

	var stateSeq atomic.Int32
	var tokenPolls sync.Map
	var tokenCalls atomic.Int32
	client := &http.Client{Transport: externalLoginRoundTrip(func(request *http.Request) (*http.Response, error) {
		body := ""
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/v2/plugin/auth/state":
			seq := stateSeq.Add(1)
			body = fmt.Sprintf(`{"code":0,"data":{"state":"state-%d","authUrl":"https://www.workbuddy.cn/plugin/login"}}`, seq)
		case request.Method == http.MethodGet && request.URL.Path == "/v2/plugin/auth/token":
			state := request.URL.Query().Get("state")
			value, _ := tokenPolls.LoadOrStore(state, new(atomic.Int32))
			if value.(*atomic.Int32).Add(1) == 1 {
				body = `{"code":11217,"msg":"pending"}`
			} else {
				tokenCalls.Add(1)
				body = fmt.Sprintf(`{"code":0,"data":{"accessToken":"token-new-%s"}}`, strings.TrimPrefix(state, "state-"))
			}
		case request.Method == http.MethodGet && request.URL.Path == "/v2/plugin/login/account":
			body = `{"code":0,"data":{"uid":"uid-workbuddy"}}`
		default:
			t.Errorf("unexpected login request: %s %s", request.Method, request.URL)
			body = `{"code":1,"msg":"unexpected"}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})}
	application := &app.Service{Redis: store, Secrets: secrets, HTTP: client}
	registry, err := config.LoadBuiltins(filepath.Join("..", "..", "..", "manifest", "builtins.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &sChannel{app: application, types: channeltype.New(registry, nil)}
	authentication := auth.New(application, nil)
	for session, user := range map[string]int{"wb-owner": 1, "wb-other": 2} {
		if err = store.Set(ctx, "aiferry:admin-session:"+session, fmt.Sprintf(`{"id":%d}`, user), time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
	}
	call, closeServer := externalLoginTestServer(t, svc, authentication)
	defer closeServer()

	// 越权：别的用户不能对不属于自己的渠道发起重新登录。
	if got := call(20, "start", "101", "wb-owner", nil); got < 400 {
		t.Fatal("relogin started on a channel owned by another user")
	}
	// 越权：凭据必须属于该渠道。
	if got := call(10, "start", "201", "wb-owner", nil); got < 400 {
		t.Fatal("relogin accepted a credential from another channel")
	}

	var start ChannelLoginSession
	if got := call(10, "start", "101", "wb-owner", &start); got != 200 || start.State != "state-1" {
		t.Fatalf("start: %d %+v", got, start)
	}
	var pending ChannelLoginResult
	if got := call(10, "poll", start.State, "wb-owner", &pending); got != 200 || pending.Status != "pending" {
		t.Fatalf("pending: %d %+v", got, pending)
	}
	var completed ChannelLoginResult
	if got := call(10, "poll", start.State, "wb-owner", &completed); got != 200 || completed.Status != "completed" || completed.CredentialID != 101 || completed.UID != "uid-workbuddy" {
		t.Fatalf("complete: %d %+v", got, completed)
	}
	assertCredential := func(id uint64, wantToken string) {
		t.Helper()
		row, err := externalLoginCredentialRow(ctx, database, id)
		if err != nil {
			t.Fatal(err)
		}
		if row.KeyHash != upstreamKeyHash(wantToken) || row.KeyPrefix != maskedCredentialPrefix(wantToken) {
			t.Fatalf("credential %d identity not refreshed: %+v", id, row)
		}
		plain, err := secrets.Decrypt(row.ApiKeyCipher)
		if err != nil || plain != wantToken {
			t.Fatalf("credential %d token = %q, %v", id, plain, err)
		}
	}
	assertCredential(101, "token-new-1")
	restored, err := externalLoginCredentialRow(ctx, database, 101)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Status != 1 || restored.disabled() {
		t.Fatalf("auto-disabled credential was not recovered: %+v", restored)
	}
	// 幂等：重复轮询回放完成结果，不再请求平台、不再更新凭据。
	before := tokenCalls.Load()
	var repeated ChannelLoginResult
	if got := call(10, "poll", start.State, "wb-owner", &repeated); got != 200 || repeated.CredentialID != 101 || tokenCalls.Load() != before {
		t.Fatalf("completion not idempotent: %d %+v calls=%d", got, repeated, tokenCalls.Load())
	}

	// 手动禁用的凭据只换令牌，状态保持禁用，尊重管理员意图。
	var manualStart ChannelLoginSession
	if got := call(10, "start", "102", "wb-owner", &manualStart); got != 200 {
		t.Fatalf("manual start: %d", got)
	}
	if got := call(10, "poll", manualStart.State, "wb-owner", nil); got != 200 {
		t.Fatalf("manual pending: %d", got)
	}
	if got := call(10, "poll", manualStart.State, "wb-owner", nil); got != 200 {
		t.Fatalf("manual complete: %d", got)
	}
	assertCredential(102, "token-new-2")
	manual, err := externalLoginCredentialRow(ctx, database, 102)
	if err != nil || manual.Status != 0 || manual.disabled() {
		t.Fatalf("manually disabled credential changed state: %+v %v", manual, err)
	}

	// 别人的管理员连这个渠道都读不到，登录 state 自然也不能被消费。
	if got := call(10, "poll", manualStart.State, "wb-other", nil); got < 400 {
		t.Fatal("relogin state accepted for a user who does not own the channel")
	}

	// 列表视图：外链登录类型必须暴露「可重新登录」入口。
	var views []CredentialView
	if got := call(10, "list", "", "wb-owner", &views); got != 200 {
		t.Fatalf("list: %d", got)
	}
	for _, view := range views {
		if !view.CanRelogin {
			t.Fatalf("credential %d must offer relogin, got %+v", view.Id, view)
		}
	}
}

// 并发冲突：新登录得到的账号已经作为同渠道另一条凭据存在时，应给出明确提示，
// 而不是让唯一约束把更新打回。
func TestExternalLoginReloginRejectsDuplicateAccount(t *testing.T) {
	ctx := context.Background()
	database := externalLoginTestDB(t)
	store, err := cache.NewSQLite(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	secrets := secret.New()
	existing, err := secrets.Encrypt("token-shared")
	if err != nil {
		t.Fatal(err)
	}
	other, err := secrets.Encrypt("token-other")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		// SQLite 测试 schema 没有 MySQL 迁移里的唯一约束，这里手工补上，
		// 让「同账号已存在另一条凭据」的冲突路径与生产一致。
		"CREATE UNIQUE INDEX uk_channel_credentials_hash ON channel_credentials(channel_id, key_hash)",
		"INSERT INTO channel_credentials(id,channel_id,key_prefix,key_hash,api_key_cipher,status) VALUES(101,10,'token-sh...','" + upstreamKeyHash("token-shared") + "','" + existing + "',1)",
		"INSERT INTO channel_credentials(id,channel_id,key_prefix,key_hash,api_key_cipher,status) VALUES(102,10,'token-ot...','" + upstreamKeyHash("token-other") + "','" + other + "',1)",
	} {
		if _, err = database.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	client := &http.Client{Transport: externalLoginRoundTrip(func(request *http.Request) (*http.Response, error) {
		body := ""
		switch request.URL.Path {
		case "/v2/plugin/auth/state":
			body = `{"code":0,"data":{"state":"dup-state","authUrl":"https://www.workbuddy.cn/plugin/login"}}`
		case "/v2/plugin/auth/token":
			body = `{"code":0,"data":{"accessToken":"token-shared"}}`
		default:
			body = `{"code":0,"data":{"uid":"uid-workbuddy"}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})}
	application := &app.Service{Redis: store, Secrets: secrets, HTTP: client}
	registry, err := config.LoadBuiltins(filepath.Join("..", "..", "..", "manifest", "builtins.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &sChannel{app: application, types: channeltype.New(registry, nil)}
	authentication := auth.New(application, nil)
	if err = store.Set(ctx, "aiferry:admin-session:dup-owner", `{"id":1}`, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	call, closeServer := externalLoginTestServer(t, svc, authentication)
	defer closeServer()
	var start ChannelLoginSession
	if got := call(10, "start", "102", "dup-owner", &start); got != 200 {
		t.Fatalf("start: %d", got)
	}
	var result ChannelLoginResult
	if got := call(10, "poll", start.State, "dup-owner", &result); got < 400 {
		t.Fatalf("duplicate account relogin unexpectedly completed: %d %+v", got, result)
	}
	// 冲突不能改动原凭据：两条凭据的令牌都必须保持原样。
	for id, want := range map[uint64]string{101: "token-shared", 102: "token-other"} {
		record, err := externalLoginCredentialRow(ctx, database, id)
		if err != nil {
			t.Fatal(err)
		}
		if record.KeyHash != upstreamKeyHash(want) {
			t.Fatalf("credential %d changed after duplicate conflict", id)
		}
	}
}

type externalLoginCredentialRecord struct {
	KeyHash        string
	KeyPrefix      string
	ApiKeyCipher   string
	Status         int
	AutoDisabledAt string
}

func (r externalLoginCredentialRecord) disabled() bool { return r.AutoDisabledAt != "" }

func externalLoginCredentialRow(ctx context.Context, database gdb.DB, id uint64) (externalLoginCredentialRecord, error) {
	record := externalLoginCredentialRecord{}
	rows, err := database.GetAll(ctx, "SELECT key_hash, key_prefix, api_key_cipher, status, auto_disabled_at FROM channel_credentials WHERE id=?", id)
	if err != nil || len(rows) == 0 {
		return record, err
	}
	row := rows[0]
	record.KeyHash = row["key_hash"].String()
	record.KeyPrefix = row["key_prefix"].String()
	record.ApiKeyCipher = row["api_key_cipher"].String()
	record.Status = row["status"].Int()
	record.AutoDisabledAt = row["auto_disabled_at"].String()
	return record, nil
}

func externalLoginTestDB(t *testing.T) gdb.DB {
	t.Helper()
	path := filepath.ToSlash(filepath.Join(t.TempDir(), "external-login.db"))
	if err := gdb.SetConfigGroup("default", gdb.ConfigGroup{{Type: "sqlite", Link: "sqlite::@file(" + path + ")"}}); err != nil {
		t.Fatal(err)
	}
	database := g.DB("default")
	t.Cleanup(func() { _ = database.Close(context.Background()) })
	schema, err := os.ReadFile(filepath.Join("..", "app", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(schema), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = database.Exec(context.Background(), statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, statement := range []string{
		"INSERT INTO users(id,name,role,status) VALUES(1,'owner','user',1),(2,'other','user',1)",
		"INSERT INTO channels(id,name,type,base_url,created_by_user_id) VALUES(10,'own','workbuddy','https://www.workbuddy.cn/v2',1),(20,'foreign','workbuddy','https://www.workbuddy.cn/v2',2)",
	} {
		if _, err = database.Exec(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	return database
}

// 真实 HTTP + 认证中间件：auth.CurrentUser 只能由 RequireUser 注入，不能绕过。
func externalLoginTestServer(t *testing.T, svc *sChannel, authentication externalLoginAuthenticator) (func(channel int, action, state, session string, out any) int, func()) {
	t.Helper()
	server := ghttp.GetServer(t.Name())
	server.SetPort(0)
	server.SetDumpRouterMap(false)
	server.SetAccessLogEnabled(false)
	server.Group("/", func(group *ghttp.RouterGroup) {
		group.Middleware(authentication.RequireUser)
		group.POST("/{channelId}/{action}", func(r *ghttp.Request) {
			id := r.GetRouter("channelId").Uint64()
			var value any
			var callErr error
			switch r.GetRouter("action").String() {
			case "start":
				var input adminapi.ChannelLoginStartInput
				if target := r.Get("state").Uint64(); target != 0 {
					input.CredentialID = &target
				}
				value, callErr = svc.StartChannelLogin(r.Context(), id, input)
			case "list":
				value, callErr = svc.ListCredentials(r.Context(), id)
			default:
				value, callErr = svc.PollChannelLogin(r.Context(), id, adminapi.ChannelLoginPollInput{State: r.Get("state").String()})
			}
			if callErr != nil {
				t.Logf("fixture login %s channel=%d: %v", r.GetRouter("action").String(), id, callErr)
				r.Response.WriteStatus(400)
				return
			}
			r.Response.WriteJson(value)
		})
	})
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	call := func(channel int, action, state, session string, out any) int {
		t.Helper()
		query := url.Values{"state": {state}}
		request, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/%d/%s?%s", server.GetListenedPort(), channel, action, query.Encode()), nil)
		if err != nil {
			t.Fatal(err)
		}
		if session != "" {
			request.AddCookie(&http.Cookie{Name: auth.SessionCookieName(), Value: session})
		}
		response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode == 200 && out != nil {
			if err = json.NewDecoder(response.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return response.StatusCode
	}
	return call, func() { _ = server.Shutdown() }
}

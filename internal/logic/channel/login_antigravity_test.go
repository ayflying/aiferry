package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// TestAntigravityMultiAccountAndRelogin 验证：
// 1. 添加第 1、第 2 个账号都只点「平台登录」，建号前必须经独立签发密钥校验；
// 2. 授权未完成前不会落库半成品凭据，添加第 2 个账号会建新记录而非覆盖第 1 个；
// 3. 列表中两个凭据均返回 canRelogin=true；
// 4. 即使某凭据已被停用，针对该凭据「重新登录」仍只更新它的桥接登录态，不新建行。
func TestAntigravityMultiAccountAndRelogin(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.ToSlash(filepath.Join(t.TempDir(), "agy-login.db"))
	if err := gdb.SetConfigGroup("default", gdb.ConfigGroup{{Type: "sqlite", Link: "sqlite::@file(" + dbPath + ")"}}); err != nil {
		t.Fatal(err)
	}
	db := g.DB("default")
	t.Cleanup(func() { _ = db.Close(ctx) })
	schema, err := os.ReadFile(filepath.Join("..", "app", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(schema), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = db.Exec(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, statement := range []string{
		"INSERT INTO users(id,name,role,status) VALUES(1,'owner','user',1),(2,'other','user',1)",
		"INSERT INTO channels(id,name,type,base_url,created_by_user_id) VALUES(10,'agy','gemini_antigravity','http://agy-bridge.test/v1',1)",
	} {
		if _, err = db.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	store, err := cache.NewSQLite(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	secrets := secret.New()
	registry, err := config.LoadBuiltins(filepath.Join("..", "..", "..", "manifest", "builtins.json"))
	if err != nil {
		t.Fatal(err)
	}

	const provisionSecret = "agy-provision-secret-at-least-32-bytes-123456"
	var mu sync.Mutex
	provisioned := make(map[string]bool)
	loginTokens := make(map[string]string) // bridgeState -> bridgeToken
	var provisionCalls, startCalls, completeCalls int
	completeEmail := "first@example.com"

	client := &http.Client{Transport: codexRoundTrip(func(r *http.Request) (*http.Response, error) {
		bodyBytes, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v1/accounts":
			provisionCalls++
			if r.Header.Get("Authorization") != "Bearer "+provisionSecret {
				return jsonResp(401, `{"error":{"message":"invalid provision secret"}}`, r), nil
			}
			var req struct{ Token string }
			_ = json.Unmarshal(bodyBytes, &req)
			provisioned[req.Token] = true
			return jsonResp(200, `{"account":"auto-1"}`, r), nil
		case "/v1/login/start":
			startCalls++
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !provisioned[tok] {
				return jsonResp(401, `{"error":{"message":"invalid bridge token"}}`, r), nil
			}
			st := fmt.Sprintf("bridge-state-%d", startCalls)
			loginTokens[st] = tok
			return jsonResp(200, fmt.Sprintf(`{"state":%q,"authUrl":"https://accounts.google.com/o/oauth2/v2/auth?state=%s","expiresIn":600}`, st, st), r), nil
		case "/v1/login/complete":
			completeCalls++
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			var req struct{ State, Input string }
			_ = json.Unmarshal(bodyBytes, &req)
			if loginTokens[req.State] != tok {
				return jsonResp(400, `{"error":{"message":"state belongs to another account"}}`, r), nil
			}
			if req.Input == "bad" {
				return jsonResp(400, `{"error":{"message":"missing code"}}`, r), nil
			}
			return jsonResp(200, fmt.Sprintf(`{"account":"auto-1","email":%q,"expiresAt":"2026-12-01T00:00:00Z"}`, completeEmail), r), nil
		default:
			return jsonResp(404, `{}`, r), nil
		}
	})}

	application := &app.Service{
		Config:  config.App{AgyBridgeProvisionSecret: provisionSecret},
		Redis:   store,
		Secrets: secrets,
		HTTP:    client,
	}
	svc := &sChannel{app: application, types: channeltype.New(registry, nil)}
	authentication := auth.New(application, nil)
	for session, user := range map[string]int{"agy-owner": 1, "agy-other": 2} {
		if err = store.Set(ctx, "aiferry:admin-session:"+session, fmt.Sprintf(`{"id":%d}`, user), time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
	}

	server := ghttp.GetServer(t.Name())
	server.SetPort(0)
	server.SetDumpRouterMap(false)
	server.SetAccessLogEnabled(false)
	server.Group("/", func(group *ghttp.RouterGroup) {
		group.Middleware(authentication.RequireUser)
		group.GET("/{channelId}/credentials", func(r *ghttp.Request) {
			views, listErr := svc.ListCredentials(r.Context(), r.GetRouter("channelId").Uint64())
			if listErr != nil {
				r.Response.WriteStatus(400)
				return
			}
			r.Response.WriteJson(views)
		})
		group.POST("/{channelId}/start", func(r *ghttp.Request) {
			var input adminapi.ChannelLoginStartInput
			_ = r.Parse(&input)
			session, callErr := svc.StartChannelLogin(r.Context(), r.GetRouter("channelId").Uint64(), input)
			if callErr != nil {
				r.Response.WriteStatus(400)
				return
			}
			r.Response.WriteJson(session)
		})
		group.POST("/{channelId}/complete", func(r *ghttp.Request) {
			var input adminapi.ChannelLoginCompleteInput
			_ = r.Parse(&input)
			result, callErr := svc.CompleteChannelLogin(r.Context(), r.GetRouter("channelId").Uint64(), input)
			if callErr != nil {
				r.Response.WriteStatus(400)
				return
			}
			r.Response.WriteJson(result)
		})
	})
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown() })

	call := func(method, path string, payload any, session string, out any) int {
		t.Helper()
		var body io.Reader
		if payload != nil {
			raw, _ := json.Marshal(payload)
			body = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", server.GetListenedPort(), path), body)
		if err != nil {
			t.Fatal(err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if session != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName(), Value: session})
		}
		resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == 200 && out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode
	}

	// 缺少签发密钥时拒绝发起新账号登录
	application.Config.AgyBridgeProvisionSecret = ""
	if status := call("POST", "/10/start", map[string]any{}, "agy-owner", nil); status < 400 {
		t.Fatal("expected error when provision secret is empty")
	}
	application.Config.AgyBridgeProvisionSecret = provisionSecret

	// 第 1 个账号：发起登录此时不应写库；错误回调失败后仍可修正重试并写入第 1 条凭据
	var s1 ChannelLoginSession
	if status := call("POST", "/10/start", map[string]any{}, "agy-owner", &s1); status != 200 || s1.State == "" {
		t.Fatalf("start 1 status=%d session=%+v", status, s1)
	}
	var views []CredentialView
	if status := call("GET", "/10/credentials", nil, "agy-owner", &views); status != 200 || len(views) != 0 {
		t.Fatalf("start must not persist credential before oauth completes, status=%d got=%d", status, len(views))
	}
	if status := call("POST", "/10/complete", map[string]any{"state": s1.State, "callbackUrl": "http://localhost:51121/oauth-callback?code=x"}, "agy-other", nil); status < 400 {
		t.Fatal("other user must not complete session")
	}
	if status := call("POST", "/10/complete", map[string]any{"state": s1.State, "callbackUrl": "bad"}, "agy-owner", nil); status < 400 {
		t.Fatal("expected bad callback to fail")
	}
	var res1 ChannelLoginResult
	if status := call("POST", "/10/complete", map[string]any{"state": s1.State, "callbackUrl": "http://localhost:51121/oauth-callback?code=ok1"}, "agy-owner", &res1); status != 200 || res1.Status != "completed" || res1.CredentialID == 0 || res1.UID != "first@example.com" {
		t.Fatalf("complete 1 status=%d res=%+v", status, res1)
	}
	// 重复提交幂等，不再调用桥接
	var res1Dup ChannelLoginResult
	if status := call("POST", "/10/complete", map[string]any{"state": s1.State, "callbackUrl": "http://localhost:51121/oauth-callback?code=ok1"}, "agy-owner", &res1Dup); status != 200 || res1Dup != res1 || completeCalls != 2 {
		t.Fatalf("idempotent complete status=%d res=%+v calls=%d", status, res1Dup, completeCalls)
	}

	// 第 2 个账号：同一渠道再点「平台登录」必须建新记录，绝不复用或覆盖第 1 个账号
	completeEmail = "second@example.com"
	var s2 ChannelLoginSession
	if status := call("POST", "/10/start", map[string]any{}, "agy-owner", &s2); status != 200 || s2.State == "" {
		t.Fatalf("start 2 status=%d", status)
	}
	var res2 ChannelLoginResult
	if status := call("POST", "/10/complete", map[string]any{"state": s2.State, "callbackUrl": "http://localhost:51121/oauth-callback?code=ok2"}, "agy-owner", &res2); status != 200 || res2.CredentialID == 0 || res2.CredentialID == res1.CredentialID || res2.UID != "second@example.com" {
		t.Fatalf("complete 2 status=%d res2=%+v res1=%+v", status, res2, res1)
	}
	if status := call("GET", "/10/credentials", nil, "agy-owner", &views); status != 200 || len(views) != 2 {
		t.Fatalf("want 2 credentials, status=%d got=%d", status, len(views))
	}
	if !views[0].CanRelogin || !views[1].CanRelogin || views[0].Remark != "first@example.com" || views[1].Remark != "second@example.com" {
		t.Fatalf("unexpected views: %+v", views)
	}

	// 停用第 1 个账号后点「重新登录」：必须仍允许重登、不新建签发账号、只更新第 1 个账号
	if _, err := db.Exec(ctx, "UPDATE channel_credentials SET status=0 WHERE id=?", res1.CredentialID); err != nil {
		t.Fatalf("disable cred 1: %v", err)
	}
	completeEmail = "first-refreshed@example.com"
	var sRelogin ChannelLoginSession
	if status := call("POST", "/10/start", map[string]any{"credentialId": res1.CredentialID}, "agy-owner", &sRelogin); status != 200 || sRelogin.State == "" {
		t.Fatalf("relogin start status=%d", status)
	}
	if provisionCalls != 2 {
		t.Fatalf("relogin must not provision a new account, provisionCalls=%d", provisionCalls)
	}
	if status := call("POST", "/10/complete", map[string]any{"state": sRelogin.State, "callbackUrl": "http://localhost:51121/oauth-callback?code=ok3", "credentialId": res2.CredentialID}, "agy-owner", nil); status < 400 {
		t.Fatal("mismatched credentialId must be rejected")
	}
	var resRelogin ChannelLoginResult
	if status := call("POST", "/10/complete", map[string]any{"state": sRelogin.State, "callbackUrl": "http://localhost:51121/oauth-callback?code=ok3", "credentialId": res1.CredentialID}, "agy-owner", &resRelogin); status != 200 || resRelogin.CredentialID != res1.CredentialID || resRelogin.UID != "first-refreshed@example.com" {
		t.Fatalf("relogin complete status=%d res=%+v", status, resRelogin)
	}
	var viewsAfter []CredentialView
	if status := call("GET", "/10/credentials", nil, "agy-owner", &viewsAfter); status != 200 || len(viewsAfter) != 2 {
		t.Fatalf("relogin must keep exactly 2 credentials, status=%d got=%d", status, len(viewsAfter))
	}
}

func jsonResp(status int, body string, r *http.Request) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}

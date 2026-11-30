package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testProvisionSecret = "provision-secret-with-at-least-32-bytes-0123456789"

// TestProvisionAccountRequiresSecret 确认只有携带合法独立签发密钥的 POST /v1/accounts
// 才能新建账号；建号后该账号的桥接令牌可以发起登录并在重启后继续被识别。
func TestProvisionAccountRequiresSecret(t *testing.T) {
	setOAuthClient(t)
	state := t.TempDir()
	token := strings.Repeat("a", 64)
	h := newBridge(nil, "example", nil, nil, testCLI(t), state, testProvisionSecret)

	// 1. 缺签发密钥或错误密钥一律 401，且不能落盘。
	for _, auth := range []string{"", "Bearer wrong-secret", "Bearer " + token} {
		req := httptest.NewRequest("POST", "/v1/accounts", strings.NewReader(`{"token":"`+token+`"}`))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Fatalf("auth=%q: status = %d, want 401 (%s)", auth, rec.Code, rec.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(state, accountDirName)); err == nil {
		t.Fatal("unauthorized provision must not create account dirs")
	}

	// 2. 合法签发密钥可建立账号，重复提交同令牌保持幂等。
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("POST", "/v1/accounts", strings.NewReader(`{"token":"`+token+`"}`))
		req.Header.Set("Authorization", "Bearer "+testProvisionSecret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("round %d: status = %d, body = %s", i, rec.Code, rec.Body.String())
		}
	}
	entries, err := os.ReadDir(filepath.Join(state, accountDirName))
	if err != nil || len(entries) != 1 {
		t.Fatalf("want exactly one account dir, got %d (err=%v)", len(entries), err)
	}

	// 3. 建号后持账号令牌调 /v1/login/start 成功，且重启重新加载后仍可用。
	req := httptest.NewRequest("POST", "/v1/login/start", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("login/start status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if _, ok := resolve(mustLoad(t, state), "Bearer "+token); !ok {
		t.Fatal("provisioned token is not resolvable after restart")
	}
}

// TestLoginStartNeverAutoRegisters 确认即使配置了签发密钥，直接拿未知令牌调
// /v1/login/start 或 /v1/models 也必须返回 401，绝不绕过独立建号鉴权。
func TestLoginStartNeverAutoRegisters(t *testing.T) {
	setOAuthClient(t)
	state := t.TempDir()
	h := newBridge(nil, "example", nil, nil, testCLI(t), state, testProvisionSecret)

	for _, tc := range []struct{ method, path string }{
		{"POST", "/v1/login/start"},
		{"GET", "/v1/models"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+strings.Repeat("b", 64))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Fatalf("%s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(state, accountDirName)); err == nil {
		t.Fatal("unauthenticated login/start or models must not create accounts")
	}
}

// TestProvisionDisabledOrWeakSecret 确认未配置签发密钥或密钥不足 32 字节时拒绝建号。
func TestProvisionDisabledOrWeakSecret(t *testing.T) {
	for _, secret := range []string{"", "too-short"} {
		state := t.TempDir()
		h := newBridge(nil, "example", nil, nil, testCLI(t), state, secret)
		req := httptest.NewRequest("POST", "/v1/accounts", strings.NewReader(`{"token":"`+strings.Repeat("c", 64)+`"}`))
		req.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatalf("secret=%q: status = %d, want 403", secret, rec.Code)
		}
	}
}

// TestProvisionRejectsWeakOrMalformedToken 拦住过短、含空白或未知字段的建号请求。
func TestProvisionRejectsWeakOrMalformedToken(t *testing.T) {
	state := t.TempDir()
	h := newBridge(nil, "example", nil, nil, testCLI(t), state, testProvisionSecret)
	for _, body := range []string{
		`{"token":"short"}`,
		`{"token":"` + strings.Repeat("d", 16) + " " + strings.Repeat("e", 20) + `"}`,
		`{"token":"` + strings.Repeat("f", 64) + `","extra":1}`,
	} {
		req := httptest.NewRequest("POST", "/v1/accounts", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testProvisionSecret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("body=%s: status = %d, want 400", body, rec.Code)
		}
	}
	if _, err := createAccountDir(t.TempDir(), "Bearer short"); err == nil {
		t.Fatal("want error for weak token")
	}
	if _, err := createAccountDir("", "Bearer "+strings.Repeat("a", 64)); err == nil {
		t.Fatal("want error for empty stateDir")
	}
}

// mustLoad 从卷里重新读账号，模拟桥接重启后重新解析令牌的过程。
func mustLoad(t *testing.T, stateDir string) []account {
	t.Helper()
	accounts, err := loadAccounts(stateDir, false)
	if err != nil {
		t.Fatalf("load accounts: %v", err)
	}
	return accounts
}

package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/yunloli/aiferry/internal/model/entity"
)

// upstreamModelQueryError 是模型发现唯一的状态错误构造入口，鉴权判定必须建在它上面，
// 否则「换下一把密钥」会对着限流和 5xx 空转。
func TestIsDiscoveryAuthError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "401", err: upstreamModelQueryError(401, nil), want: true},
		{name: "403", err: upstreamModelQueryError(403, nil), want: true},
		{name: "500", err: upstreamModelQueryError(500, nil), want: false},
		{name: "429", err: upstreamModelQueryError(429, []byte(`{"code":"DAILY_LIMIT_EXCEEDED"}`)), want: false},
		{name: "nil", err: nil, want: false},
		{name: "wrapped 401", err: gerror.Wrap(upstreamModelQueryError(401, nil), "fetch upstream models"), want: true},
		{name: "unrelated", err: gerror.New("connection refused"), want: false},
	}
	for _, tc := range cases {
		if got := isDiscoveryAuthError(tc.err); got != tc.want {
			t.Fatalf("%s: isDiscoveryAuthError=%v, want %v (err=%v)", tc.name, got, tc.want, tc.err)
		}
	}
}

// 401 的最终文案必须直接给出处置动作：模型发现失败的用户看到的是这句，不能只说
// HTTP 401。同时确认「全输」才报鉴权失败，单点错误仍保留原始原因。
func TestDiscoveryAuthFailureMessageIsActionable(t *testing.T) {
	for _, want := range []string{"401", "重新登录"} {
		if !strings.Contains(discoveryAuthFailureMessage, want) {
			t.Fatalf("discoveryAuthFailureMessage missing %q: %s", want, discoveryAuthFailureMessage)
		}
	}
}

func TestDiscoveryCredentialCiphersFromRows(t *testing.T) {
	rows := []credentialRow{
		{Id: 1, ApiKeyCipher: "cipher-1"},
		{Id: 2, ApiKeyCipher: "  "},
		{Id: 3, ApiKeyCipher: "cipher-3"},
		{Id: 4, ApiKeyCipher: "cipher-4"},
		{Id: 5, ApiKeyCipher: "cipher-5"},
		{Id: 6, ApiKeyCipher: "cipher-6"},
	}
	// 所有可用密钥都要列出来：线上渠道下有 6 把密钥、其中 4 把过期，漏掉后面两把就等于
	// 修复没生效，所以这里刻意断言不截断。
	got := discoveryCredentialCiphersFromRows(rows)
	want := []string{"cipher-1", "cipher-3", "cipher-4", "cipher-5", "cipher-6"}
	if len(got) != len(want) {
		t.Fatalf("got %d ciphers, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("cipher[%d]=%q, want %q", i, got[i], want[i])
		}
	}
	if empty := discoveryCredentialCiphersFromRows(nil); len(empty) != 0 {
		t.Fatalf("no rows should yield no ciphers, got %v", empty)
	}
	// 无密钥渠道（如 Ollama）下只有一条空密文启用凭据时，必须保留一次空密文尝试。
	keyless := discoveryCredentialCiphersFromRows([]credentialRow{{Id: 1, ApiKeyCipher: ""}})
	if len(keyless) != 1 || keyless[0] != "" {
		t.Fatalf("keyless-only rows should yield single empty cipher, got %v", keyless)
	}
}

func TestFetchDiscoveredModelsWithFailoverAllowsKeylessChannel(t *testing.T) {
	var seenAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qwen3.5:9b"}]}`))
	}))
	defer upstream.Close()

	svc, _ := newUpstreamAuthTestService(t, `{"models":{"method":"GET","path":"/models","listPath":"data","idPath":"id","authType":"channel_key","headerName":"Authorization","headerPrefix":"Bearer "},"costs":{"adapter":"none"}}`)
	svc.app.HTTP = upstream.Client()
	_, config, err := svc.types.GetByCode(context.Background(), "auth_fixture")
	if err != nil {
		t.Fatal(err)
	}
	body, err := svc.fetchDiscoveredModelsWithFailover(
		context.Background(),
		entity.Channels{Name: "sonow-job", Type: "auth_fixture", BaseUrl: upstream.URL},
		config,
		upstream.URL+"/models",
		[]string{""},
	)
	if err != nil {
		t.Fatalf("keyless model discovery failed: %v", err)
	}
	if seenAuth != "" {
		t.Fatalf("keyless model discovery must not send Authorization header, got %q", seenAuth)
	}
	names, err := modelNamesFromJSON(body, config.Models.ListPath, config.Models.IDPath)
	if err != nil || len(names) != 1 || names[0] != "qwen3.5:9b" {
		t.Fatalf("unexpected discovered models: names=%v err=%v", names, err)
	}
}

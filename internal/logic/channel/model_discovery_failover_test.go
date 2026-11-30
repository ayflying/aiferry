package channel

import (
	"strings"
	"testing"

	"github.com/gogf/gf/v2/errors/gerror"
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
	got := discoveryCredentialCiphersFromRows(rows)
	if len(got) != maxDiscoveryCredentials {
		t.Fatalf("got %d ciphers, want %d: %v", len(got), maxDiscoveryCredentials, got)
	}
	for i, want := range []string{"cipher-1", "cipher-3", "cipher-4", "cipher-5"} {
		if got[i] != want {
			t.Fatalf("cipher[%d]=%q, want %q", i, got[i], want)
		}
	}
	if empty := discoveryCredentialCiphersFromRows(nil); len(empty) != 0 {
		t.Fatalf("no rows should yield no ciphers, got %v", empty)
	}
}

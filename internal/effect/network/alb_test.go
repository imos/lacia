package network

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type albTestTransport func(*http.Request) (*http.Response, error)

func (f albTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestALBPublicKeyUsesOnlyAWSKeyEndpoint(t *testing.T) {
	const kid = "01234567-89ab-cdef-0123-456789abcdef"
	const region = "ap-northeast-1"
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, check := range []struct {
		status int
		body   string
		ok     bool
	}{
		{http.StatusOK, "PEM goes here", true},
		{http.StatusTemporaryRedirect, "", false},
		{http.StatusOK, strings.Repeat("x", 4097), false},
	} {
		calls := 0
		http.DefaultTransport = albTestTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != "GET" || req.URL.String() != "https://public-keys.auth.elb.ap-northeast-1.amazonaws.com/"+kid || req.Header.Get("Authorization") != "" {
				t.Fatalf("公開鍵の取得先が想定と違います。%s %s", req.Method, req.URL)
			}
			return &http.Response{StatusCode: check.status, Header: http.Header{"Location": {"https://elsewhere.example/"}}, Body: io.NopCloser(strings.NewReader(check.body))}, nil
		})
		key, err := ALBPublicKey(t.Context(), region, kid)
		if calls != 1 || (err == nil) != check.ok || check.ok && string(key) != check.body {
			t.Fatalf("status %d: calls %d, error %v", check.status, calls, err)
		}
	}
	http.DefaultTransport = albTestTransport(func(req *http.Request) (*http.Response, error) {
		t.Fatal("指定が不正な場合は送信しません")
		return nil, nil
	})
	if _, err := ALBPublicKey(t.Context(), "invalid.example", kid); err == nil {
		t.Fatal("不正なリージョンを受け付けました")
	}
	if _, err := ALBPublicKey(t.Context(), region, "/other"); err == nil {
		t.Fatal("不正な鍵IDを受け付けました")
	}
}

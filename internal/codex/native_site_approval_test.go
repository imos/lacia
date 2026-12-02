package codex

import (
	"encoding/json"
	"testing"
)

func TestSiteApprovalOriginIsLimitedToTheVerifiedRequest(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"https://Example.com/path?token=fixture", "https://example.com"},
		{"https://example.com:443/ and https://example.com/elsewhere", "https://example.com"},
		{"https://example.com/ and https://example.net/", ""},
		{"https://example.com/ and http://example.com/", ""},
		{"仕事用Chromeで「http://localhost:8080/」を開いてください。", "http://localhost:8080"},
		{"https://user:secret@example.com/", ""},
		{"https://example.com:99999/", ""},
		{"https://example.com:/", ""},
		{"https://example.com.evil.example/", "https://example.com.evil.example"},
		{"example.com のページを開いてください。", ""},
	} {
		if got := webRequestOrigin(tc.input); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestSiteApprovalRequiresOnlyAnOrigin(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{`{"origin":"https://Example.com"}`, "https://example.com"},
		{`{"origin":"http://localhost:8080"}`, "http://localhost:8080"},
		{`{"origin":"https://example.com/path"}`, ""},
		{`{"origin":"https://example.com?token=fixture"}`, ""},
		{`{"origin":"https://example.com#"}`, ""},
		{`{"origin":"https://user:secret@example.com"}`, ""},
		{`{"origin":"file:///local"}`, ""},
		{`{"origin":"https://example.com","persist":true}`, ""},
		{`{"origin":6}`, ""},
	} {
		if got := requestedSiteOrigin(json.RawMessage(tc.args)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.args, got, tc.want)
		}
	}
}

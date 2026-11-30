package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testALBKID = "01234567-89ab-cdef-0123-456789abcdef"

func albFixture(t *testing.T) (*ALBOwner, *ecdsa.PrivateKey, *int) {
	t.Helper()
	cfg := ALBOwnerConfig{
		Signer: "arn:aws:elasticloadbalancing:ap-northeast-1:123456789012:loadbalancer/app/example-alb/0123456789abcdef",
		Client: "test-oidc-application",
		Issuer: "https://identity.example/tenant",
		Email:  "owner@example.test",
	}
	owner, err := NewALBOwner(cfg)
	if err != nil {
		t.Fatal(err)
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	owner.fetch = func(_ context.Context, region, kid string) ([]byte, error) {
		if region != "ap-northeast-1" || kid != testALBKID {
			t.Fatalf("発行元への問い合わせの指定 %q %q", region, kid)
		}
		calls++
		return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: key}), nil
	}
	return owner, private, &calls
}

func albToken(t *testing.T, private *ecdsa.PrivateKey, header, payload string, padded bool) string {
	t.Helper()
	encoding := base64.RawURLEncoding
	if padded {
		encoding = base64.URLEncoding
	}
	signed := encoding.EncodeToString([]byte(header)) + "." + encoding.EncodeToString([]byte(payload))
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, private, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return signed + "." + encoding.EncodeToString(signature)
}

func TestALBOwnerValidatesSignedIdentity(t *testing.T) {
	a, private, calls := albFixture(t)
	header, err := json.Marshal(map[string]any{
		"alg": "ES256", "kid": testALBKID, "signer": a.config.Signer, "iss": a.config.Issuer,
		"client": a.config.Client, "exp": strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10),
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"sub":"signed-subject", "email":"owner@example.test", "email_verified":true, "other":{"one":1}}`
	req := httptest.NewRequest("GET", "/chat", nil)
	for _, padded := range []bool{true, false} {
		req.Header.Set(albOIDCData, albToken(t, private, string(header), payload, padded))
		if !a.Verify(req) {
			t.Fatal("署名付きの本人を確認できませんでした")
		}
	}
	if *calls != 1 {
		t.Fatalf("同じ公開鍵の取得は1回のはずです。取得回数 %d", *calls)
	}
	req.Header.Set(albOIDCData, albToken(t, private, string(header), strings.Replace(payload, "owner@", "guest@", 1), false))
	if meta, failure := a.inspect(req, false); failure != "email" || meta != (ALBOwnerMetadata{EmailStatus: "mismatch"}) || a.Verify(req) {
		t.Fatalf("別の利用者の診断結果が想定と違います。%+v %v", meta, failure)
	}
}

func TestALBOwnerRejectsInvalidCredentials(t *testing.T) {
	for _, check := range []struct {
		name       string
		header     string
		value      any
		payload    string
		alterToken func(string) string
		double     bool
		wantCalls  int
	}{
		{name: "missing header", alterToken: func(string) string { return "" }},
		{name: "many headers", double: true},
		{name: "malformed token", alterToken: func(string) string { return "aaa.bbb.ccc.ddd" }},
		{name: "oversize", alterToken: func(string) string { return strings.Repeat("a", maxALBToken+1) }},
		{name: "wrong algorithm", header: "alg", value: "RS256"},
		{name: "key path", header: "kid", value: "../../elsewhere"},
		{name: "other region", header: "signer", value: "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/example-alb/0123456789abcdef"},
		{name: "other signer", header: "signer", value: "arn:aws:elasticloadbalancing:ap-northeast-1:210987654321:loadbalancer/app/example-alb/0123456789abcdef"},
		{name: "wrong client", header: "client", value: "other-client"},
		{name: "wrong issuer", header: "iss", value: "https://different.example/"},
		{name: "missing issuer", header: "iss"},
		{name: "expired", header: "exp", value: time.Now().Add(-time.Second).Unix()},
		{name: "missing expiration", header: "exp"},
		{name: "invalid expiration", header: "exp", value: "1e999"},
		{name: "wrong email", payload: `{"sub":"1","email":"sibling@example.test"}`, wantCalls: 1},
		{name: "missing email", payload: `{"sub":"1"}`, wantCalls: 1},
		{name: "unverified email", payload: `{"sub":"1","email":"owner@example.test","email_verified":false}`, wantCalls: 1},
		{name: "no subject", payload: `{"email":"owner@example.test"}`, wantCalls: 1},
		{name: "ambiguous claims", payload: `{"sub":"1","email":"guest@example.test","EMAIL":"owner@example.test"}`},
		{name: "trailing claims", payload: `{"sub":"1","email":"owner@example.test"}[]`},
		{name: "bad signature", alterToken: func(token string) string {
			return token[:strings.LastIndexByte(token, '.')+1] + base64.RawURLEncoding.EncodeToString(make([]byte, 64))
		}, wantCalls: 1},
	} {
		t.Run(check.name, func(t *testing.T) {
			a, private, calls := albFixture(t)
			header := map[string]any{
				"alg": "ES256", "kid": testALBKID, "signer": a.config.Signer, "iss": a.config.Issuer,
				"client": a.config.Client, "exp": time.Now().Add(time.Minute).Unix(),
			}
			if check.header != "" {
				header[check.header] = check.value
			}
			data, err := json.Marshal(header)
			if err != nil {
				t.Fatal(err)
			}
			payload := check.payload
			if payload == "" {
				payload = `{"sub":"signed-subject", "email":"owner@example.test"}`
			}
			token := albToken(t, private, string(data), payload, false)
			if check.alterToken != nil {
				token = check.alterToken(token)
			}
			req := httptest.NewRequest("GET", "/chat", nil)
			if token != "" {
				req.Header.Set(albOIDCData, token)
			}
			if check.double {
				req.Header.Add(albOIDCData, token)
			}
			if a.Verify(req) || *calls != check.wantCalls {
				t.Fatalf("本人の判定または公開鍵の取得回数が想定と違います。取得回数 %d", *calls)
			}
		})
	}
}

func TestALBOwnerInspectionDoesNotReturnUnverifiedMetadata(t *testing.T) {
	a, private, _ := albFixture(t)
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	header, _ := json.Marshal(map[string]any{
		"alg": "ES256", "kid": testALBKID, "signer": a.config.Signer, "iss": a.config.Issuer,
		"client": a.config.Client, "exp": time.Now().Add(time.Minute).Unix(),
	})
	req := httptest.NewRequest("GET", "/chat", nil)
	if meta, ok := InspectALBOwner(req, a.region, a.config.Email); ok || meta != (ALBOwnerMetadata{}) {
		t.Fatalf("認証ヘッダーがない場合の診断結果 %+v %v", meta, ok)
	}
	if meta, failure := DiagnoseALBOwner(req, a.region, a.config.Email); failure != "missing" || meta != (ALBOwnerMetadata{}) {
		t.Fatalf("認証ヘッダーがない場合の失敗段階 %+v %v", meta, failure)
	}
	req.Header.Set(albOIDCData, albToken(t, other, string(header), `{"sub":"1","email":"owner@example.test"}`, true))
	if meta, failure := a.inspect(req, false); failure != "signature" || meta != (ALBOwnerMetadata{}) {
		t.Fatalf("署名が合わない場合の診断結果 %+v %v", meta, failure)
	}
	req.Header.Set(albOIDCData, albToken(t, private, string(header), `{"sub":"1","email":"owner@example.test"}`, true))
	if meta, failure := a.inspect(req, false); failure != "" || !meta.EmailMatches {
		t.Fatal("署名とメールが一致した診断結果を得られませんでした")
	}
}

func TestALBOwnerPinsSignedSubject(t *testing.T) {
	a, private, _ := albFixture(t)
	header, _ := json.Marshal(map[string]any{
		"alg": "ES256", "kid": testALBKID, "signer": a.config.Signer, "iss": a.config.Issuer,
		"client": a.config.Client, "exp": time.Now().Add(time.Minute).Unix(),
	})
	req := httptest.NewRequest("GET", "/chat", nil)
	set := func(payload string) {
		req.Header.Set(albOIDCData, albToken(t, private, string(header), payload, true))
	}
	set(`{"sub":"fixture-subject"}`)
	metadata, failure := a.inspect(req, false)
	hash := sha256.Sum256([]byte("fixture-subject"))
	want := hex.EncodeToString(hash[:])
	if failure != "" || metadata.EmailStatus != "missing" || metadata.SubjectSHA256 != want || a.Verify(req) {
		t.Fatalf("メールのない診断結果 %+v %v", metadata, failure)
	}
	config := a.config
	config.SubjectSHA256 = want
	withBoth, err := NewALBOwner(config)
	if err != nil {
		t.Fatal(err)
	}
	config.Email = ""
	withSubject, err := NewALBOwner(config)
	if err != nil {
		t.Fatal(err)
	}
	withBoth.fetch, withSubject.fetch = a.fetch, a.fetch
	if !withBoth.Verify(req) || !withSubject.Verify(req) {
		t.Fatal("事前指定した利用者IDと照合できませんでした")
	}
	set(`{"sub":"different-subject","email":"owner@example.test"}`)
	if withBoth.Verify(req) || withSubject.Verify(req) {
		t.Fatal("別の利用者IDで本人と判定しました")
	}
	set(`{"sub":"fixture-subject","email":"other@example.test"}`)
	if withBoth.Verify(req) || !withSubject.Verify(req) {
		t.Fatal("メールアドレスを指定した場合に、照合の結果を適用できませんでした")
	}
	set(`{"sub":"fixture-subject","email":"owner@example.test","email_verified":false}`)
	if meta, failure := a.inspect(req, false); failure != "email" || meta != (ALBOwnerMetadata{EmailStatus: "unverified"}) || withSubject.Verify(req) {
		t.Fatal("未確認のメールを診断または本人判定に使いました")
	}
}

func TestALBOwnerDiagnosisNamesFailedStage(t *testing.T) {
	a, private, _ := albFixture(t)
	d := func(header map[string]any, payload string, want ALBOwnerFailure) {
		t.Helper()
		data, _ := json.Marshal(header)
		req := httptest.NewRequest("GET", "/chat", nil)
		req.Header.Set(albOIDCData, albToken(t, private, string(data), payload, true))
		if meta, failure := a.inspect(req, false); failure != want || meta != (ALBOwnerMetadata{}) {
			t.Fatalf("失敗した段階は %q、期待は %q、公開情報は %+v", failure, want, meta)
		}
	}
	header := map[string]any{
		"alg": "ES256", "kid": testALBKID, "signer": a.config.Signer, "iss": a.config.Issuer,
		"client": a.config.Client, "exp": time.Now().Add(time.Minute).Unix(),
	}
	payload := `{"sub":"fixture-subject","email":"owner@example.test"}`
	region := a.region
	a.region = "us-east-1"
	d(header, payload, "region")
	a.region = region
	header["kid"] = "no"
	d(header, payload, "key-id")
	header["kid"] = testALBKID
	d(header, `[]`, "claims")
	a.fetch = func(context.Context, string, string) ([]byte, error) { return nil, errors.New("fixture") }
	d(header, payload, "key-fetch")
	a.fetch = func(context.Context, string, string) ([]byte, error) { return []byte("invalid pem"), nil }
	d(header, payload, "key-parse")
}

func TestALBOwnerRejectsIncompleteConfiguration(t *testing.T) {
	a, _, _ := albFixture(t)
	for _, cfg := range []ALBOwnerConfig{
		{}, {Signer: a.config.Signer}, {Signer: a.config.Signer, Client: a.config.Client, Issuer: "http://invalid.example", Email: a.config.Email},
		{Signer: "ap-northeast-1", Client: a.config.Client, Issuer: a.config.Issuer, Email: a.config.Email},
	} {
		if _, err := NewALBOwner(cfg); err == nil {
			t.Fatal("不完全なALBの設定を受け付けました")
		}
	}
}

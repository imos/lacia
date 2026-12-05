package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// With web-owner-alb, a request addressed to the site passes only with the
// ALB's signature, since any caller in the cluster can write the host.
func TestSiteRequestsNeedTheALBSignature(t *testing.T) {
	const site = "https://lacia.example.test"
	a, private, _ := albFixture(t)
	config, err := json.Marshal(a.config)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := setup(t)
	s := &Server{Store: store, Site: site, WebOwnerALB: string(config)}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	s.ownerWebGate.alb = a
	token := func(signer string, expires time.Time, email string) string {
		header, err := json.Marshal(map[string]any{
			"alg": "ES256", "kid": testALBKID, "signer": signer, "iss": a.config.Issuer,
			"client": a.config.Client, "exp": strconv.FormatInt(expires.Unix(), 10),
		})
		if err != nil {
			t.Fatal(err)
		}
		return albToken(t, private, string(header), `{"sub":"signed-subject","email":"`+email+`","email_verified":true}`, false)
	}
	valid := token(a.config.Signer, time.Now().Add(time.Minute), "owner@example.test")
	otherALB := strings.Replace(a.config.Signer, "example-alb", "other-alb", 1)
	for _, tc := range []struct {
		name, path, host, forwarded, remote, assertion string
		code                                           int
	}{
		{name: "signed", path: "/api/peer", host: "lacia.example.test", assertion: valid, code: 200},
		{name: "signed page", path: "/", host: "lacia.example.test", assertion: valid, code: 200},
		{name: "signed for someone else", path: "/api/peer", host: "lacia.example.test",
			assertion: token(a.config.Signer, time.Now().Add(time.Minute), "guest@example.test"), code: 200},
		{name: "host only", path: "/api/peer", host: "lacia.example.test", code: 403},
		{name: "host only page", path: "/", host: "lacia.example.test", code: 403},
		{name: "forwarded host only", path: "/api/tasks", host: "lacia-main:8080", forwarded: "lacia.example.test", code: 403},
		{name: "forged", path: "/api/peer", host: "lacia.example.test", assertion: valid[:len(valid)-4] + "AAAA", code: 403},
		{name: "another ALB", path: "/api/peer", host: "lacia.example.test",
			assertion: token(otherALB, time.Now().Add(time.Minute), "owner@example.test"), code: 403},
		{name: "expired", path: "/api/peer", host: "lacia.example.test",
			assertion: token(a.config.Signer, time.Now().Add(-time.Minute), "owner@example.test"), code: 403},
		{name: "loopback", path: "/api/peer", host: "lacia.example.test", remote: "127.0.0.1:50000", code: 200},
		{name: "loopback port-forward", path: "/api/tasks", host: "127.0.0.1:8080", remote: "[::1]:50000", code: 200},
		{name: "peer door", path: "/healthz", host: "lacia-main:8080", code: 200},
		{name: "peer door with site host", path: "/healthz", host: "lacia.example.test", code: 200},
		{name: "other host", path: "/api/peer", host: "lacia-main:8080", assertion: valid, code: 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", tc.path, nil)
			r.Host = tc.host
			if tc.remote != "" {
				r.RemoteAddr = tc.remote
			}
			if tc.forwarded != "" {
				r.Header.Set("X-Forwarded-Host", tc.forwarded)
			}
			if tc.assertion != "" {
				r.Header.Set(albOIDCData, tc.assertion)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tc.code {
				t.Fatalf("response = %d, want %d: %s", rec.Code, tc.code, rec.Body)
			}
		})
	}

	// Without the ALB's public key the signature cannot be checked, and the
	// host alone does not let the request through.
	s.ownerWebGate.alb.keys = nil
	s.ownerWebGate.alb.fetch = func(context.Context, string, string) ([]byte, error) {
		return nil, errors.New("unreachable")
	}
	r := httptest.NewRequest("GET", "/api/peer", nil)
	r.Host = "lacia.example.test"
	r.Header.Set(albOIDCData, valid)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("response without the public key = %d, want 403", rec.Code)
	}
}

// Without web-owner-alb, the site is told by its host as before.
func TestSiteRequestsWithoutALBKeepTheHostCheck(t *testing.T) {
	store, _ := setup(t)
	h, err := (&Server{Store: store, Site: "https://lacia.example.test"}).Handler()
	if err != nil {
		t.Fatal(err)
	}
	for host, code := range map[string]int{"lacia.example.test": 200, "lacia-main:8080": 403} {
		r := httptest.NewRequest("GET", "/api/peer", nil)
		r.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != code {
			t.Fatalf("%s: response = %d, want %d", host, rec.Code, code)
		}
	}
}

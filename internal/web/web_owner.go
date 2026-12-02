package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/network"
)

// ownerWebGate verifies the identity attached by the site where the browser
// signed in. The cookie fallback expects an owner-only site.
type ownerWebGate struct {
	probe       url.URL
	client      *http.Client
	alb         *ALBOwner
	observation *albOwnerObservation
}

func newOwnerWebGate(site, alb, observe string) (*ownerWebGate, error) {
	u, err := url.Parse(site)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("web-owner-authを使うには、ご本人だけがログインできるHTTPSのsiteを指定してください")
	}
	u.Path = "/chat"
	gate := &ownerWebGate{probe: *u, client: network.SameSite(4 * time.Second)}
	switch {
	case alb != "" && observe != "":
		return nil, errors.New("Webの署名者を調べるときは、通常の署名者設定を外してください")
	case alb != "":
		var config ALBOwnerConfig
		if err := json.Unmarshal([]byte(alb), &config); err != nil {
			return nil, errors.New("web-owner-albに署名者、クライアントID、発行元、本人のメールアドレスを指定してください")
		}
		gate.alb, err = NewALBOwner(config)
		if err != nil {
			return nil, err
		}
	case observe != "":
		gate.observation, err = parseALBObservation(observe)
		if err != nil {
			return nil, err
		}
	}
	return gate, nil
}

func (g *ownerWebGate) status(r *http.Request, cookies []string) (int, error) {
	probe, err := http.NewRequestWithContext(r.Context(), http.MethodHead, g.probe.String(), nil)
	if err != nil {
		return 0, err
	}
	probe.Header.Set("Cache-Control", "no-cache")
	for _, cookie := range cookies {
		probe.Header.Add("Cookie", cookie)
	}
	res, err := g.client.Do(probe)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	return res.StatusCode, nil
}

// Loopback owner access is for a server listening on this machine only.
// An HTTP request can arrive from loopback through a cluster port-forward
// as well, so the configured listener and site must be local.
func loopbackOwnerSite(addr, site string) bool {
	if !loopbackHost(addr) {
		return false
	}
	if site == "" {
		return true
	}
	u, err := url.Parse(site)
	return err == nil && u.Scheme == "http" && u.User == nil && loopbackHost(u.Host)
}

func loopbackHost(authority string) bool {
	host := (&url.URL{Host: authority}).Hostname()
	return strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") || net.ParseIP(host).IsLoopback()
}

func (s *Server) verifyWebOwner(w http.ResponseWriter, r *http.Request, text string) (owner, proceed bool) {
	if s.loopbackOwner && loopbackPeer(r) && loopbackHost(r.Host) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			s.fail(w, http.StatusForbidden, crossSiteMessage)
			return false, false
		}
		return true, true
	}
	g := s.ownerWebGate
	if g == nil || r.Host != g.probe.Host {
		return false, true
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "https://"+g.probe.Host {
		s.fail(w, http.StatusForbidden, crossSiteMessage)
		return false, false
	}
	if g.alb != nil {
		return g.alb.Verify(r), true
	}
	if g.observation != nil {
		g.observation.record(r, text, s.RecordALBObservation)
		return false, true
	}
	// Only an actual session admitted by the site's gate carries authority.
	// Probing without cookies catches an unintentionally open site.
	cookies := r.Header.Values("Cookie")
	anonymous, signedIn := 0, 0
	var err error
	if len(cookies) != 0 {
		anonymous, err = g.status(r, nil)
		if err == nil && loginRequired(anonymous) {
			signedIn, err = g.status(r, cookies)
			if err == nil && signedIn == http.StatusOK {
				return true, true
			}
		}
	}
	slog.Info("web owner not verified",
		"cookie_present", len(cookies) != 0,
		"alb_assertion_present", r.Header.Get("X-Amzn-Oidc-Data") != "",
		"alb_access_token_present", r.Header.Get("X-Amzn-Oidc-AccessToken") != "",
		"anonymous_status", anonymous, "signed_in_status", signedIn,
		"probe_error", err != nil)
	return false, true
}

func loginRequired(code int) bool {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusFound,
		http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// albOwnerObservation correlates a single operator-controlled smoke message
// with the proxy metadata. It never authorizes an instruction.
type albOwnerObservation struct {
	Region        string
	Client        string
	Issuer        string
	Email         string
	MessageSHA256 string `json:"message_sha256"`
}

func parseALBObservation(raw string) (*albOwnerObservation, error) {
	var config albOwnerObservation
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return nil, errors.New("web-owner-alb-observeの指定を読み取れません")
	}
	hash, err := hex.DecodeString(config.MessageSHA256)
	if err != nil || len(hash) != sha256.Size || config.Region == "" ||
		config.Client == "" || config.Issuer == "" || config.Email == "" {
		return nil, errors.New("web-owner-alb-observeにリージョン、クライアントID、発行元、メールアドレス、試験文のSHA256を指定してください")
	}
	config.MessageSHA256 = hex.EncodeToString(hash)
	return &config, nil
}

func (o *albOwnerObservation) record(r *http.Request, text string, save func([]byte) error) {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	if hex.EncodeToString(sum[:]) != o.MessageSHA256 {
		return
	}
	meta, failure := DiagnoseALBOwner(r, o.Region, o.Email)
	if failure != "" || meta.Client != o.Client || meta.Issuer != o.Issuer ||
		(meta.EmailStatus != "missing" && meta.EmailStatus != "matches") {
		slog.Warn("web owner ALB observation did not match", "stage", failure,
			"client_matches", meta.Client == o.Client, "issuer_matches", meta.Issuer == o.Issuer,
			"email_status", meta.EmailStatus)
		return
	}
	result := map[string]string{"signer": meta.Signer, "email_status": meta.EmailStatus}
	if meta.EmailStatus == "missing" {
		result["subject_sha256"] = meta.SubjectSHA256
	}
	encoded, err := json.Marshal(result)
	if err != nil || save == nil || save(encoded) != nil {
		slog.Warn("web owner ALB observation could not be saved")
		return
	}
	slog.Info("web owner ALB observation saved")
}

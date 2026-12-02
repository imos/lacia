package codex

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var webURL = regexp.MustCompile(`(?i)https?://[^\s<>()\[\]{}"'“”「」]+`)

// Only one explicitly named origin in the authenticated Web message can
// qualify. We never derive authorization from a tool's requested address.
func webRequestOrigin(text string) string {
	origin := ""
	for _, match := range webURL.FindAllString(text, -1) {
		next := normalizedOrigin(match, false)
		if next == "" || origin != "" && next != origin {
			return ""
		}
		origin = next
	}
	return origin
}

func normalizedOrigin(raw string, onlyOrigin bool) string {
	if len(raw) > 2048 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" ||
		(u.Scheme != "https" && u.Scheme != "http") || !approvalHost.MatchString(u.Hostname()) {
		return ""
	}
	if onlyOrigin && (u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#")) {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return ""
		}
		if !(u.Scheme == "https" && n == 443 || u.Scheme == "http" && n == 80) {
			host += ":" + strconv.Itoa(n)
		}
	} else if strings.Contains(u.Host, ":") {
		return ""
	}
	return u.Scheme + "://" + host
}

func requestedSiteOrigin(params json.RawMessage) string {
	var args map[string]json.RawMessage
	if json.Unmarshal(params, &args) != nil || len(args) != 1 {
		return ""
	}
	var origin string
	if json.Unmarshal(args["origin"], &origin) != nil {
		return ""
	}
	return normalizedOrigin(origin, true)
}

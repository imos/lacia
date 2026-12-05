package network

import (
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

// screenHeaders are the request headers a screen server is given: what a
// page, its files and a WebSocket need. Others, such as the cookies and
// identity headers a sign-in proxy in front of this server adds, stay here.
var screenHeaders = []string{
	"Accept", "Accept-Encoding", "Accept-Language", "Cache-Control", "Connection",
	"Content-Type", "If-Modified-Since", "If-None-Match", "Origin", "Pragma", "Range",
	"Sec-Websocket-Extensions", "Sec-Websocket-Key", "Sec-Websocket-Protocol",
	"Sec-Websocket-Version", "Upgrade", "User-Agent",
}

// LocalScreen passes requests under prefix on to a screen server, such as
// Xpra or noVNC, listening on this machine, WebSocket upgrades included.
// Only a loopback address is accepted: the screen is reached through the
// pages of this server, behind its sign-in, and never from elsewhere. The
// path and query of target, if any, name the page that shows the screen;
// start is that page below prefix.
func LocalScreen(target, prefix string) (h http.Handler, start string, err error) {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Host == "" || u.Fragment != "" {
		return nil, "", errors.New("ブラウザーの画面のアドレスは、http://127.0.0.1:14500 のように書いてください")
	}
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, "", errors.New("ブラウザーの画面のアドレスには、この端末の中のアドレス（127.0.0.1など）だけを指定できます")
	}
	start = prefix + strings.TrimPrefix(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		start += "?" + u.RawQuery
	}
	host := &url.URL{Scheme: u.Scheme, Host: u.Host}
	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{Proxy: nil, DisableCompression: true},
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(host)
			r.Out.URL.Path = "/" + strings.TrimPrefix(r.In.URL.Path, prefix)
			r.Out.URL.RawPath = ""
			r.Out.Host = host.Host
			kept := http.Header{}
			for _, name := range screenHeaders {
				if v := r.Out.Header.Values(name); len(v) != 0 {
					kept[name] = v
				}
			}
			r.Out.Header = kept
			// The screen server checks the origin of its WebSocket against
			// the host it is called by.
			if kept.Get("Origin") != "" {
				kept.Set("Origin", "http://"+host.Host)
			}
		},
	}
	return proxy, start, nil
}

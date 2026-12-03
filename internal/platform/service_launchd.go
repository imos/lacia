package platform

import (
	"bytes"
	"encoding/xml"
	"regexp"
	"strings"
)

// launchdPlist is the definition launchd reads. It is built on every OS,
// so that any CI can compare it byte for byte: a machine set up before
// rewrites its definition when a byte changes.
func launchdPlist(def ServiceDef) []byte {
	esc := func(s string) string {
		var b bytes.Buffer
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + esc(def.Label) + `</string>
	<key>ProgramArguments</key>
	<array>`)
	for _, arg := range append([]string{def.Binary}, def.Args...) {
		b.WriteString("<string>" + esc(arg) + "</string>")
	}
	b.WriteString("</array>\n\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	for _, kv := range def.Env {
		key, value, _ := strings.Cut(kv, "=")
		b.WriteString("\t\t<key>" + esc(key) + "</key><string>" + esc(value) + "</string>\n")
	}
	log := esc(def.Log)
	b.WriteString(`	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ThrottleInterval</key><integer>30</integer>
	<key>ProcessType</key><string>Background</string>
	<key>StandardOutPath</key><string>` + log + `</string>
	<key>StandardErrorPath</key><string>` + log + `</string>
</dict>
</plist>
`)
	return b.Bytes()
}

var launchdPathPattern = regexp.MustCompile(`<key>PATH</key><string>([^<]*)</string>`)

// launchdPath is the PATH a definition gives the server.
func launchdPath(plist []byte) string {
	if m := launchdPathPattern.FindSubmatch(plist); m != nil {
		return strings.ReplaceAll(strings.ReplaceAll(string(m[1]), "&amp;", "&"), "&lt;", "<")
	}
	return ""
}

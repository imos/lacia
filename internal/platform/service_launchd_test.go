package platform

import (
	"bytes"
	"encoding/xml"
	"io"
	"testing"
)

// The definition is the one lacia has written since before platform
// existed. A machine set up before rewrites its definition when a byte
// changes, so the whole text is compared.
func TestLaunchdPlist(t *testing.T) {
	def := ServiceDef{
		Label:  "jp.example.test",
		Binary: "/x/lacia",
		Args:   []string{"serve", "--config", "/x/lacia.conf"},
		Env:    []string{"PATH=/a&b:/usr/bin", "LANG=ja_JP.UTF-8", "HOME=/Users/tanaka"},
		Log:    "/Users/tanaka/.lacia/logs/serve.log",
	}
	want := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>jp.example.test</string>
	<key>ProgramArguments</key>
	<array><string>/x/lacia</string><string>serve</string><string>--config</string><string>/x/lacia.conf</string></array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key><string>/a&amp;b:/usr/bin</string>
		<key>LANG</key><string>ja_JP.UTF-8</string>
		<key>HOME</key><string>/Users/tanaka</string>
	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ThrottleInterval</key><integer>30</integer>
	<key>ProcessType</key><string>Background</string>
	<key>StandardOutPath</key><string>/Users/tanaka/.lacia/logs/serve.log</string>
	<key>StandardErrorPath</key><string>/Users/tanaka/.lacia/logs/serve.log</string>
</dict>
</plist>
`
	got := launchdPlist(def)
	if string(got) != want {
		t.Errorf("the definition is\n%s\nwant\n%s", got, want)
	}
	decoder := xml.NewDecoder(bytes.NewReader(got))
	decoder.Strict = false
	for {
		if _, err := decoder.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("not XML: %v", err)
		}
	}
	if path := launchdPath(got); path != "/a&b:/usr/bin" {
		t.Errorf("the PATH read back is %q", path)
	}
}

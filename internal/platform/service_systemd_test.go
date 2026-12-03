package platform

import "testing"

// The unit quotes what systemd would otherwise read as a specifier, a
// variable or the end of a word.
func TestSystemdUnit(t *testing.T) {
	def := ServiceDef{
		Label:  "jp.example.test",
		Binary: "/home/tanaka/.lacia/bin/lacia",
		Args:   []string{"serve", "--config", `/home/tanaka/my "lacia"/100%/$HOME.conf`},
		Env:    []string{`PATH=/home/tanaka/bin:/usr/bin`, "LANG=ja_JP.UTF-8", `HOME=/home/tanaka`},
		Log:    "/home/tanaka/.lacia/logs/serve.log",
	}
	want := `# lacia: jp.example.test
[Unit]
Description=Lacia server

[Service]
ExecStart="/home/tanaka/.lacia/bin/lacia" "serve" "--config" "/home/tanaka/my \"lacia\"/100%%/$$HOME.conf"
Environment="PATH=/home/tanaka/bin:/usr/bin"
Environment="LANG=ja_JP.UTF-8"
Environment="HOME=/home/tanaka"
Restart=always
RestartSec=30
StandardOutput=append:/home/tanaka/.lacia/logs/serve.log
StandardError=append:/home/tanaka/.lacia/logs/serve.log

[Install]
WantedBy=default.target
`
	got, err := systemdUnit(def)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("the unit is\n%s\nwant\n%s", got, want)
	}
	if !ownUnit(got, def.Label) || ownUnit(got, "jp.example.other") {
		t.Error("the unit is not told apart by its label")
	}
	if path := systemdPath(got); path != "/home/tanaka/bin:/usr/bin" {
		t.Errorf("the PATH read back is %q", path)
	}
	def.Args = append(def.Args, "a\nExecStartPre=/bin/false")
	if _, err := systemdUnit(def); err == nil {
		t.Error("a line break was written into the unit")
	}
}

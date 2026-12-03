package platform

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
)

// systemdUnit is the unit of the user that keeps the server running on
// Linux. It is built on every OS, so that any CI can compare it. The first
// line names the label, so that a unit someone else wrote is told apart.
// Restart=always starts the server again whenever it ends, as launchd's
// KeepAlive does.
func systemdUnit(def ServiceDef) ([]byte, error) {
	if def.Description == "" {
		def.Description = "Lacia server"
	}
	for _, value := range append(append([]string{def.Label, def.Description, def.Binary, def.Log, def.Dir}, def.Args...), def.Env...) {
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("systemdの定義に使えない文字が含まれています: %q", value)
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "# lacia: %s\n[Unit]\nDescription=%s\n\n[Service]\nExecStart=", def.Label, strings.ReplaceAll(def.Description, "%", "%%"))
	for i, arg := range append([]string{def.Binary}, def.Args...) {
		if i > 0 {
			b.WriteByte(' ')
		}
		// ExecStart expands $ as well as the % specifiers.
		b.WriteString(systemdQuote(strings.ReplaceAll(arg, "$", "$$")))
	}
	b.WriteByte('\n')
	if def.Dir != "" {
		b.WriteString("WorkingDirectory=" + systemdQuote(def.Dir) + "\n")
	}
	for _, kv := range def.Env {
		b.WriteString("Environment=" + systemdQuote(kv) + "\n")
	}
	b.WriteString("Restart=always\nRestartSec=30\n")
	if def.Log != "" {
		log := strings.ReplaceAll(def.Log, "%", "%%")
		b.WriteString("StandardOutput=append:" + log + "\nStandardError=append:" + log + "\n")
	}
	b.WriteString("\n[Install]\nWantedBy=default.target\n")
	return b.Bytes(), nil
}

// systemdQuote quotes a word for systemd, which reads \ and " in quotes and
// expands % specifiers.
func systemdQuote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(s)
	return `"` + s + `"`
}

// systemdPath is the PATH a unit gives the server.
func systemdPath(unit []byte) string {
	scanner := bufio.NewScanner(bytes.NewReader(unit))
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), `Environment="PATH=`)
		if !ok {
			continue
		}
		line = strings.TrimSuffix(line, `"`)
		return strings.NewReplacer(`\\`, `\`, `\"`, `"`, "%%", "%").Replace(line)
	}
	return ""
}

// ownUnit reports whether lacia wrote the unit for label.
func ownUnit(unit []byte, label string) bool {
	return bytes.HasPrefix(unit, []byte("# lacia: "+label+"\n"))
}

package login

import (
	"os"
	"path/filepath"
	"testing"
)

// The trial on Windows refuses separate logins: Load stops before it reads
// the file, and the checks of a login's directories, which need the owners
// of Unix, take no directory as private.
func TestWindowsRefusesSeparateLogins(t *testing.T) {
	root, _ := fixture(t)
	path := filepath.Join(root, "logins.json")
	codex, home := filepath.Join(root, "codex.exe"), filepath.Join(root, "a")
	text := `{"main":"a","codex":` + quote(codex) + `,"worker_root":` + quote(root) + `,"logins":{"a":{"codex_home":` + quote(home) + `,"home":` + quote(home) + `}}}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(map[string]string{"LACIA_LOGINS": path}); err == nil || err.Error() != separateIdentitySupported().Error() {
		t.Errorf("Load = %+v, %v", got, err)
	}
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := existingDirectory(dir, 0, 0); err == nil {
		t.Error("existingDirectory accepted a directory")
	}
	if err := privateDirectory(dir); err == nil {
		t.Error("privateDirectory took a directory as private")
	}
}

// quote writes a path as a string of JSON.
func quote(path string) string {
	return `"` + filepath.ToSlash(path) + `"`
}

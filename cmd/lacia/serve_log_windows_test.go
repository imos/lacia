package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWindowsTaskRestoresToolsDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old-path")
	t.Setenv("LACIA_HOME", filepath.Join(dir, "old"))
	t.Setenv("PATH", path)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(dir, "task home")
	wantArgs := []string{"--config", filepath.Join(tools, "lacia.conf")}
	gotArgs, err := prepareWindowsServe(append([]string{"--windows-task-home", tools}, wantArgs...))
	if err != nil || !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("serve args = %v, %v; want %v", gotArgs, err, wantArgs)
	}
	if os.Getenv("LACIA_HOME") != tools || os.Getenv("PATH") != filepath.Dir(bin)+string(os.PathListSeparator)+path {
		t.Fatal("scheduled server did not restore the tools directory and keep the launch PATH")
	}
}

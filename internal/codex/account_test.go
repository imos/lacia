package codex

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// ReadAccount sends the three messages of the protocol and takes the
// answer to account/read, skipping the other lines; a server that ends
// without one is an error.
func TestReadAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake server is a shell script")
	}
	dir := t.TempDir()
	fake := func(script string) string {
		path := filepath.Join(dir, "codex")
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	answering := fake(`read a; read b; read c
case "$c" in *'"account/read"'*'"refreshToken":false'*) ;; *) exit 1 ;; esac
echo '{"id":1,"result":{}}'
echo '{"method":"account/updated","params":{}}'
echo '{"id":2,"result":{"account":{"type":"chatgpt","email":"a@example.com","planType":"plus"}}}'
sleep 30
`)
	got, err := ReadAccount(ctx, answering)
	if err != nil || got != (Account{Type: "chatgpt", Email: "a@example.com", PlanType: "plus"}) {
		t.Errorf("ReadAccount = %+v, %v", got, err)
	}
	if _, err := ReadAccount(ctx, fake("exit 0\n")); err == nil {
		t.Error("a server that answers nothing is not an error")
	}
	if _, err := ReadAccount(ctx, fake(`read a; read b; read c; echo '{"id":2,"result":{"account":null}}'`+"\n")); err == nil {
		t.Error("a server with no login is not an error")
	}
}

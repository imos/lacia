package codex

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/request"
)

func TestInteractiveStopsTheRunAndRestartsForTheNextRequest(t *testing.T) {
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, detail string
		unknown      bool
	}{
		{"startup", "起動時の応答", false},
		{"idle", "処理中に応答", true},
		{"approval", "承認または入力", false},
		{"disconnect", "接続が処理の途中", true},
		{"total", "実行時間の上限", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			marker := filepath.Join(dir, "leaked")
			runner := Interactive{
				Command: []string{testBinary, "-test.run=^TestInteractiveFixture$", "--"},
				Dir:     dir, Env: []string{"INTERACTIVE_FIXTURE=" + tt.name, "INTERACTIVE_TEST_MARKER=" + marker},
				Startup: 6 * time.Second, Idle: time.Second, Total: 8 * time.Second,
			}
			if tt.name == "startup" {
				runner.Startup = 500 * time.Millisecond
			}
			childDeadline := time.Now().Add(11 * time.Second)
			_, err := runner.Run(context.Background(), "one")
			if err == nil || !strings.Contains(err.Error(), tt.detail) || strings.Contains(err.Error(), "private") ||
				errors.Is(err, request.ErrUncertain) != tt.unknown {
				t.Fatalf("stopping %s: %v", tt.name, err)
			}
			runner.Env = []string{"INTERACTIVE_FIXTURE=success"}
			runner.Startup = 6 * time.Second
			if reply, err := runner.Run(context.Background(), "new request"); err != nil || reply != "fixture reply" {
				t.Fatalf("next request reply %q: %v", reply, err)
			}
			<-time.After(time.Until(childDeadline))
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("the interrupted run left a child executing: %v", err)
			}
		})
	}
}

func TestInteractiveFixture(t *testing.T) {
	fixture := os.Getenv("INTERACTIVE_FIXTURE")
	if fixture == "" {
		return
	}
	if fixture == "child" {
		<-time.After(10 * time.Second)
		if err := os.WriteFile(os.Getenv("INTERACTIVE_TEST_MARKER"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	if fixture != "success" {
		child := exec.Command(os.Args[0], "-test.run=^TestInteractiveFixture$")
		child.Env = append(os.Environ(), "INTERACTIVE_FIXTURE=child")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
	}
	if fixture != "startup" {
		scan := bufio.NewScanner(os.Stdin)
		for i, reply := range []string{`{"id":1,"result":{}}`, "", `{"id":2,"result":{"thread":{"id":"fixture-thread"}}}`, `{"id":3,"result":{}}`} {
			if !scan.Scan() {
				t.Fatalf("missing fixture input %d", i)
			}
			if reply != "" {
				fmt.Println(reply)
			}
		}
	}
	switch fixture {
	case "startup", "idle":
		<-time.After(time.Minute)
	case "approval":
		fmt.Println(`{"id":"server-request","method":"mcpServer/elicitation/request","params":{"message":"private approval contents"}}`)
	case "total":
		ticker := time.NewTicker(100 * time.Millisecond)
		for range ticker.C {
			fmt.Println(`{"method":"item/mcpToolCall/progress","params":{"threadId":"fixture-thread","message":"status"}}`)
		}
	case "success":
		fmt.Println(`{"method":"item/completed","params":{"threadId":"fixture-thread","item":{"type":"agentMessage","text":"fixture reply"}}}`)
		fmt.Println(`{"method":"turn/completed","params":{"threadId":"fixture-thread","turn":{"status":"completed"}}}`)
	}
	os.Exit(0)
}

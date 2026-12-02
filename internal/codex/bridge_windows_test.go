package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

func TestWindowsBridgeStdioAndStop(t *testing.T) {
	const helper = "LACIA_TEST_WINDOWS_CODEX_ROLE"
	switch os.Getenv(helper) {
	case "server":
		runWindowsBridgeFixture(t, helper)
		return
	case "child":
		time.Sleep(time.Minute)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bridge := New(Config{
		Command:   []string{exe, "-test.run=^TestWindowsBridgeStdioAndStop$", "--"},
		Env:       []string{helper + "=server"},
		State:     testState(t, dir),
		Ephemeral: true,
	})
	defer bridge.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := bridge.Run(ctx, "試験")
	if err != nil || got.TurnID != "turn" {
		t.Fatalf("stdio turn: %+v, %v", got, err)
	}
	pids := strings.Fields(got.Reply)
	if len(pids) != 2 {
		t.Fatalf("invalid fixture output: %q", got.Reply)
	}
	for _, field := range pids {
		pid, err := strconv.Atoi(field)
		if err != nil || pid <= 1 || !program.ProcessAlive(pid) {
			t.Fatalf("fixture process was not running: %q", field)
		}
	}
	bridge.Stop()
	for _, field := range pids {
		pid, _ := strconv.Atoi(field)
		for program.ProcessAlive(pid) {
			select {
			case <-ctx.Done():
				t.Fatalf("process %d outlived the bridge", pid)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
}

func runWindowsBridgeFixture(t *testing.T, helper string) {
	t.Helper()
	decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	send := func(value map[string]any) {
		if err := encoder.Encode(value); err != nil {
			t.Fatal(err)
		}
	}
	for {
		var req struct {
			ID     *json.RawMessage
			Method string
		}
		if err := decoder.Decode(&req); err != nil {
			return
		}
		result := map[string]any{}
		switch req.Method {
		case "thread/start":
			result["thread"] = map[string]string{"id": "thread"}
		case "turn/start":
			child := exec.Command(os.Args[0], "-test.run=^TestWindowsBridgeStdioAndStop$")
			child.Env = append(os.Environ(), helper+"=child")
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			result["turn"] = map[string]string{"id": "turn"}
			reply := fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)
			send(map[string]any{"method": "item/completed", "params": map[string]any{
				"threadId": "thread", "turnId": "turn",
				"item": map[string]string{"type": "agentMessage", "phase": "final_answer", "text": reply},
			}})
			send(map[string]any{"method": "turn/completed", "params": map[string]any{
				"threadId": "thread", "turn": map[string]string{"id": "turn", "status": "completed"},
			}})
		}
		if req.ID != nil {
			send(map[string]any{"id": req.ID, "result": result})
		}
	}
}

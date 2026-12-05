//go:build unix

package program

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestMain lets the test binary be lacia agents-exec, which the relay
// command names as os.Executable.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == relayCommand {
		args := os.Args[2:]
		detached := false
		socket := ""
		for len(args) > 0 && args[0] != "--" {
			switch args[0] {
			case "--detached":
				detached = true
			case "--socket":
				socket, args = args[1], args[1:]
			}
			args = args[1:]
		}
		code, err := RelayAgents(socket, detached, args[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// startAgents runs lacia agents for the test and sets LACIA_AGENTS_SOCKET
// to it. The directory is short: a socket's path has a small limit.
func startAgents(t *testing.T) *syncBuffer {
	dir, err := os.MkdirTemp("/tmp", "agents")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	ctx, cancel := context.WithCancel(context.Background())
	log := &syncBuffer{}
	done := make(chan error)
	go func() { done <- ServeAgents(ctx, socket, log) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("lacia agents did not listen")
		}
	}
	t.Setenv(AgentsSocketEnv, socket)
	return log
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func conversation() Program { return Program{name: "sh", conversation: true} }

// The program gets the streams, directory and environment, its output
// arrives whole, and its exit code comes back.
func TestAgentsRelay(t *testing.T) {
	log := startAgents(t)
	input := make([]byte, 8<<20)
	rand.Read(input)
	dir := t.TempDir()
	cmd := conversation().Command(context.Background(), "-c", `cat; pwd >&2; echo "$LACIA_TEST_VALUE" >&2; exit 3`)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LACIA_TEST_VALUE=passed")
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if code, ok := ExitCode(err); !ok || code != 3 {
		t.Fatalf("exit = %v; want code 3 (stderr %q)", err, stderr.String())
	}
	if cmd.Args[1] != relayCommand {
		t.Errorf("started %q, not the relay", cmd.Args)
	}
	if !bytes.Equal(stdout.Bytes(), input) {
		t.Errorf("got %d bytes back of %d", stdout.Len(), len(input))
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if len(lines) != 2 || filepath.Base(lines[0]) != filepath.Base(dir) || lines[1] != "passed" {
		t.Errorf("stderr = %q; want the directory and the variable", stderr.String())
	}
	if !strings.Contains(log.String(), "起動しました") {
		t.Errorf("log = %q", log.String())
	}
	// Other programs start as they did.
	if got := Sh().Command(context.Background()).Args[0]; got != "/bin/sh" {
		t.Errorf("Sh started %q", got)
	}
}

// Killing the relay, as a cancelled context does, kills the program and
// what it started; a signal to the relay reaches the program.
func TestAgentsKillAndSignal(t *testing.T) {
	startAgents(t)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := conversation().Command(ctx, "-c", `sleep 60 & echo $$ $!; wait`)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	var pids []int
	for _, field := range strings.Fields(line) {
		pid, _ := strconv.Atoi(field)
		pids = append(pids, pid)
	}
	cancel()
	cmd.Wait()
	for _, pid := range pids {
		waitGone(t, pid)
	}

	cmd = conversation().Command(context.Background(), "-c", `trap 'exit 7' TERM; echo ready; while :; do sleep 0.1; done`)
	out, _ = cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	bufio.NewReader(out).ReadString('\n')
	cmd.Process.Signal(syscall.SIGTERM)
	if code, ok := ExitCode(cmd.Wait()); !ok || code != 7 {
		t.Errorf("after SIGTERM, exit code %d; want the program's 7", code)
	}

	// A program killed by a signal ends the relay by the same one.
	err = conversation().Command(context.Background(), "-c", `kill -KILL $$`).Run()
	if err == nil || !strings.Contains(err.Error(), "killed") {
		t.Errorf("err = %v; want killed", err)
	}
}

// A detached program outlives its relay, and StopConversation ends it
// through lacia agents.
func TestAgentsDetached(t *testing.T) {
	startAgents(t)
	cmd := conversation().Command(context.Background(), "-c", `sleep 60`)
	// A file, as the app-server's log is: a pipe would hold Wait until
	// the program ends.
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	cmd.Stdout, cmd.Stderr = null, null
	pid, err := StartDetached(cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	if pid == cmd.Process.Pid || !ProcessAlive(pid) {
		t.Fatalf("pid %d of the relay %d: want the program's, running", pid, cmd.Process.Pid)
	}
	if err := StopConversation(pid, time.Second); err != nil {
		t.Fatal(err)
	}
	waitGone(t, pid)
	if err := StopConversation(pid, time.Second); err != nil {
		t.Errorf("stopping an ended program: %v", err)
	}
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ProcessAlive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d is still running", pid)
		}
	}
}

// A relay without lacia agents fails, and does not start the program.
func TestAgentsAbsent(t *testing.T) {
	t.Setenv(AgentsSocketEnv, "/nonexistent/socket")
	err := conversation().Command(context.Background(), "-c", "exit 0").Run()
	if code, _ := ExitCode(err); code != 1 {
		t.Errorf("err = %v; want the relay's failure", err)
	}
}

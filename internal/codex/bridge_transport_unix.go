//go:build unix

package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/network"
	"github.com/imos/lacia-system/internal/effect/program"
)

type bridgeTransport struct {
	process    *program.Cmd
	socketOnce sync.Once
	socketDir  *disk.Dir
}

const socketName = "codex.sock"

func (b *Bridge) socket() string {
	b.socketOnce.Do(func() { b.socketDir = socketDir(b.cfg.State) })
	return filepath.Join(b.socketDir.Path(), socketName)
}

// socketDir decides where the app-server listens. Codex refuses a socket
// whose directory belongs to another user. If the state directory is on a
// volume that maps ownership to another uid, use a private directory on
// local disk. Name it after the state directory so a restarted server
// finds the app-server it left running.
func socketDir(state *disk.Dir) *disk.Dir {
	info, err := os.Stat(state.Path())
	if err != nil {
		return state
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) == os.Geteuid() {
		return state
	}
	abs, err := filepath.Abs(state.Path())
	if err != nil {
		abs = state.Path()
	}
	sum := sha256.Sum256([]byte(abs))
	dir, err := disk.SocketDir("lacia-codex-" + hex.EncodeToString(sum[:6]))
	if err != nil {
		return state
	}
	return dir
}

// connectDeadline leaves ctx as it is: waiting for the socket has a
// deadline of its own.
func connectDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	return ctx, func() {}
}

// The detached app-server can be reused after the service restarts.
func (b *Bridge) connectTransport(ctx context.Context) (*client, error) {
	if !network.Listening(b.socket()) {
		b.socketDir.Remove(socketName)
		args := b.launchArgs()
		args = append(args, "--listen", "unix://"+b.socket())
		cmd := program.Codex(b.cfg.Command[0]).Command(context.Background(), args...)
		cmd.Dir = b.cfg.Workspace
		cmd.Env = append(os.Environ(), b.cfg.Env...)
		logFile, err := b.cfg.State.OpenAppend("app-server.log", 0o600)
		if err != nil {
			return nil, err
		}
		cmd.Stdout, cmd.Stderr = logFile, logFile
		if err := program.StartDetached(cmd); err != nil {
			logFile.Close()
			return nil, fmt.Errorf("Codexを起動できませんでした: %w", err)
		}
		logFile.Close()
		b.process = cmd
		b.cfg.State.WriteFileNoSync("app-server.pid", []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600)
		go cmd.Wait()
		deadline := time.Now().Add(15 * time.Second)
		for {
			if network.Listening(b.socket()) {
				break
			}
			if time.Now().After(deadline) {
				return nil, errors.New("Codexが起動しませんでした。app-server.logを確かめてください")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return dial(ctx, b.socket(), b.notify)
}

func (b *Bridge) stopProcess() {
	if b.process != nil && b.process.Process != nil {
		program.StopGroup(b.process.Process.Pid, stopGrace)
	}
}

// stopGrace is how long an app-server has to end its sub-agents and itself
// before they are killed.
const stopGrace = 10 * time.Second

// StopServer ends the app-server recorded in stateDir, along with its
// sub-agents. It is for planned changes that the running Codex must pick up
// (new environment, new Codex version); a normal server restart leaves the
// app-server running on purpose.
func StopServer(stateDir string) error {
	data, err := os.ReadFile(filepath.Join(stateDir, "app-server.pid"))
	if err != nil {
		return fmt.Errorf("動いているCodexの記録がありません: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return errors.New("app-server.pidの中身が正しくありません")
	}
	// The app-server leads its own session, so the group is everything it started.
	return program.StopGroup(pid, stopGrace)
}

type socketTransport struct{ *websocket.Conn }

func (s socketTransport) read() ([]byte, error) {
	_, data, err := s.Read(context.Background())
	return data, err
}

func (s socketTransport) write(ctx context.Context, data []byte) error {
	return s.Write(ctx, websocket.MessageText, data)
}

func (s socketTransport) close() { s.Close(websocket.StatusNormalClosure, "") }

func dial(ctx context.Context, socket string, notify func(string, json.RawMessage)) (*client, error) {
	conn, err := network.SocketWebSocket(ctx, socket)
	if err != nil {
		return nil, err
	}
	// A resumed thread with a long history arrives as one large message.
	conn.SetReadLimit(256 << 20)
	return newClient(socketTransport{conn}, notify), nil
}

package codex

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

type bridgeTransport struct{}

// connectDeadline bounds connecting and the first calls: the stdio
// transport has no socket connection deadline.
func connectDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 30*time.Second)
}

func (b *Bridge) connectTransport(_ context.Context) (*client, error) {
	args := append(b.launchArgs(), "--listen", "stdio://")
	cmd := program.Codex(b.cfg.Command[0]).Command(context.Background(), args...)
	cmd.Dir, cmd.Env = b.cfg.Workspace, append(os.Environ(), b.cfg.Env...)
	logFile, err := b.cfg.State.OpenAppend("app-server.log", 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	cmd.Stderr = logFile
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	stop, err := program.StartManaged(cmd)
	if err != nil {
		in.Close()
		out.Close()
		return nil, fmt.Errorf("Codexを起動できませんでした: %w", err)
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 4096), 256<<20)
	transport := &stdioTransport{in: in, scan: scan, stop: sync.OnceFunc(func() {
		stop()
		in.Close()
		out.Close()
		cmd.Wait()
	})}
	return newClient(transport, b.notify), nil
}

// Close ends a Windows bridge's server via the stdio transport.
func (b *Bridge) stopProcess() {}

// StopServer cannot end a detached app-server by PID on Windows: it is
// already supervised by the lacia process and shares its lifetime.
func StopServer(string) error {
	return errors.New("Windowsでは、レイシアを停止または再起動するとCodexも止まります")
}

type stdioTransport struct {
	in   io.WriteCloser
	scan *bufio.Scanner
	stop func()
	mu   sync.Mutex
}

func (s *stdioTransport) read() ([]byte, error) {
	if s.scan.Scan() {
		return s.scan.Bytes(), nil
	}
	if err := s.scan.Err(); err != nil {
		return nil, err
	}
	return nil, io.EOF
}

func (s *stdioTransport) write(ctx context.Context, data []byte) error {
	written := make(chan error, 1)
	go func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, err := s.in.Write(append(data, '\n'))
		written <- err
	}()
	select {
	case err := <-written:
		return err
	case <-ctx.Done():
		s.close()
		return ctx.Err()
	}
}

func (s *stdioTransport) close() { s.stop() }

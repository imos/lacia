// Package agent supports Lacia in the local environment. It connects to
// a server when configured and helps deliver work to this device.
package agent

import (
	"bufio"
	"context"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

// Forward opens a connection when the local environment is configured to
// reach its server through `kubectl port-forward`. It uses the existing
// credentials for the configured Kubernetes context.
type Forward struct {
	Kubectl    string
	Context    string
	Namespace  string
	Target     string // e.g. "deployment/lacia" or "service/lacia"
	LocalPort  int
	RemotePort int

	mu      sync.Mutex
	cmd     *program.Cmd
	done    chan struct{}
	failure ConnectionFailure
}

// Start launches kubectl and waits until it reports that it is forwarding.
func (f *Forward) Start(ctx context.Context) error {
	// Refuse to talk to whatever else may already be listening on the port.
	probe, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(f.LocalPort))
	if err != nil {
		return Configuration
	}
	probe.Close()
	cmd := program.Kubectl(f.Kubectl).Command(context.Background(), "--context", f.Context, "-n", f.Namespace, "port-forward", "--address", "127.0.0.1",
		f.Target, strconv.Itoa(f.LocalPort)+":"+strconv.Itoa(f.RemotePort))
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Configuration
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return Configuration
	}
	ready := make(chan struct{}, 1)
	done := make(chan struct{})
	f.mu.Lock()
	f.cmd, f.done, f.failure = cmd, done, Unknown
	f.mu.Unlock()
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "Forwarding from 127.0.0.1:") {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
			if reason := ClassifyKubectlOutput(line); reason != Unknown {
				f.mu.Lock()
				if f.failure == Unknown || reason == RefreshRejected {
					f.failure = reason
				}
				f.mu.Unlock()
			}
		}
		cmd.Wait()
	}()
	select {
	case <-ready:
		return nil
	case <-done:
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.failure
	case <-time.After(20 * time.Second):
		f.Stop()
		return Network
	case <-ctx.Done():
		f.Stop()
		return ctx.Err()
	}
}

func (f *Forward) Alive() bool {
	f.mu.Lock()
	done := f.done
	f.mu.Unlock()
	if done == nil {
		return false
	}
	select {
	case <-done:
		return false
	default:
		return true
	}
}

// Stop ends kubectl and waits for it.
func (f *Forward) Stop() {
	f.mu.Lock()
	cmd, done := f.cmd, f.done
	f.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	cmd.Process.Kill()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
}

func (f *Forward) URL() string { return "http://127.0.0.1:" + strconv.Itoa(f.LocalPort) }

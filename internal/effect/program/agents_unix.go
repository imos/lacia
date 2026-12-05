//go:build unix

package program

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/imos/lacia-system/internal/effect/network"
)

// lacia agents lets a server start its conversations somewhere else, such
// as another container of the same Pod, where they may use up their own
// memory without stopping the server. In place of a conversation, the
// server starts lacia agents-exec (the relay). The relay hands its standard
// streams, directory, environment and arguments to lacia agents (the
// receiver) over a Unix socket, and the receiver starts the conversation
// with them. The relay passes on the signals it gets and ends as the
// conversation ends, so the server holds the relay as it held the
// conversation. When the relay is killed, the receiver kills the
// conversation with everything it started.
//
// On the socket, the relay first writes one byte carrying its three
// streams (none when it asks to stop), then a request in JSON. Each side
// then writes agentsMessages.

const relayCommand = "agents-exec"

// relayVia gives the command that starts p through lacia agents, to which
// the program and its arguments are added, or nil to start p itself.
func relayVia(p Program) []string {
	socket := os.Getenv(AgentsSocketEnv)
	if !p.conversation || socket == "" {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		self = "lacia"
	}
	return []string{self, relayCommand, "--socket", socket, "--"}
}

func relayed(cmd *Cmd) bool { return len(cmd.Args) > 2 && cmd.Args[1] == relayCommand }

type agentsRequest struct {
	Args     []string      `json:"args,omitempty"`
	Dir      string        `json:"dir,omitempty"`
	Env      []string      `json:"env,omitempty"`
	Detached bool          `json:"detached,omitempty"`
	Stop     int           `json:"stop,omitempty"` // the pid StartDetached gave
	Grace    time.Duration `json:"grace,omitempty"`
}

type agentsMessage struct {
	PID int `json:"pid,omitempty"`
	// Signal is one for the program to get, from the relay, or the one that
	// ended it, from the receiver.
	Signal int    `json:"signal,omitempty"`
	Exit   *int   `json:"exit,omitempty"`
	Error  string `json:"error,omitempty"`
}

// relayedSignals are what the relay passes on. SIGKILL cannot be caught:
// the receiver sees the relay's end instead.
var relayedSignals = []os.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2}

// RelayAgents is lacia agents-exec. It has lacia agents at socket run args
// with this process's streams, directory and environment, and gives the
// exit code to end with. When detached, it writes the program's pid on file
// 3 for StartDetached and ends at once.
func RelayAgents(socket string, detached bool, args []string) (int, error) {
	// Caught from the start, so that one that comes before the program has
	// started is passed on once it has, instead of ending the relay alone.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, relayedSignals...)
	defer signal.Stop(signals)
	conn, err := network.Unix(socket)
	if err != nil {
		return 0, fmt.Errorf("lacia agents（%s）につながりませんでした: %w", socket, err)
	}
	defer conn.Close()
	if _, _, err := conn.WriteMsgUnix([]byte{0}, syscall.UnixRights(0, 1, 2), nil); err != nil {
		return 0, fmt.Errorf("lacia agentsへ標準入出力を渡せませんでした: %w", err)
	}
	dir, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
	if err := enc.Encode(agentsRequest{Args: args, Dir: dir, Env: os.Environ(), Detached: detached}); err != nil {
		return 0, fmt.Errorf("lacia agentsへ頼めませんでした: %w", err)
	}
	var started agentsMessage
	if err := dec.Decode(&started); err != nil {
		return 0, fmt.Errorf("lacia agentsから返事がありませんでした: %w", err)
	}
	if started.Error != "" {
		return 0, errors.New(started.Error)
	}
	if detached {
		pid := os.NewFile(3, "pid")
		_, err := fmt.Fprintln(pid, started.PID)
		pid.Close()
		return 0, err
	}
	go func() {
		for s := range signals {
			enc.Encode(agentsMessage{Signal: int(s.(syscall.Signal))})
		}
	}()
	var end agentsMessage
	if err := dec.Decode(&end); err != nil || end.Exit == nil {
		return 0, fmt.Errorf("lacia agentsとの接続が、プログラムの終わる前に切れました: %v", err)
	}
	signal.Stop(signals)
	if end.Signal != 0 {
		// End by the same signal, so the server sees what it would have.
		sig := syscall.Signal(end.Signal)
		signal.Reset(sig)
		syscall.Kill(os.Getpid(), sig)
		time.Sleep(time.Second)
	}
	return *end.Exit, nil
}

// startDetachedVia starts a relay that hands the program to lacia agents
// and ends, and gives the pid of the program there.
func startDetachedVia(cmd *Cmd) (int, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	cmd.Args = slices.Insert(cmd.Args, 2, "--detached")
	cmd.ExtraFiles = []*os.File{w}
	err = cmd.Start()
	w.Close()
	if err != nil {
		return 0, err
	}
	data, _ := io.ReadAll(r)
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return 0, errors.New("lacia agentsが、プログラムを起動できませんでした")
	}
	return pid, nil
}

// StopConversation is StopGroup for a conversation that StartDetached
// started. With LACIA_AGENTS_SOCKET set, lacia agents stops it, as the pid
// is one there.
func StopConversation(pid int, grace time.Duration) error {
	socket := os.Getenv(AgentsSocketEnv)
	if socket == "" {
		return StopGroup(pid, grace)
	}
	conn, err := network.Unix(socket)
	if err != nil {
		return fmt.Errorf("lacia agents（%s）につながりませんでした: %w", socket, err)
	}
	defer conn.Close()
	if _, _, err := conn.WriteMsgUnix([]byte{0}, nil, nil); err != nil {
		return err
	}
	if err := json.NewEncoder(conn).Encode(agentsRequest{Stop: pid, Grace: grace}); err != nil {
		return err
	}
	var reply agentsMessage
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return fmt.Errorf("lacia agentsから返事がありませんでした: %w", err)
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
}

// ServeAgents is lacia agents: it starts the programs that relays hand it
// on socket, until ctx ends, and then stops them. The caller has made the
// socket's directory one that only this user may enter.
func ServeAgents(ctx context.Context, socket string, log io.Writer) error {
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return fmt.Errorf("%sで待ち受けられませんでした: %w", socket, err)
	}
	r := &receiver{log: log, running: map[int]bool{}}
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() == nil {
				return err
			}
			r.stopAll(10 * time.Second)
			return nil
		}
		go r.serve(conn)
	}
}

type receiver struct {
	log io.Writer
	mu  sync.Mutex
	// running holds the pids of the programs started and not yet ended,
	// each the leader of its group, so a signal never reaches another's.
	running map[int]bool
}

func (r *receiver) logf(format string, args ...any) {
	fmt.Fprintf(r.log, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

func (r *receiver) serve(conn *net.UnixConn) {
	defer conn.Close()
	files, err := receiveFiles(conn)
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
	var req agentsRequest
	if err == nil {
		err = dec.Decode(&req)
	}
	if err != nil {
		r.logf("頼みを読めませんでした: %v", err)
		return
	}
	if req.Stop != 0 {
		enc.Encode(r.stop(req.Stop, req.Grace))
		return
	}
	cmd, err := r.start(req, files)
	if err != nil {
		r.logf("起動できませんでした: %v", err)
		enc.Encode(agentsMessage{Error: err.Error()})
		return
	}
	pid := cmd.Process.Pid
	r.logf("起動しました（pid %d）: %s", pid, req.Args[0])
	enc.Encode(agentsMessage{PID: pid})
	if req.Detached {
		go r.wait(cmd)
		return
	}
	go func() {
		for {
			var m agentsMessage
			if err := dec.Decode(&m); err != nil {
				// The relay has ended, killed with the server's group.
				r.signal(pid, syscall.SIGKILL)
				return
			}
			if m.Signal > 0 {
				r.signal(pid, syscall.Signal(m.Signal))
			}
		}
	}()
	enc.Encode(r.wait(cmd))
}

func receiveFiles(conn *net.UnixConn) ([]*os.File, error) {
	oob := make([]byte, syscall.CmsgSpace(3*4))
	n, oobn, _, _, err := conn.ReadMsgUnix(make([]byte, 1), oob)
	if err != nil || n != 1 {
		return nil, fmt.Errorf("最初の1バイトを読めませんでした: %v", err)
	}
	messages, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return nil, err
	}
	var files []*os.File
	for _, m := range messages {
		fds, err := syscall.ParseUnixRights(&m)
		if err != nil {
			return files, err
		}
		for _, fd := range fds {
			files = append(files, os.NewFile(uintptr(fd), "relayed"))
		}
	}
	return files, nil
}

func (r *receiver) start(req agentsRequest, files []*os.File) (*Cmd, error) {
	if len(req.Args) == 0 || len(files) != 3 {
		return nil, errors.New("起動するプログラムと、標準入出力の3つがそろっていません")
	}
	path := req.Args[0]
	if filepath.Base(path) == path {
		found, err := (Program{name: path}).FindIn(environ(req.Env, "PATH"))
		if err != nil {
			return nil, err
		}
		path = found
	}
	cmd := exec.Command(path, req.Args[1:]...)
	cmd.Args[0] = req.Args[0]
	cmd.Dir, cmd.Env = req.Dir, req.Env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = files[0], files[1], files[2]
	// A session of its own makes the program the leader of a group that
	// holds everything it starts.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	r.running[cmd.Process.Pid] = true
	return cmd, nil
}

func environ(env []string, name string) string {
	for _, e := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(e, name+"="); ok {
			return value
		}
	}
	return ""
}

func (r *receiver) wait(cmd *Cmd) agentsMessage {
	cmd.Wait()
	pid := cmd.Process.Pid
	r.mu.Lock()
	delete(r.running, pid)
	r.mu.Unlock()
	state := cmd.ProcessState
	code := state.ExitCode()
	end := agentsMessage{Exit: &code}
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		end.Signal = int(status.Signal())
		code = 128 + end.Signal
	}
	r.logf("終わりました（pid %d）: %s", pid, state)
	return end
}

func (r *receiver) signal(pid int, sig syscall.Signal) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running[pid] {
		syscall.Kill(-pid, sig)
	}
}

// stop ends a detached program. One this receiver does not know has ended,
// or was started by a receiver before it, whose container has ended too.
func (r *receiver) stop(pid int, grace time.Duration) agentsMessage {
	r.mu.Lock()
	known := r.running[pid]
	r.mu.Unlock()
	if !known {
		return agentsMessage{}
	}
	r.logf("止めます（pid %d）", pid)
	if err := StopGroup(pid, grace); err != nil {
		return agentsMessage{Error: err.Error()}
	}
	return agentsMessage{}
}

func (r *receiver) stopAll(grace time.Duration) {
	r.mu.Lock()
	pids := make([]int, 0, len(r.running))
	for pid := range r.running {
		pids = append(pids, pid)
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, pid := range pids {
		wg.Go(func() { StopGroup(pid, grace) })
	}
	wg.Wait()
}

//go:build unix

package network

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// Listening reports whether a program on this machine accepts connections
// on the Unix socket at path, waiting a second at most.
func Listening(socket string) bool {
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err == nil {
		conn.Close()
	}
	return err == nil
}

// SocketWebSocket opens a WebSocket over the Unix socket at path, to a
// program on this machine: the Codex app-server.
func SocketWebSocket(ctx context.Context, socket string) (*websocket.Conn, error) {
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	conn, _, err := websocket.Dial(ctx, "ws://localhost/", &websocket.DialOptions{HTTPClient: client})
	return conn, err
}

// Unix connects to the Unix socket at path, of lacia agents on this machine.
func Unix(socket string) (*net.UnixConn, error) {
	return net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
}

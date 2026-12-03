//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// endServer sends what a Pod, launchd and systemd send.
func endServer(server *os.Process, _ string) error { return server.Signal(syscall.SIGTERM) }

// detach leaves cmd as it is: the tests run without a terminal of their
// own, so lacia setup reads its answers from the standard input.
func detach(*exec.Cmd) {}

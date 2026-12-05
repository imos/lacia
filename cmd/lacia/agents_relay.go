package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
)

// runAgents starts the conversations that lacia serve hands over through
// LACIA_AGENTS_SOCKET, until it is stopped.
func runAgents(args []string) error {
	fs := commandFlags("agents")
	socket := fs.String("socket", os.Getenv(program.AgentsSocketEnv), "待ち受けるUNIXソケットのパス。省くとLACIA_AGENTS_SOCKET")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket == "" || fs.NArg() != 0 {
		return usageError("agents")
	}
	if err := disk.PrepareAgentsSocket(*socket); err != nil {
		return fmt.Errorf("%sを用意できませんでした: %w", *socket, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	fmt.Fprintf(os.Stderr, "%sで、会話の起動の頼みを待ちます\n", *socket)
	return program.ServeAgents(ctx, *socket, os.Stderr)
}

// runAgentsExec is what the server starts in place of a conversation when
// LACIA_AGENTS_SOCKET is set. It ends as the conversation ends.
func runAgentsExec(args []string) error {
	fs := commandFlags("agents-exec")
	socket := fs.String("socket", "", "lacia agentsのUNIXソケットのパス")
	detached := fs.Bool("detached", false, "起動したら、プログラムのpidをファイル3に書いて終わります")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket == "" || fs.NArg() == 0 {
		return errors.New("使い方: lacia agents-exec --socket <ソケット> [--detached] -- <コマンド> [引数]")
	}
	code, err := program.RelayAgents(*socket, *detached, fs.Args())
	if err != nil {
		return err
	}
	os.Exit(code)
	return nil
}

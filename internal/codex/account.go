package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/imos/lacia-system/internal/effect/program"
)

// Account is the login of Codex, as its app-server tells it with
// account/read (https://learn.chatgpt.com/docs/app-server#1-check-auth-state).
type Account struct {
	Type          string `json:"type"`
	Email         string `json:"email"`
	PlanType      string `json:"planType"`
	WorkspaceName string `json:"workspaceName"`
}

// ReadAccount asks a new app-server of the command for its login, without
// refreshing the token. It gives up when ctx ends; the caller bounds it.
func ReadAccount(ctx context.Context, command string) (Account, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := program.Codex(command).Command(ctx, "app-server", "--listen", "stdio://")
	in, err := cmd.StdinPipe()
	if err != nil {
		return Account{}, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Account{}, err
	}
	stop, err := program.StartManaged(cmd)
	if err != nil {
		return Account{}, fmt.Errorf("Codexを起動できませんでした: %w", err)
	}
	defer func() {
		_ = stop()
		_ = cmd.Wait()
	}()
	encoder := json.NewEncoder(in)
	for _, message := range []any{
		map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "lacia-setup", "version": "1"}}},
		map[string]string{"method": "initialized"},
		map[string]any{"id": 2, "method": "account/read", "params": map[string]bool{"refreshToken": false}},
	} {
		if err := encoder.Encode(message); err != nil {
			return Account{}, fmt.Errorf("Codexへ問い合わせを送れませんでした: %w", err)
		}
	}
	for event := range interactiveEvents(ctx, out) {
		if event.ID == nil || string(*event.ID) != "2" || event.Method != "" {
			continue
		}
		var result struct {
			Account *Account `json:"account"`
		}
		if event.Error != nil || json.Unmarshal(event.Result, &result) != nil || result.Account == nil {
			return Account{}, errors.New("Codexは、ログインしているアカウントを答えませんでした")
		}
		return *result.Account, nil
	}
	return Account{}, fmt.Errorf("Codexから、アカウントの答えが届きませんでした: %w", context.Cause(ctx))
}

package program

import (
	"context"
	"errors"
	"io"
)

var errAgentsWindows = errors.New("Windowsでは、lacia agentsを使えません")

// Windows starts every program itself: there is no lacia agents.
func relayVia(Program) []string { return nil }

func RelayAgents(string, bool, []string) (int, error) { return 0, errAgentsWindows }

func ServeAgents(context.Context, string, io.Writer) error { return errAgentsWindows }

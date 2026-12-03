package agentcli

import (
	"context"
	"testing"

	"github.com/imos/lacia-system/internal/effect/program"
)

func TestCodexDeliveryOnlyClassifiesTheExactSubagentRejection(t *testing.T) {
	const exact = "Error: failed to queue session message: thread/queue/add failed: direct app-server input is not allowed for unloaded spawned sub-agents (code -32600)"
	for _, tc := range []struct {
		name, output string
		err          error
		reject       bool
	}{
		{name: "subagent", output: exact, reject: true},
		{name: "other invalid request", output: "thread/queue/add failed: invalid request (code -32600)"},
		{name: "lost result", output: exact, err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := OpenAICodex{}
			login := Login{Command: []string{"codex"}}
			d := Device{Logins: []Login{login}, Resolve: func(s string) string { return s },
				Exec: func(context.Context, program.Program, ...string) (string, string, int, error) {
					return "", tc.output, 1, tc.err
				}}
			result := cli.Deliver(context.Background(), d, Selection{Login: login, Address: "target", Named: true}, Message{})
			if result.RejectedSubagent != tc.reject || result.Uncertain != (tc.err != nil) {
				t.Fatalf("delivery = %+v", result)
			}
		})
	}
}

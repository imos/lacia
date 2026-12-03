package agentcli

import "context"

type interimKey struct{}

// WithInterim asks the agent run under ctx to pass on the first thing the
// conversation says before it uses a tool, while the turn is still going.
// tell must not block: it is called from the reader of the agent's output.
func WithInterim(ctx context.Context, tell func(string)) context.Context {
	return context.WithValue(ctx, interimKey{}, tell)
}

// Interim is what WithInterim gave, or nil.
func Interim(ctx context.Context) func(string) {
	tell, _ := ctx.Value(interimKey{}).(func(string))
	return tell
}

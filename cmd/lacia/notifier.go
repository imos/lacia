package main

import (
	"context"

	"github.com/imos/lacia-system/internal/effect/program"
)

// requireDeveloperTools checks that the program runs. On macOS, git, make
// and the compilers come with Apple's command line tools; when they are
// missing, the window that installs them is opened, and setup stops until
// they are in.
func requireDeveloperTools(ctx context.Context, p program.Program, args ...string) error {
	if _, err := p.Output(ctx, "", args...); err == nil {
		return nil
	}
	return developerToolsMissing(ctx, p)
}

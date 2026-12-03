//go:build !darwin

package main

import (
	"context"
	"fmt"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/schedule"
)

// These stand for what stays on macOS (T1388): the recovery of the login to
// the work cluster and its morning check, the approval through Touch ID in
// the menu-bar app, and the command line tools of Apple. The other OSes do
// none of it.

func startWorkAuthRecovery(*disk.Dir, agentConfig, string, string, int) *workAuthRecovery {
	return nil
}

func addClusterCheck(*schedule.Worker, *disk.Dir, agentConfig, string) (func() error, error) {
	return func() error { return nil }, nil
}

// notifierApprovalPath is empty: no app here confirms through Touch ID.
func notifierApprovalPath(string, int) string { return "" }

func developerToolsMissing(_ context.Context, p program.Program) error {
	return fmt.Errorf("%sを使えません。入れてから、lacia setupをもう1度実行してください", p.Name())
}

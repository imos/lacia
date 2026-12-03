//go:build darwin || linux

package platform

import (
	"sync"

	"github.com/imos/lacia-system/internal/effect/program"
)

// holdWhile holds off sleep for as long as cmd runs, and release ends it
// with end.
func holdWhile(cmd *program.Cmd, end func(*program.Cmd)) (func(), error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	return sync.OnceFunc(func() { end(cmd) }), nil
}

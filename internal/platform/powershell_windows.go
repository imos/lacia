package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"unicode/utf16"

	"github.com/imos/lacia-system/internal/effect/program"
)

// powerShell is Windows PowerShell running script, with env added to the
// environment. The script goes encoded, so that no quoting of the command
// line reaches it, and the values go in the environment for the same
// reason.
func powerShell(ctx context.Context, script string, env ...string) (*program.Cmd, error) {
	ps, err := program.PowerShell()
	if err != nil {
		return nil, err
	}
	units := utf16.Encode([]rune(script))
	code := make([]byte, 0, len(units)*2)
	for _, unit := range units {
		code = binary.LittleEndian.AppendUint16(code, unit)
	}
	cmd := ps.Command(ctx, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(code))
	cmd.Env = append(os.Environ(), env...)
	return cmd, nil
}

// runPowerShell runs it and returns what it printed. The error carries
// what the script printed on stderr.
func runPowerShell(cmd *program.Cmd) (string, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%w\n%s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF")), nil
}

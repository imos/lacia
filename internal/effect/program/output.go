package program

import "strings"

// OutputSummary gives one short line from process output for logging.
func OutputSummary(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(line); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return line
}

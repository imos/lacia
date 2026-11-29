// Package builtin holds the definitions of the routines that come with
// lacia. Their text and procedure are of the version of the binary; the
// records choose which of them run and change them in routine.local.md
// (docs/design/schedules.md).
package builtin

import (
	"embed"
	"strings"
)

//go:embed routines/*.md
var routines embed.FS

// IDs lists the routines, in order.
func IDs() []string {
	entries, _ := routines.ReadDir("routines")
	ids := make([]string, len(entries))
	for i, entry := range entries {
		ids[i] = strings.TrimSuffix(entry.Name(), ".md")
	}
	return ids
}

// Text is the definition of a routine before the owner's name is filled in,
// or empty when none comes with lacia.
func Text(id string) string {
	data, err := routines.ReadFile("routines/" + id + ".md")
	if err != nil {
		return ""
	}
	return string(data)
}

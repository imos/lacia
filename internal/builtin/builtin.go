// Package builtin holds the definitions of the routines that come with
// lacia. Their text and procedure are of the version of the binary; the
// records choose which of them run and change them in routine.local.md
// (docs/design/schedules.md).
package builtin

import (
	"io/fs"
	"strings"

	builtinFiles "github.com/imos/lacia-system/docs/builtin"
	"github.com/imos/lacia-system/internal/update"
)

// Release is the version of a release build, which the command sets as it
// starts. A build from a clone has none.
var Release string

// IDs lists the routines this build offers, in order. The check for updates
// is left out of a build that is no release: it has no version to compare,
// and the owner is not asked to take in a routine that cannot work.
func IDs() []string {
	entries, _ := fs.ReadDir(builtinFiles.Defaults, "defaults/routines")
	var ids []string
	for _, entry := range entries {
		if id := strings.TrimSuffix(entry.Name(), ".md"); id != update.RoutineID || update.Comparable(Release) {
			ids = append(ids, id)
		}
	}
	return ids
}

// Text is the definition of a routine before the owner's name is filled in,
// or empty when none comes with lacia.
func Text(id string) string {
	data, err := fs.ReadFile(builtinFiles.Defaults, "defaults/routines/"+id+".md")
	if err != nil {
		return ""
	}
	return string(data)
}

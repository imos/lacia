// Package builtin holds the definitions of the routines that come with
// lacia. Their text and procedure are of the version of the binary; the
// records choose which of them run and change them in routine.local.md
// (docs/design/schedules.md).
package builtin

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	builtinFiles "github.com/imos/lacia-system/docs/builtin"
	"github.com/imos/lacia-system/internal/orgpack"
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

// IDsForRecords lists only built-in jobs applicable to the records. The pack
// check is enabled as part of registering a pack, not as a general new job.
func IDsForRecords(root string) []string {
	ids := IDs()
	if _, err := os.Stat(filepath.Join(root, orgpack.StateFile)); err != nil {
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == orgpack.RoutineID })
	}
	return ids
}

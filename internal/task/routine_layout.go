package task

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

var routineID = regexp.MustCompile(`^S(0[0-9]{3}|[1-9][0-9]*)$`)

func ValidRoutineID(id string) bool { return id != "S0000" && routineID.MatchString(id) }

// RoutineBase returns the repository-relative directory for routine definitions.
func RoutineBase(area string) string { return filepath.Join(AreaDir(area), "routines") }

// SystemArea is the area lacia keeps for the routines that come with it. It
// is there without being in the settings and holds nothing else; the settings
// of records written before it may name it as an area of their own.
const SystemArea = "system"

const (
	RoutineFile    = "routine.md"
	NightRoutineID = "S0001"
	// RoutineLocalFile changes a routine that comes with lacia, and says that
	// the records run it.
	RoutineLocalFile = "routine.local.md"
)

// SystemRoutineID reports whether the ID is one of those that routines coming
// with lacia take, S0001 to S0999.
func SystemRoutineID(id string) bool {
	return ValidRoutineID(id) && len(id) == len("S0001") && id[1] == '0'
}

// RoutineAreas are the areas that may hold routines: the system's and the
// records' own.
func (c Config) RoutineAreas() []string { return routineAreas(c.Areas) }

func routineAreas(areas []string) []string {
	if slices.Contains(areas, SystemArea) {
		return areas
	}
	return append([]string{SystemArea}, areas...)
}

// RoutineDefinition is the file of the records that defines the routine in
// dir, relative to the root. routine.md comes before routine.local.md, which
// counts in the system's area alone.
func RoutineDefinition(root, area, id string) (string, error) {
	names := []string{RoutineFile}
	if area == SystemArea && id == NightRoutineID {
		names = []string{RoutineLocalFile}
	} else if area == SystemArea {
		names = append(names, RoutineLocalFile)
	}
	for _, name := range names {
		file := filepath.Join(RoutineBase(area), id, name)
		info, err := os.Lstat(filepath.Join(root, file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%sは通常のファイルではありません", filepath.Join(root, file))
		}
		return file, nil
	}
	return "", nil
}

// findRoutine finds the area of a routine by stable ID. For a routine that
// comes with lacia, the system's area is before the others.
func findRoutine(root string, areas []string, id string) (string, error) {
	if id == NightRoutineID {
		return SystemArea, nil
	}
	var found string
	for _, area := range routineAreas(areas) {
		file, err := RoutineDefinition(root, area, id)
		switch {
		case err != nil:
			return "", err
		case file == "":
		case area == SystemArea && SystemRoutineID(id):
			return area, nil
		case found != "":
			return "", fmt.Errorf("定期タスクID %sが複数の領域にあります", id)
		default:
			found = area
		}
	}
	if found == "" {
		return "", fmt.Errorf("定期タスク%sが見つかりません", id)
	}
	return found, nil
}

// RoutineDir resolves a routine by stable ID without parsing its definition.
func RoutineDir(root, id string) (string, error) {
	if !ValidRoutineID(id) {
		return "", fmt.Errorf("定期タスクIDが正しくありません: %q", id)
	}
	cfg, err := LoadConfig(root)
	if err != nil {
		return "", err
	}
	area, err := findRoutine(root, cfg.Areas, id)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, RoutineBase(area), id), nil
}

// RoutineAlias is the ID a routine had before, or empty when it had none.
func RoutineAlias(root, id string) string {
	cfg, err := LoadConfig(root)
	if err != nil {
		return ""
	}
	area, err := findRoutine(root, cfg.Areas, id)
	if err != nil {
		return ""
	}
	file, _ := RoutineDefinition(root, area, id)
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return ""
	}
	doc, err := ParseDoc(string(data))
	if alias := doc.Get("legacy_name"); err == nil && ValidRoutineID(alias) {
		return alias
	}
	return ""
}

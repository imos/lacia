// Package docs holds the text of the rules, and reads a document as a task
// repository has it: replaced by rules/<name>.md, or added to in
// rules/<name>.local.md.
package docs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/imos/lacia-system/docs/builtin"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/orgpack"
)

// FS contains the embedded rules, named as they are under rules/.
var FS, _ = fs.Sub(builtin.Defaults, "defaults/rules")

// Dir is where a task repository keeps its own versions.
const Dir = "rules"

// Read returns a document, and whether it is the repository's own.
func Read(root, name string) (text string, own bool, err error) {
	if name == "" || strings.ContainsAny(name, `/\.`) {
		return "", false, fmt.Errorf("「%s」という決まりの文書はありません", name)
	}
	if root != "" {
		data, err := os.ReadFile(filepath.Join(root, Dir, name+".md"))
		if err == nil {
			return string(data), true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
	}
	data, err := fs.ReadFile(FS, name+".md")
	if err != nil {
		if name != "local" {
			if pack := organization(root); pack.Current != nil {
				if text, ok := pack.Current.Files["rules/"+name+".md"]; ok {
					return organizationText(pack, text), false, nil
				}
			}
		}
		return "", false, fmt.Errorf("「%s」という決まりの文書はありません。lacia rules listで一覧を見られます", name)
	}
	return string(data), false, nil
}

// ReadAll is Read with the repository's additions at the end.
func ReadAll(root, name string) (string, error) {
	text, _, err := Read(root, name)
	if err != nil || root == "" {
		return text, err
	}
	if pack := organization(root); pack.Current != nil {
		key := "rules/" + name + ".local.md"
		if name == "core" {
			key = "rules/local.md"
		}
		if part, ok := pack.Current.Files[key]; ok {
			text = appendText(text, organizationText(pack, part))
		}
		if name == "core" {
			text = appendText(text, organizationReferences(pack))
		}
	}
	extra, err := os.ReadFile(filepath.Join(root, Dir, name+".local.md"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return text, nil
	case err != nil:
		return "", err
	}
	return appendText(text, string(extra)), nil
}

// OrganizationRules returns the appended distribution's additional rule
// names. The built-in and the local documents still win name collisions.
func OrganizationRules(root string) []string {
	pack := organization(root)
	if pack.Current == nil {
		return nil
	}
	var names []string
	for path := range pack.Current.Files {
		name, ok := strings.CutPrefix(path, "rules/")
		if !ok {
			continue
		}
		name, ok = strings.CutSuffix(name, ".md")
		if ok && name != "local" && !strings.ContainsAny(name, "/.") {
			names = append(names, name)
		}
	}
	return names
}

func organization(root string) orgpack.State {
	if root == "" {
		return orgpack.State{}
	}
	if _, err := os.Stat(filepath.Join(root, orgpack.StateFile)); err != nil {
		return orgpack.State{}
	}
	records, err := disk.OpenRecords(root)
	if err != nil {
		return orgpack.State{}
	}
	defer records.Close()
	state, err := orgpack.NewStore(records, nil).Load()
	if err != nil {
		// An unreadable snapshot cannot turn into conversation rules.
		// lacia pack status reports the underlying error to the owner.
		return orgpack.State{}
	}
	return state
}

func appendText(text, extra string) string {
	if extra == "" {
		return text
	}
	return strings.TrimRight(text, "\n") + "\n\n" + strings.TrimSpace(extra) + "\n"
}

func organizationText(state orgpack.State, text string) string {
	return "## 組織の決まり（" + state.Current.Source.Repository + "）\n\n" +
		"組織の配布元から取り込んだ決まりです。共通の決まりで定めた許可の範囲と秘密の守り方に従います。\n\n" + text
}

func organizationReferences(state orgpack.State) string {
	var names []string
	for path := range state.Current.Files {
		if strings.HasPrefix(path, "knowledge/") || strings.HasPrefix(path, "procedures/") {
			names = append(names, path)
		}
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	var out strings.Builder
	out.WriteString("## 組織の知識と手順\n\n")
	fmt.Fprintf(&out, "領域`%s`で使います。必要な文書は`lacia pack read <文書名>`で読みます。\n\n", state.Area)
	for _, name := range names {
		fmt.Fprintf(&out, "- `%s`\n", name)
	}
	return out.String()
}

package platform

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// owners are the packages that may look at runtime.GOOS: this one, which
// says what differs by OS, and the packages that act outside the process,
// which this one is built on.
var owners = []string{"internal/platform", "internal/effect"}

// TestGOOSOnlyHere fails on runtime.GOOS in any other non-test file of the
// module. Code that differs by OS goes in a file with a build constraint,
// or behind a type or function of this package. As with the boundary test
// of internal/effect, there is no list of exceptions. Test files are left
// out: they look at runtime.GOOS to skip what an OS cannot do.
func TestGOOSOnlyHere(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if owned(rel) || entry.Name() == "testdata" || strings.HasPrefix(entry.Name(), ".") && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if n := countGOOS(file); n > 0 {
			t.Errorf("%s: runtime.GOOSが%dか所あります。ビルド制約で分けたファイルか、internal/platformの型や関数を使ってください", rel, n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func owned(rel string) bool {
	for _, dir := range owners {
		if rel == dir || strings.HasPrefix(rel, dir+"/") {
			return true
		}
	}
	return false
}

func countGOOS(file *ast.File) int {
	names := map[string]bool{}
	for _, spec := range file.Imports {
		if path, _ := strconv.Unquote(spec.Path.Value); path == "runtime" {
			name := "runtime"
			if spec.Name != nil {
				name = spec.Name.Name
			}
			names[name] = true
		}
	}
	n := 0
	ast.Inspect(file, func(node ast.Node) bool {
		if sel, ok := node.(*ast.SelectorExpr); ok && sel.Sel.Name == "GOOS" {
			if id, ok := sel.X.(*ast.Ident); ok && names[id.Name] {
				n++
			}
		}
		return true
	})
	return n
}

// The scan must see runtime.GOOS under another import name too, and must
// not take a field named GOOS for it.
func TestCountGOOS(t *testing.T) {
	for src, want := range map[string]int{
		"package p\nimport \"runtime\"\nvar a, b = runtime.GOOS, runtime.GOOS": 2,
		"package p\nimport rt \"runtime\"\nvar a = rt.GOOS":                    1,
		"package p\nimport \"go/build\"\nvar a = build.Default.GOOS":           0,
		"package p\nvar runtime struct{ GOOS string }\nvar a = runtime.GOOS":   0,
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "p.go", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if got := countGOOS(file); got != want {
			t.Errorf("%q: %d, want %d", src, got, want)
		}
	}
}

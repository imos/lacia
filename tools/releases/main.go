// Command releases makes the list of releases that goes out with each one
// (lacia-releases.json) from the notes in docs/releases, one <version>.md
// each, and prints it. make dist runs it.
//
//	go run ./tools/releases -version v0.1.3 > dist/lacia-releases.json
//
// The people who release decide in the notes whether a version is a large
// change for security, and say what it does to the records: the daily check
// of an installed lacia reads the one, and tells the owner the other. A
// release whose notes leave either out is not built. -version is the one
// being built; a trial build (v0.0.0-try) needs no notes.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/imos/lacia-system/internal/task"
	"github.com/imos/lacia-system/internal/update"
)

func main() {
	dir := flag.String("dir", "docs/releases", "the directory of the notes")
	version := flag.String("version", "", "the version being built")
	flag.Parse()
	data, err := build(os.DirFS(*dir), *version)
	if err != nil {
		fmt.Fprintln(os.Stderr, "リリースの説明を確かめてください: "+err.Error())
		os.Exit(1)
	}
	os.Stdout.Write(data)
}

func build(dir fs.FS, version string) ([]byte, error) {
	names, err := fs.Glob(dir, "v*.md")
	if err != nil {
		return nil, err
	}
	var releases []update.Release
	for _, name := range names {
		text, err := fs.ReadFile(dir, name)
		if err != nil {
			return nil, err
		}
		doc, err := task.ParseDoc(string(text))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		r := update.Release{Version: strings.TrimSuffix(name, ".md"), Security: doc.Get("security") == "true", Notes: strings.TrimSpace(doc.Body)}
		switch {
		case !update.Comparable(r.Version):
			return nil, fmt.Errorf("%s: ファイルの名前は、v0.1.0.mdのようなバージョンにしてください", name)
		case !r.Security && doc.Get("security") != "false":
			return nil, fmt.Errorf("%s: 冒頭のsecurityに、セキュリティ上大きな変化があるかどうかを、trueかfalseで書いてください", name)
		case task.Section(r.Notes, "記録への影響") == "":
			return nil, fmt.Errorf("%s: 「記録への影響」の節に、更新が記録のリポジトリーに及ぼす変化を書いてください", name)
		case r.Security && task.Section(r.Notes, "セキュリティ") == "":
			return nil, fmt.Errorf("%s: securityがtrueのときは、「セキュリティ」の節に、何が変わったのかを書いてください", name)
		}
		releases = append(releases, r)
	}
	// Encode puts the newest first. Notes of a version above the one being
	// built would tell every installed lacia of a release that is not out.
	data := update.Encode(releases)
	if update.Comparable(version) && (len(releases) == 0 || releases[0].Version != version) {
		return nil, fmt.Errorf("いちばん新しい説明が、いま作っている%sのものではありません。%s.mdを書き、それより新しいバージョンの説明がないことを確かめてください", version, version)
	}
	return data, nil
}

// Command ja-spacing checks or updates Japanese prose in explicitly selected
// Markdown files. With no arguments it reads standard input and writes the
// converted document to standard output.
package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/jaspacing"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		if err := filter(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return 0
	}
	mode := args[0]
	if (mode != "--write" && mode != "--check") || len(args) < 2 {
		fmt.Fprintln(os.Stderr, "使い方: ja-spacing [--write FILE ... | --check FILE ...]。引数がなければ、標準入力のMarkdownを変換します。")
		return 2
	}
	status := 0
	for _, path := range args[1:] {
		changed, err := file(path, mode)
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			status = 2
		case mode == "--check" && changed && status == 0:
			status = 1
		}
	}
	return status
}

func filter() error {
	source, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	out, err := jaspacing.NormalizeMarkdown(source)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(out)
	return err
}

func file(path, mode string) (bool, error) {
	// Refuse symbolic links and special files before reading so an explicit
	// path cannot lead the converter to replace another file or block on a pipe.
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("通常のファイルを指定してください")
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if mode == "--check" {
		edits, err := jaspacing.MarkdownEdits(source)
		line := 0
		for _, edit := range edits {
			if edit.Line != line {
				fmt.Fprintf(os.Stdout, "%s:%d: 日本語と英数字の間に詰められる空白があります。\n", path, edit.Line)
				line = edit.Line
			}
		}
		return len(edits) > 0, err
	}
	out, err := jaspacing.NormalizeMarkdown(source)
	if err != nil || len(out) == len(source) {
		return false, err
	}

	dir, err := disk.OpenRecords(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	defer dir.Close()
	name := filepath.Base(path)
	current, err := dir.ReadFile(name)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(current, source) {
		return false, fmt.Errorf("読み込みのあとにファイルが更新されました")
	}
	if err := dir.WriteFile(name, out, info.Mode().Perm()); err != nil {
		return false, err
	}
	fmt.Println(path)
	return true, nil
}

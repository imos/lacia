// Package localstorage inventories the working files under a record repository.
package localstorage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const gib = 1 << 30

type inode struct{ device, number uint64 }

type kind int

const (
	other kind = iota
	directory
	link
)

// node is what the walk needs to know of a name: statAt and statOf, in the
// file of each OS, find it without following a link.
type node struct {
	id      inode
	kind    kind
	bytes   int64 // allocated on disk
	updated time.Time
}

type inventory struct {
	root   string
	now    time.Time
	seen   map[inode]bool
	errors []string
}

// Scan reads only the selected repository. Directory descriptors keep the walk
// rooted even if a working directory is moved or replaced during the scan.
func Scan(path string, now time.Time) (Report, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Report{}, err
	}
	root, err := openRoot(path)
	if err != nil {
		return Report{}, err
	}
	defer root.Close()

	limit, err := readLimit(root)
	if err != nil {
		return Report{}, err
	}
	report := Report{Root: path, MeasuredAt: now.UTC(), LimitGiB: limit, Complete: true, Errors: []string{}, Entries: []Entry{}}
	local, err := openDir(root, "local")
	if errors.Is(err, os.ErrNotExist) {
		return report, nil
	}
	if err != nil {
		return Report{}, err
	}
	defer local.Close()

	stat, err := statOf(local)
	if err != nil {
		return Report{}, err
	}
	walk := inventory{root: filepath.Join(path, "local"), now: now, seen: map[inode]bool{}, errors: []string{}}
	report.Bytes = walk.bytes(stat)
	children, err := list(local)
	if err != nil {
		return Report{}, err
	}
	for _, child := range children {
		links := []string{}
		size, updated := walk.measure(local, child.Name(), child.Name(), &links)
		days := 90
		switch {
		case size >= gib:
			days = 7
		case size >= 100<<20:
			days = 30
		}
		age := now.Sub(updated).Hours() / 24
		report.Entries = append(report.Entries, Entry{
			Name: child.Name(), Bytes: size, AgeDays: max(0, age), ReviewAfterDays: days,
			ReviewDue: age >= float64(days), Symlinks: links,
		})
		report.Bytes += size
	}
	sort.SliceStable(report.Entries, func(i, j int) bool { return report.Entries[i].Bytes > report.Entries[j].Bytes })
	report.Errors = walk.errors
	report.Complete = len(report.Errors) == 0
	report.ExceedsLimit = float64(report.Bytes) > report.LimitGiB*gib
	return report, nil
}

func readLimit(root *os.File) (float64, error) {
	const defaultLimit = 10
	dir, err := openDir(root, ".lacia")
	if errors.Is(err, os.ErrNotExist) {
		return defaultLimit, nil
	}
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	file, err := openFile(dir, "local-storage.json")
	if errors.Is(err, os.ErrNotExist) {
		return defaultLimit, nil
	}
	if err != nil {
		return 0, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New(".lacia/local-storage.jsonは通常のファイルにしてください")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return 0, err
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(data, &cfg); err != nil {
		return 0, fmt.Errorf(".lacia/local-storage.jsonを読めません: %w", err)
	}
	if cfg == nil {
		return 0, errors.New(".lacia/local-storage.jsonにはJSONのオブジェクトを指定してください")
	}
	raw, ok := cfg["limit_gib"]
	if !ok {
		return defaultLimit, nil
	}
	var limit float64
	if err := json.Unmarshal(raw, &limit); err != nil || limit <= 0 || math.IsInf(limit, 0) {
		return 0, errors.New("limit_gibには0より大きい有限の数を指定してください")
	}
	return limit, nil
}

func list(dir *os.File) ([]os.DirEntry, error) {
	entries, err := dir.ReadDir(-1)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, err
}

func (w *inventory) bytes(stat node) int64 {
	if w.seen[stat.id] {
		return 0
	}
	w.seen[stat.id] = true
	return stat.bytes
}

func (w *inventory) measure(parent *os.File, name, relative string, links *[]string) (int64, time.Time) {
	fail := func(err error) (int64, time.Time) {
		w.errors = append(w.errors, fmt.Sprintf("%s: %v", filepath.Join(w.root, relative), err))
		return 0, w.now
	}
	stat, err := statAt(parent, name)
	if err != nil {
		return fail(err)
	}
	updated := stat.updated
	switch stat.kind {
	case link:
		*links = append(*links, relative)
		return 0, updated
	case directory:
		dir, err := openDir(parent, name)
		if err != nil {
			return fail(err)
		}
		defer dir.Close()
		opened, err := statOf(dir)
		if err != nil {
			return fail(err)
		}
		if opened.id != stat.id {
			return fail(errors.New("点検中にディレクトリーが入れ替わりました"))
		}
		children, err := list(dir)
		if err != nil {
			return fail(err)
		}
		size := w.bytes(stat)
		for _, child := range children {
			amount, changed := w.measure(dir, child.Name(), filepath.Join(relative, child.Name()), links)
			size += amount
			if changed.After(updated) {
				updated = changed
			}
		}
		return size, updated
	default:
		return w.bytes(stat), updated
	}
}

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testArchive(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		body := []byte("x")
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write(body)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// fakeBackupKubectl stands in for kubectl: answer gives the output for a call,
// by its arguments after the context and namespace.
func fakeBackupKubectl(t *testing.T, answer func(args []string, stdin io.Reader) (string, error)) *[]string {
	t.Helper()
	var calls []string
	old := backupKubectl
	backupKubectl = func(_ context.Context, _ string, args []string, stdin io.Reader, stdout io.Writer) error {
		if len(args) < 4 || args[0] != "--context" || args[2] != "-n" {
			t.Fatalf("kubectl without a context and namespace: %q", args)
		}
		rest := args[4:]
		calls = append(calls, strings.Join(rest, " "))
		out, err := answer(rest, stdin)
		io.WriteString(stdout, out)
		return err
	}
	t.Cleanup(func() { backupKubectl = old })
	return &calls
}

const idle = `{"requests":[],"sessions":[]}`

func TestBackupWritesAndKeepsTheNewest(t *testing.T) {
	dir := t.TempDir()
	archive := string(testArchive(t, "home/", "home/.lacia/state/serve.lock"))
	fakeBackupKubectl(t, func(args []string, _ io.Reader) (string, error) {
		if strings.Contains(strings.Join(args, " "), "/api/busy") {
			return idle, nil
		}
		return archive, nil
	})
	for _, old := range []string{"state-20260101-000000.tgz", "state-20260102-000000.tgz", "other.txt"} {
		os.WriteFile(filepath.Join(dir, old), nil, 0o600)
	}
	if err := runBackup([]string{"--dir", dir, "--keep", "2"}); err != nil {
		t.Fatal(err)
	}
	names, _ := listBackups(dir)
	if len(names) != 2 || names[0] != "state-20260102-000000.tgz" || !strings.HasPrefix(names[1], "state-2") {
		t.Fatalf("kept %q", names)
	}
	info, err := os.Stat(filepath.Join(dir, names[1]))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 || checkBackup(filepath.Join(dir, names[1])) != nil {
		t.Fatalf("backup %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "other.txt")); err != nil {
		t.Fatal("removed a file that is not a backup")
	}
}

func TestBackupRefusesWhileBusyAndKeepsNothingCutShort(t *testing.T) {
	dir := t.TempDir()
	busy := `{"requests":[{"id":"r1"}],"sessions":[]}`
	calls := fakeBackupKubectl(t, func(args []string, _ io.Reader) (string, error) {
		if strings.Contains(strings.Join(args, " "), "/api/busy") {
			return busy, nil
		}
		return "not a tar", errors.New("exec failed")
	})
	if err := runBackup([]string{"--dir", dir}); err == nil || !strings.Contains(err.Error(), "依頼が1件") {
		t.Fatalf("took a backup while busy: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("ran %q", *calls)
	}
	if err := runBackup([]string{"--dir", dir, "--force"}); err == nil {
		t.Fatal("a failed exec made a backup")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}

func TestCheckBackupRefusesFilesOutsideHome(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state-1.tgz")
	os.WriteFile(file, testArchive(t, "home/a", "etc/passwd"), 0o600)
	if err := checkBackup(file); err == nil {
		t.Fatal("accepted a file outside home/")
	}
	os.WriteFile(file, testArchive(t, "./home/a"), 0o600)
	if err := checkBackup(file); err != nil {
		t.Fatal(err)
	}
}

const testDeployment = `{"spec":{"replicas":1,"selector":{"matchLabels":{"app":"lacia"}},"template":{"spec":{
"securityContext":{"fsGroup":1000},
"containers":[{"name":"runtime","image":"lacia-runtime:1","securityContext":{"runAsUser":1000},
 "volumeMounts":[{"name":"records","mountPath":"/records"},{"name":"state","mountPath":"/state"}]},
 {"name":"browser","image":"lacia-browser:1"}],
"volumes":[{"name":"records","persistentVolumeClaim":{"claimName":"lacia-records"}},
 {"name":"state","persistentVolumeClaim":{"claimName":"lacia-state"}}]}}}}`

func TestRestoreStopsUnpacksAndStarts(t *testing.T) {
	dir := t.TempDir()
	archive := testArchive(t, "home/.lacia/bin/lacia")
	os.WriteFile(filepath.Join(dir, "state-20260101-000000.tgz"), testArchive(t, "home/old"), 0o600)
	os.WriteFile(filepath.Join(dir, "state-20260102-000000.tgz"), archive, 0o600)
	var unpacked []byte
	calls := fakeBackupKubectl(t, func(args []string, stdin io.Reader) (string, error) {
		switch args[0] {
		case "get":
			return testDeployment, nil
		case "run":
			var o map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(args[4], "--overrides=")), &o); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(args[4], `"claimName":"lacia-state"`) || args[2] != "--image=lacia-runtime:1" {
				t.Fatalf("restore pod %q", args)
			}
		case "exec":
			unpacked, _ = io.ReadAll(stdin)
		}
		return "", nil
	})
	if err := runRestore([]string{"--dir", dir}); err != nil || len(*calls) != 0 {
		t.Fatalf("restored without --yes: %v %q", err, *calls)
	}
	if err := runRestore([]string{"--dir", dir, "--yes"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(unpacked, archive) {
		t.Fatal("did not unpack the newest backup")
	}
	want := []string{"get", "scale deploy/lacia --replicas=0", "wait --for=delete pod -l app=lacia", "run lacia-restore",
		"wait --for=condition=Ready pod/lacia-restore", "exec -i lacia-restore", "delete pod lacia-restore", "scale deploy/lacia --replicas=1"}
	if len(*calls) != len(want) {
		t.Fatalf("calls %q", *calls)
	}
	for i, w := range want {
		if !strings.HasPrefix((*calls)[i], w) {
			t.Fatalf("call %d = %q, want %q", i, (*calls)[i], w)
		}
	}
}

func TestRestoreStartsTheServerAgainWhenItCannotPrepare(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "state-20260102-000000.tgz"), testArchive(t, "home/a"), 0o600)
	calls := fakeBackupKubectl(t, func(args []string, _ io.Reader) (string, error) {
		switch args[0] {
		case "get":
			return testDeployment, nil
		case "run":
			return "", errors.New("no image")
		case "exec":
			t.Fatal("unpacked after a failure")
		}
		return "", nil
	})
	if err := runRestore([]string{"--dir", dir, "--yes"}); err == nil {
		t.Fatal("no error")
	}
	if last := (*calls)[len(*calls)-1]; last != "scale deploy/lacia --replicas=1" {
		t.Fatalf("did not start the server again: %q", *calls)
	}
}

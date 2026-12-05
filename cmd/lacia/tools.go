package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
)

// A tool lacia uses that it can put on this machine itself: gh, Claude
// Code and Codex. Each is installed the way its makers distribute it, into
// a place under the owner's home (gh beside lacia, the agents in
// ~/.local/bin), so that it survives a new container where the home is on
// a volume, and so that its own updater can replace it there. lacia only
// adds the places to PATH and installs what is missing or what the owner
// asks to install again (docs/design/install.md#道具を入れ直す).
type machineTool struct {
	name, title string
	program     func() program.Program
	install     func(ctx context.Context, tools *disk.Dir, out io.Writer) error
}

func machineTools() []machineTool {
	agent := func(kind string) func(context.Context, *disk.Dir, io.Writer) error {
		return func(ctx context.Context, _ *disk.Dir, out io.Writer) error {
			line, _ := agentInstaller(kind)
			cmd := program.Sh().Command(ctx, "-c", line)
			cmd.Env = append(os.Environ(), "CODEX_NON_INTERACTIVE=1")
			cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, out, out
			return cmd.Run()
		}
	}
	return []machineTool{
		{name: "gh", title: "GitHub CLI（gh）", program: program.Gh,
			install: func(ctx context.Context, tools *disk.Dir, _ io.Writer) error {
				return installGh(ctx, tools, ghReleases)
			}},
		{name: "claude", title: "Claude Code", program: func() program.Program { return program.ClaudeCode("claude") }, install: agent(caller.Claude)},
		{name: "codex", title: "Codex", program: func() program.Program { return program.Codex("codex") }, install: agent(caller.Codex)},
	}
}

// addToolPlaces puts where lacia installs the tools in front of PATH, for
// this process and what it starts.
func addToolPlaces(tools string) { refreshPath(tools) }

// toolVersion is the first line the tool prints for --version, or what
// went wrong.
func toolVersion(ctx context.Context, p program.Program) (path, version string, err error) {
	path, err = p.Find()
	if err != nil {
		return "", "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var output bytes.Buffer
	cmd := p.Command(ctx, "--version")
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		return path, "", fmt.Errorf("--versionに答えませんでした: %w", err)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(output.String()), "\n")
	return path, line, nil
}

// installMissingTools installs, in the background of lacia serve, what the
// setting install-tools asks for and this machine lacks.
func installMissingTools(ctx context.Context, tools *disk.Dir) {
	for _, t := range machineTools() {
		if _, err := t.program().Find(); err == nil {
			continue
		}
		var out bytes.Buffer
		err := t.install(ctx, tools, &out)
		if err != nil {
			slog.Warn("install-tools", "tool", t.name, "error", err, "output", lastLines(out.String(), 5))
			continue
		}
		addToolPlaces(tools.Path())
		_, version, verr := toolVersion(ctx, t.program())
		slog.Info("install-tools", "tool", t.name, "version", version, "check", verr)
	}
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

// runTools shows the tools, and installs them.
//
//	lacia tools                         where each is, and its version
//	lacia tools install [名前...]       install what is missing
//	lacia tools install --again 名前... install again, over what is there
func runTools(args []string) error {
	ctx := context.Background()
	tools, err := disk.OpenTools(home.Dir(os.Getenv))
	if err != nil {
		return err
	}
	defer tools.Close()
	addToolPlaces(tools.Path())
	if len(args) == 0 || args[0] == "status" {
		if len(args) > 1 {
			return usageError("tools")
		}
		for _, t := range machineTools() {
			path, version, err := toolVersion(ctx, t.program())
			switch {
			case path == "":
				fmt.Printf("%s：入っていません。lacia tools install %sで入れられます。\n", t.title, t.name)
			case err != nil:
				fmt.Printf("%s：%s にありますが、%v\n", t.title, path, err)
			default:
				fmt.Printf("%s：%s（%s）\n", t.title, version, path)
			}
		}
		return nil
	}
	if args[0] != "install" {
		return usageError("tools")
	}
	fs := commandFlags("tools")
	again := fs.Bool("again", false, "入っていても、配布元から入れ直します")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	names := fs.Args()
	known := machineTools()
	for _, name := range names {
		if !slices.ContainsFunc(known, func(t machineTool) bool { return t.name == name }) {
			return fmt.Errorf("%sは、lacia toolsで入れられる道具ではありません（gh、claude、codex）", name)
		}
	}
	if *again && len(names) == 0 {
		return errors.New("--againを付けるときは、入れ直す道具の名前（gh、claude、codex）を書いてください")
	}
	var failed []string
	for _, t := range known {
		if len(names) > 0 && !slices.Contains(names, t.name) {
			continue
		}
		if path, err := t.program().Find(); err == nil && !*again {
			fmt.Printf("%sは、%sに入っています。\n", t.title, path)
			continue
		}
		fmt.Printf("%sを入れます。\n", t.title)
		if err := t.install(ctx, tools, os.Stdout); err != nil {
			fmt.Printf("%sを入れられませんでした: %v\n", t.title, err)
			failed = append(failed, t.name)
			continue
		}
		addToolPlaces(tools.Path())
		if path, version, err := toolVersion(ctx, t.program()); err == nil {
			fmt.Printf("%sを入れました：%s（%s）\n", t.title, version, path)
		} else {
			fmt.Printf("%sを入れましたが、確かめられませんでした: %v\n", t.title, err)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%sを入れられませんでした", strings.Join(failed, "、"))
	}
	return nil
}

// startTools makes the tools lacia installs findable by the server and
// what it starts, and installs the missing ones when install-tools asks.
func (s *serveRun) startTools() {
	tools, err := disk.OpenTools(home.Dir(os.Getenv))
	if err != nil {
		slog.Warn("install-tools", "error", err)
		return
	}
	addToolPlaces(tools.Path())
	if !*s.c.on("install-tools") {
		tools.Close()
		return
	}
	go func() {
		defer tools.Close()
		installMissingTools(s.ctx, tools)
	}()
}

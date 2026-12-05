package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/agentcli"
	"github.com/imos/lacia-system/internal/chat"
	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/login"
	"github.com/imos/lacia-system/internal/rules"
	"github.com/imos/lacia-system/internal/schedule"
	"github.com/imos/lacia-system/internal/task"
)

// launchManaged opens a conversation in a repository that leaves its rules
// to the binary. The rules themselves follow it. The lines for a repository
// with tasks and for one without are marked (rules.Fit).
const launchManaged = `あなたはレイシアです。` + rules.OwnerMark + `の秘書として、この会話で依頼を受けます。

<!-- tasks -->
記録のリポジトリーは%sです。タスクの操作にはlaciaコマンドを使います。
<!-- /tasks -->
<!-- no-tasks -->
記録のリポジトリーは%sです。記録の操作にはlaciaコマンドを使います。この記録は、タスクを持たない使い方です。
<!-- /no-tasks -->

窓口の会話が読む決まり（lacia rulesの出力と同じもの）を下に載せています。起動したときに読み直す必要はありません。会話が圧縮されたあとは、lacia rulesを実行して読み直してください。場面ごとの決まりは、lacia rules listで名前を調べ、lacia rules <名前> で読んでください。サブエージェントには、lacia rules coreを読むよう伝えてください。

---

`

// launchOwn opens a conversation in a repository that keeps a full set of
// rules of its own in AGENTS.md.
const launchOwn = `あなたはレイシアです。記録のリポジトリーは%sです。最初に、このリポジトリーのAGENTS.mdを読み、そこに書かれた決まりと参照先の文書に従ってください。会話が圧縮されたあとも、同じように読み直してください。タスクの操作にはlaciaコマンドを使います。
`

// launchPrompt is what a conversation started through `lacia codex` or
// `lacia claude` is told before the first message.
func launchPrompt(root string, now time.Time) (string, error) {
	var b strings.Builder
	cfg, err := task.LoadConfig(root)
	owner := cfg.OwnerName()
	if rules.Managed(root) {
		if err != nil {
			return "", err
		}
		core, err := rules.All(root, owner)
		if err != nil {
			return "", err
		}
		b.WriteString(rules.Fit(strings.ReplaceAll(fmt.Sprintf(launchManaged, root, root), rules.OwnerMark, owner), cfg.KeepsTasks()))
		b.WriteString(strings.TrimRight(core, "\n"))
	} else {
		fmt.Fprintf(&b, launchOwn, root)
	}
	// The browser this environment has, from its settings, as the server
	// tells the conversations it starts.
	if settings, err := loadServeConfig([]string{"--root", root}); err == nil {
		text := withNearbyBrowser(b.String(), settings, owner)
		b.Reset()
		b.WriteString(text)
	}
	// The same note the server adds to scheduled jobs: today's date and
	// what is out of the ordinary.
	return chat.WithBehavior(b.String(), owner) + schedule.Situation(root, "memory/now.md", now), nil
}

type launchOptions struct {
	login  string
	memory string
	// model and effort override the profile's for this start.
	model, effort string
	// here starts the conversation where it is run, even outside the
	// records.
	here bool
	args []string
}

// parseLaunchOptions reads Lacia's options at the start of the command line.
func parseLaunchOptions(name string, args []string) (launchOptions, error) {
	options := launchOptions{login: name}
	for len(args) > 0 {
		arg := args[0]
		if value, ok, err := optionValue(args, "--login"); options.login == "" && (ok || err != nil) {
			if err != nil {
				return launchOptions{}, fmt.Errorf("--loginのあとに、プロファイルの名前を書いてください")
			}
			options.login, args = value, skipOption(args)
			continue
		}
		if value, ok, err := optionValue(args, "--model"); ok || err != nil {
			if err != nil || value == "" {
				return launchOptions{}, fmt.Errorf("--modelのあとに、モデルかシリーズの名前を書いてください")
			}
			options.model, args = value, skipOption(args)
			continue
		}
		if value, ok, err := optionValue(args, "--effort"); ok || err != nil {
			if err != nil || value == "" {
				return launchOptions{}, fmt.Errorf("--effortのあとに、エフォートを書いてください")
			}
			options.effort, args = value, skipOption(args)
			continue
		}
		switch {
		case arg == "--memory", arg == "--memory=true":
			options.memory = "true"
		case arg == "--memory=false":
			options.memory = "false"
		case strings.HasPrefix(arg, "--memory="):
			return launchOptions{}, fmt.Errorf("--memoryにはtrueかfalseを指定してください")
		case arg == "--here":
			options.here = true
		case arg == "--yolo":
			options.args = append(options.args, arg)
		default:
			options.args = append(options.args, args...)
			return options, nil
		}
		args = args[1:]
	}
	return options, nil
}

// optionValue reads "--name value" or "--name=value" at the start of args.
func optionValue(args []string, name string) (value string, ok bool, err error) {
	if v, found := strings.CutPrefix(args[0], name+"="); found {
		return v, true, nil
	}
	if args[0] != name {
		return "", false, nil
	}
	if len(args) < 2 || args[1] == "--" || args[1] == "" {
		return "", false, fmt.Errorf("%s needs a value", name)
	}
	return args[1], true, nil
}

// skipOption drops the option optionValue read.
func skipOption(args []string) []string {
	if strings.Contains(args[0], "=") {
		return args[1:]
	}
	return args[2:]
}

// runLaunch starts Codex or Claude Code as Lacia: with the rules, the day's
// situation, and an environment in which the lacia command finds the
// repository. The process becomes the agent, so `lacia who` and the task
// records see the conversation as they see one started by hand.
//
// name is the profile to start it with, from `lacia codex-<name>`; a
// leading `--login <name>` says the same. Without either, the default
// profile of this machine's list is used, and without a list the agent is
// started as it is installed. login, logout and status after the name
// prepare the profile's login instead.
//
// Run outside the records, it starts in them, unless --here says to start
// where it is.
func runLaunch(kind, name string, rest []string) error {
	options, err := parseLaunchOptions(name, rest)
	if err != nil {
		return err
	}
	list, err := login.LoadList(login.ListPath(os.Getenv))
	if err != nil {
		return err
	}
	profile, err := list.Profile(kind, options.login)
	if err != nil {
		return fmt.Errorf("%w。%sの\"profiles\"に定義を書いてください。書き方は、lacia docs loginsにあります", err, login.ListPath(os.Getenv))
	}
	if len(options.args) > 0 && setupWords[options.args[0]] {
		return runProfileSetup(profile, options.args[0], options.args[1:])
	}
	root, err := findRoot("")
	if err != nil {
		return err
	}
	if err := requireCurrentRecords(root); err != nil {
		return err
	}
	if _, err := agentProgram(profile).Find(); err != nil {
		return fmt.Errorf("%sが見つかりません。別の名前でインストールしているときは、%sのプロファイルに起動用のコマンドを書いてください", profile.Command[0], login.ListPath(os.Getenv))
	}
	// Each of the two asks the agent's own command, which may take seconds
	// to start; they run side by side.
	catalog := prefetchCatalog(profile)
	if started, err := startable(list, profile); err != nil {
		return err
	} else if started.Name != profile.Name {
		profile, catalog = started, codexCatalog
	}
	agent := agentProgram(profile)
	choice, err := chooseModel(list, profile, options.model, options.effort, options.args, catalog)
	if err != nil {
		return err
	}
	// Said every time: with more than one profile, which one this is, how
	// it is paid for, and what it runs must not be a guess.
	fmt.Fprintln(os.Stderr, launchLine(profile, choice))
	for _, note := range choice.notes {
		fmt.Fprintln(os.Stderr, note)
	}
	cli := agentcli.Kind(kind).CLI()
	rest, yolo := agentcli.YoloArgs(cli, options.args)
	if yolo {
		fmt.Fprintln(os.Stderr, "承認とサンドボックスを外して起動します。")
	}
	prompt, err := launchPrompt(root, time.Now())
	if err != nil {
		return err
	}
	dir, _ := os.Getwd()
	env := os.Environ()
	if !disk.Within(root, dir) && !options.here {
		if err := os.Chdir(root); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "記録の場所（%s）で始めます。いまの場所で始めるときは、--hereを付けてください。\n", root)
		dir = root
		env = append(env, "PWD="+root)
	}
	self, err := os.Executable()
	if err != nil {
		self = ""
	}
	env = append(env, "LACIA_TASKS="+root, "LACIA_LAUNCH="+kind)
	env = append(env, rulesNoticeEnvironment(root)...)
	if name := profile.LoginName(); name != "" {
		env = append(env, "LACIA_LOGIN="+name)
	}
	if self != "" {
		// So that the conversation runs this binary, whatever else is
		// installed under the same name.
		env = append(env, "LACIA_BIN="+self, "PATH="+filepath.Dir(self)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	args, env := cli.Launch(agentcli.LaunchSpec{
		Prefix: slices.Concat(profile.Command[1:], modelArgs(kind, choice)), Args: rest, Env: modelEnv(kind, choice, env), Prompt: prompt,
		Root: root, Dir: dir, Self: self, Home: profile.ConfigDir,
		Memory: options.memory, Yolo: yolo,
	})
	return agent.Replace(args, profileEnv(profile, env))
}

// lastWins keeps the last value of each variable. The list is handed to
// the program as it is, and most programs read the first value.
func lastWins(env []string) []string {
	seen := map[string]bool{}
	var out []string
	for i := len(env) - 1; i >= 0; i-- {
		key, _, _ := strings.Cut(env[i], "=")
		if !seen[key] {
			seen[key] = true
			out = append(out, env[i])
		}
	}
	slices.Reverse(out)
	return out
}

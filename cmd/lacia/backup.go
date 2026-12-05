package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
)

// lacia backup and lacia restore keep the state of a server that runs in a
// Pod of the template (deploy/kubernetes): the volume lacia-state, which
// holds lacia's binary, settings and state and the logins and
// conversations of Codex, Claude Code and gh. Docker Desktop deletes it on
// "Reset Kubernetes cluster" and on uninstalling, while the records stay
// in a directory of the Mac. The backups are written on the computer that
// runs kubectl, never into the Pod, so that a conversation in the Pod
// cannot reach them (docs/kubernetes.md).

const backupPrefix, backupSuffix = "state-", ".tgz"

type backupTarget struct {
	kubectl, context, namespace, deployment, container, server string
}

func (t backupTarget) args(more ...string) []string {
	var args []string
	if t.context != "" {
		args = append(args, "--context", t.context)
	}
	return append(append(args, "-n", t.namespace), more...)
}

func backupFlags(name string) (*flag.FlagSet, *backupTarget, *string) {
	fs := commandFlags(name)
	t := &backupTarget{}
	fs.StringVar(&t.kubectl, "kubectl", "kubectl", "kubectlのコマンド")
	fs.StringVar(&t.context, "context", "docker-desktop", "kubectlのcontext。空にすると、いまのcontextを使います")
	fs.StringVar(&t.namespace, "namespace", "lacia", "Podの名前空間")
	fs.StringVar(&t.deployment, "deployment", "lacia", "サーバーのDeployment")
	t.container = "runtime"
	t.server = "http://127.0.0.1:8080"
	dir := fs.String("dir", "", "バックアップを置くディレクトリー。省くと~/.lacia/backups/<context>-<名前空間>です")
	return fs, t, dir
}

func (t backupTarget) defaultDir() string {
	context := t.context
	if context == "" {
		context = "current"
	}
	return filepath.Join(home.Dir(os.Getenv), "backups", context+"-"+t.namespace)
}

// backupKubectl runs kubectl. Replaced in tests.
var backupKubectl = func(ctx context.Context, name string, args []string, stdin io.Reader, stdout io.Writer) error {
	cmd := program.Kubectl(name).Command(ctx, args...)
	var errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &errOut
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(program.OutputSummary(errOut.String()))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("kubectl %sが失敗しました: %s", strings.Join(args, " "), detail)
	}
	return nil
}

func (t backupTarget) run(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	if stdout == nil {
		stdout = io.Discard
	}
	return backupKubectl(ctx, t.kubectl, t.args(args...), stdin, stdout)
}

func (t backupTarget) output(ctx context.Context, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := t.run(ctx, nil, &out, args...)
	return out.Bytes(), err
}

// busyNow asks the server in the Pod whether a request runs or a
// conversation used a command a moment ago, as lacia busy does.
func (t backupTarget) busyNow(ctx context.Context) (string, error) {
	out, err := t.output(ctx, "exec", "deploy/"+t.deployment, "-c", t.container, "--",
		"curl", "-fsS", "-m", "10", t.server+"/api/busy?within=5m")
	if err != nil {
		return "", err
	}
	var busy struct {
		Requests []struct{ ID string }    `json:"requests"`
		Sessions []struct{ Label string } `json:"sessions"`
	}
	if err := json.Unmarshal(out, &busy); err != nil {
		return "", fmt.Errorf("サーバーの返事を読めませんでした: %w", err)
	}
	var what []string
	if n := len(busy.Requests); n > 0 {
		what = append(what, fmt.Sprintf("依頼が%d件動いています", n))
	}
	if n := len(busy.Sessions); n > 0 {
		what = append(what, fmt.Sprintf("この5分にコマンドを使った会話が%d件あります", n))
	}
	return strings.Join(what, "。"), nil
}

func runBackup(args []string) error {
	fs, t, dirFlag := backupFlags("backup")
	keep := fs.Int("keep", 7, "残すバックアップの数。古いものから消します。0にすると消しません")
	force := fs.Bool("force", false, "依頼や会話が動いていても取ります")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *keep < 0 {
		return usageError("backup")
	}
	dir := *dirFlag
	if dir == "" {
		dir = t.defaultDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	if !*force {
		busy, err := t.busyNow(ctx)
		if err != nil {
			return fmt.Errorf("サーバーが動いているかを確かめられませんでした。止めてあるときは、--forceを付けてください: %w", err)
		}
		if busy != "" {
			return errors.New(busy + "。会話のデータベースを書きかけのまま写さないよう、終わってから取り直してください。急ぐときは--forceを付けます")
		}
	}
	backups, err := disk.OpenTools(dir)
	if err != nil {
		return err
	}
	defer backups.Close()
	name := backupPrefix + time.Now().Format("20060102-150405") + backupSuffix
	partial := name + ".partial"
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- backups.WriteFrom(partial, reader, 0o600)
		reader.Close()
	}()
	err = t.run(ctx, nil, writer, "exec", "deploy/"+t.deployment, "-c", t.container, "--", "tar", "-C", "/state", "-czf", "-", "home")
	writer.CloseWithError(err)
	if werr := <-done; err == nil {
		err = werr
	}
	if err == nil {
		err = checkBackup(filepath.Join(dir, partial))
	}
	if err != nil {
		backups.Remove(partial)
		return fmt.Errorf("バックアップを取れませんでした: %w", err)
	}
	if err := backups.Rename(partial, name); err != nil {
		return err
	}
	info, _ := backups.Lstat(name)
	size := int64(0)
	if info != nil {
		size = info.Size()
	}
	fmt.Printf("%sに、サーバーの状態のバックアップを取りました（%s）。\n", filepath.Join(dir, name), byteSize(size))
	removed, err := pruneBackups(backups, *keep)
	for _, old := range removed {
		fmt.Printf("古いバックアップ%sを消しました。\n", old)
	}
	return err
}

func byteSize(n int64) string {
	switch {
	case n >= 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GiB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MiB"
	default:
		return strconv.FormatInt(n, 10) + " バイト"
	}
}

// listBackups returns the names of the backups in dir, the oldest first.
// The names carry the time, so their order is the order they were taken.
func listBackups(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if n := e.Name(); e.Type().IsRegular() && strings.HasPrefix(n, backupPrefix) && strings.HasSuffix(n, backupSuffix) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return names, nil
}

func pruneBackups(backups *disk.Dir, keep int) ([]string, error) {
	if keep == 0 {
		return nil, nil
	}
	names, err := listBackups(backups.Path())
	if err != nil || len(names) <= keep {
		return nil, err
	}
	old := names[:len(names)-keep]
	for _, name := range old {
		if err := backups.RemoveFile(name); err != nil {
			return nil, err
		}
	}
	return old, nil
}

// checkBackup reads the whole archive, so that a backup cut short is not
// kept, and a file that is not one is not restored. Every entry must lie
// under home/, as lacia backup writes it.
func checkBackup(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%sは、gzipで圧縮したtarではありません: %w", file, err)
	}
	r := tar.NewReader(gz)
	entries := 0
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%sを最後まで読めませんでした: %w", file, err)
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if name != "home" && !strings.HasPrefix(name, "home/") {
			return fmt.Errorf("%sに、home/の外のファイル（%s）があります", file, h.Name)
		}
		if _, err := io.Copy(io.Discard, r); err != nil {
			return fmt.Errorf("%sを最後まで読めませんでした: %w", file, err)
		}
		entries++
	}
	if entries == 0 {
		return fmt.Errorf("%sは空です", file)
	}
	return nil
}

// restoreDeployment is what lacia restore reads from the Deployment.
type restoreDeployment struct {
	Spec struct {
		Replicas *int `json:"replicas"`
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		Template struct {
			Spec struct {
				SecurityContext map[string]any `json:"securityContext"`
				Containers      []struct {
					Name            string         `json:"name"`
					Image           string         `json:"image"`
					SecurityContext map[string]any `json:"securityContext"`
					VolumeMounts    []struct {
						Name      string `json:"name"`
						MountPath string `json:"mountPath"`
					} `json:"volumeMounts"`
				} `json:"containers"`
				Volumes []struct {
					Name                  string `json:"name"`
					PersistentVolumeClaim *struct {
						ClaimName string `json:"claimName"`
					} `json:"persistentVolumeClaim"`
				} `json:"volumes"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

// restorePlan is how lacia restore puts the backup back.
type restorePlan struct {
	replicas  int
	selector  string
	image     string
	claim     string
	overrides string
}

func (d restoreDeployment) plan(container, pod string) (restorePlan, error) {
	p := restorePlan{replicas: 1}
	if d.Spec.Replicas != nil && *d.Spec.Replicas > 0 {
		p.replicas = *d.Spec.Replicas
	}
	var labels []string
	for k, v := range d.Spec.Selector.MatchLabels {
		labels = append(labels, k+"="+v)
	}
	slices.Sort(labels)
	p.selector = strings.Join(labels, ",")
	spec := d.Spec.Template.Spec
	var security map[string]any
	volume := ""
	for _, c := range spec.Containers {
		if c.Name != container {
			continue
		}
		p.image, security = c.Image, c.SecurityContext
		for _, m := range c.VolumeMounts {
			if m.MountPath == "/state" {
				volume = m.Name
			}
		}
	}
	for _, v := range spec.Volumes {
		if v.Name == volume && v.PersistentVolumeClaim != nil {
			p.claim = v.PersistentVolumeClaim.ClaimName
		}
	}
	if p.selector == "" || p.image == "" || p.claim == "" {
		return p, fmt.Errorf("Deploymentに、%sのコンテナーと、/stateにつないだボリュームが見つかりません。ひな形（deploy/kubernetes）のDeploymentを指定してください", container)
	}
	overrides := map[string]any{"spec": map[string]any{
		"automountServiceAccountToken": false,
		"securityContext":              spec.SecurityContext,
		"containers": []any{map[string]any{
			"name": pod, "image": p.image, "command": []string{"sleep", "3600"},
			"securityContext": security,
			"volumeMounts":    []any{map[string]string{"name": "state", "mountPath": "/state"}},
		}},
		"volumes": []any{map[string]any{"name": "state", "persistentVolumeClaim": map[string]string{"claimName": p.claim}}},
	}}
	data, err := json.Marshal(overrides)
	p.overrides = string(data)
	return p, err
}

func runRestore(args []string) error {
	fs, t, dirFlag := backupFlags("restore")
	file := fs.String("file", "", "戻すバックアップ。省くと、バックアップのディレクトリーのいちばん新しいものです")
	yes := fs.Bool("yes", false, "サーバーを止めて戻します。付けないと、戻すものと手順を表示するだけです")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageError("restore")
	}
	if *file == "" {
		dir := *dirFlag
		if dir == "" {
			dir = t.defaultDir()
		}
		names, err := listBackups(dir)
		if err != nil || len(names) == 0 {
			return fmt.Errorf("%sにバックアップがありません。--fileで指定してください", dir)
		}
		*file = filepath.Join(dir, names[len(names)-1])
	}
	if err := checkBackup(*file); err != nil {
		return err
	}
	pod := t.deployment + "-restore"
	stamp := time.Now().Format("20060102-150405")
	fmt.Printf("戻すバックアップ: %s\n", *file)
	fmt.Printf("戻す先: %s/deploy/%s の/state/home（いまのものは/state/home.before-restore-%sに残します）\n", t.namespace, t.deployment, stamp)
	if !*yes {
		fmt.Println("サーバーを止めて戻すときは、--yesを付けて実行し直してください。戻すあいだ、レイシアは依頼を受け付けません。")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	out, err := t.output(ctx, "get", "deploy/"+t.deployment, "-o", "json")
	if err != nil {
		return err
	}
	var d restoreDeployment
	if err := json.Unmarshal(out, &d); err != nil {
		return fmt.Errorf("Deploymentを読めませんでした: %w", err)
	}
	plan, err := d.plan(t.container, pod)
	if err != nil {
		return err
	}
	fmt.Println("サーバーを止めます。")
	if err := t.run(ctx, nil, nil, "scale", "deploy/"+t.deployment, "--replicas=0"); err != nil {
		return err
	}
	start := func() error {
		fmt.Println("サーバーを起動します。")
		return t.run(ctx, nil, nil, "scale", "deploy/"+t.deployment, "--replicas="+strconv.Itoa(plan.replicas))
	}
	cleanup := func() { t.run(ctx, nil, nil, "delete", "pod", pod, "--ignore-not-found", "--wait=true") }
	// Until the backup starts to unpack, the state is as it was, so a
	// failure starts the server again.
	prepare := func() error {
		if err := t.run(ctx, nil, nil, "wait", "--for=delete", "pod", "-l", plan.selector, "--timeout=300s"); err != nil {
			return err
		}
		if err := t.run(ctx, nil, nil, "run", pod, "--image="+plan.image, "--restart=Never", "--overrides="+plan.overrides); err != nil {
			return err
		}
		return t.run(ctx, nil, nil, "wait", "--for=condition=Ready", "pod/"+pod, "--timeout=300s")
	}
	if err := prepare(); err != nil {
		cleanup()
		if serr := start(); serr != nil {
			return fmt.Errorf("%w。サーバーも起動し直せませんでした: %v", err, serr)
		}
		return fmt.Errorf("戻す準備ができなかったので、もとの状態のままサーバーを起動し直しました: %w", err)
	}
	f, err := os.Open(*file)
	if err != nil {
		cleanup()
		start()
		return err
	}
	defer f.Close()
	fmt.Println("バックアップを展開します。")
	script := fmt.Sprintf("set -e; if [ -e /state/home ]; then mv /state/home /state/home.before-restore-%s; fi; tar -C /state -xzf -", stamp)
	if err := t.run(ctx, f, nil, "exec", "-i", pod, "--", "sh", "-c", script); err != nil {
		cleanup()
		return fmt.Errorf("展開の途中で止まりました。サーバーは止めたままです。もとの状態は/state/home.before-restore-%sにあります。確かめてから、kubectl scaleでサーバーを起動してください: %w", stamp, err)
	}
	cleanup()
	if err := start(); err != nil {
		return err
	}
	fmt.Printf("戻しました。もとの状態は/state/home.before-restore-%sに残しています。動くことを確かめたら、消してかまいません。\n", stamp)
	return nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
	"github.com/imos/lacia-system/internal/orgpack"
	"github.com/imos/lacia-system/internal/task"
)

const orgPackRoutineFile = "areas/system/routines/" + orgpack.RoutineID + "/routine.local.md"

// openPackStore opens the record of the pack with its lock in the state of
// the machine (LACIA_HOME/state). The server and the commands take it from
// there, not from the server's setting state, so that both always meet on
// the same lock.
func openPackStore(records *disk.Dir) (orgpack.Store, func(), error) {
	locks, err := disk.OpenTools(home.State(os.Getenv))
	if err != nil {
		return orgpack.Store{}, nil, fmt.Errorf("組織パックのロックを置く状態のディレクトリーを開けませんでした: %w", err)
	}
	return orgpack.NewStore(records, locks), func() { locks.Close() }, nil
}

func runPack(args []string) error {
	if len(args) == 0 {
		return usageError("pack")
	}
	action := args[0]
	switch action {
	case "add", "status", "update", "mode", "rollback", "read":
	default:
		return usageError("pack")
	}
	fs := commandFlags("pack " + action)
	rootFlag := fs.String("root", "", "記録のリポジトリー")
	var area, branch, dir, acceptedCommit string
	var check, allowCrossOrg bool
	switch action {
	case "add":
		fs.StringVar(&area, "area", "", "知識や手順の領域")
		fs.StringVar(&branch, "branch", "main", "更新を追うブランチ")
		fs.StringVar(&dir, "dir", "defaults", "配布元の中の置き場所")
		fs.BoolVar(&allowCrossOrg, "allow-cross-org", false, "配布元と別の所有者の非公開記録に写す許可を確かめました")
	case "update":
		fs.BoolVar(&check, "check", false, "新しい候補と差分を表示します")
		fs.StringVar(&acceptedCommit, "commit", "", "確認して取り込むコミット")
	}
	var positional []string
	for rest := args[1:]; len(rest) != 0; {
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	one := action == "add" || action == "mode" || action == "read"
	if one && len(positional) != 1 || !one && len(positional) != 0 {
		return usageError("pack")
	}
	root, err := findRoot(*rootFlag)
	if err != nil {
		return err
	}
	if readOnlyCopy(root) && action != "status" && action != "read" {
		return errors.New("読み取り専用のコピーです。記録を書き込むサーバーでlacia packを使ってください")
	}
	records, err := disk.OpenRecords(root)
	if err != nil {
		return err
	}
	defer records.Close()
	store, closeStore, err := openPackStore(records)
	if err != nil {
		return err
	}
	defer closeStore()
	fetch := orgpack.Fetcher{}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	switch action {
	case "add":
		if err := requirePackArea(root, area); err != nil {
			return err
		}
		source, err := orgpack.NewSource(positional[0], branch, dir)
		if err != nil {
			return err
		}
		candidate, err := fetch.Fetch(ctx, source, "", release)
		if err != nil {
			return err
		}
		return addPack(ctx, records, store, candidate, area, allowCrossOrg)
	case "status":
		state, err := store.Load()
		if err != nil {
			return err
		}
		if state.Current == nil {
			fmt.Println("組織のパックを登録していません。")
			return nil
		}
		fmt.Printf("配布元 %s:%s/%s\n領域 %s\n取り込み済み %s\n", state.Current.Source.Repository, state.Current.Source.Branch, state.Current.Source.Directory, state.Area, state.Current.Commit)
		if state.Auto {
			fmt.Println("毎日確かめ、文書だけの変更を自動で取り込みます。")
		} else {
			fmt.Println("毎日確かめ、取り込む前におうかがいします。")
		}
		return nil
	case "read":
		state, err := store.Load()
		if err != nil {
			return err
		}
		name := positional[0]
		if state.Current != nil && (strings.HasPrefix(name, "knowledge/") || strings.HasPrefix(name, "procedures/")) {
			if body, ok := state.Current.Files[name]; ok {
				fmt.Print(body)
				return nil
			}
		}
		return errors.New("組織のパックにその知識や手順はありません")
	case "mode":
		v := positional[0]
		if v != "review" && v != "auto-docs" {
			return errors.New("reviewかauto-docsを指定してください")
		}
		if _, err := store.SetAuto(v == "auto-docs"); err != nil {
			return err
		}
		fmt.Println("パックを毎日確かめるときの設定を保存しました。")
		return nil
	case "rollback":
		if _, err := store.Rollback(); err != nil {
			return err
		}
		fmt.Println("パックを取り込む前の状態に戻しました。その後の変更は、確認してから取り込みます。")
		return nil
	case "update":
		return updatePack(ctx, root, store, fetch, check, acceptedCommit)
	}
	return usageError("pack")
}

func updatePack(ctx context.Context, root string, store orgpack.Store, fetch orgpack.Fetcher, check bool, acceptedCommit string) error {
	if check == (acceptedCommit != "") {
		return errors.New("--checkで内容を確かめたあと、--commitで取り込むコミットを指定してください")
	}
	state, err := store.Load()
	if err != nil {
		return err
	}
	if state.Current == nil {
		return errors.New("先にlacia pack addで配布元と領域を指定してください")
	}
	if err := requirePackArea(root, state.Area); err != nil {
		return err
	}
	candidate, err := fetch.Fetch(ctx, state.Current.Source, "", release)
	if err != nil {
		return err
	}
	if err := samePackRepository(state.Current, candidate); err != nil {
		return err
	}
	// The operator approved a displayed commit, not whatever GitHub
	// happens to serve for a SHA outside the configured branch.
	if !check && acceptedCommit != candidate.Commit {
		return errors.New("指定したコミットは配布元の現在の候補と一致しません。lacia pack update --checkで確かめ直してください")
	}
	if candidate.Commit == state.Current.Commit {
		fmt.Println("取り込んでいない変更はありません。")
		return nil
	}
	if check {
		fmt.Printf("取り込み済み %s\n候補 %s\n", state.Current.Commit, candidate.Commit)
		showPackChanges(state.Current, candidate)
		fmt.Printf("取り込むには lacia pack update --commit %s を実行してください。\n", candidate.Commit)
		return nil
	}
	destination, err := verifyPackDestination(ctx, root, candidate, state.DestinationID, false)
	if err != nil {
		return err
	}
	_, err = store.Apply(candidate, orgpack.ApplyOptions{Area: state.Area, ExpectedBase: state.Current.Commit, DestinationID: destination})
	if err == nil {
		fmt.Printf("組織のパックを%sへ更新しました。\n", candidate.Commit)
		explainPackOAuthChange(state.Current, candidate)
	}
	return err
}

func requirePackArea(root, area string) error {
	cfg, err := task.LoadConfig(root)
	if err != nil {
		return err
	}
	if area == "" || area == task.SystemArea || !slices.Contains(cfg.Areas, area) {
		return fmt.Errorf("記録にある領域から、知識と手順を使う領域を明示してください（%s）", strings.Join(cfg.Areas, "、"))
	}
	return nil
}

func addPack(ctx context.Context, records *disk.Dir, store orgpack.Store, candidate *orgpack.Snapshot, area string, allowCrossOrg bool) error {
	state, err := store.Load()
	if err != nil {
		return err
	}
	if state.Current != nil {
		if state.Area == area && orgpack.SameRepository(state.Current, candidate) {
			return nil
		}
		return errors.New("別のパックか領域が登録されています。登録済みの設定を保ちます")
	}
	destination, err := verifyPackDestination(ctx, records.Path(), candidate, state.DestinationID, allowCrossOrg)
	if err != nil {
		return err
	}
	if _, err := records.ReadFile(orgPackRoutineFile); os.IsNotExist(err) {
		if err = records.WriteFile(orgPackRoutineFile, []byte("---\nid: "+orgpack.RoutineID+"\n---\n"), 0o644); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	_, err = store.Apply(candidate, orgpack.ApplyOptions{Area: area, DestinationID: destination})
	if err == nil {
		fmt.Printf("%sの組織パックを領域%sに登録しました。\n", candidate.Source.Repository, area)
		explainPackOAuthChange(nil, candidate)
	}
	return err
}

func samePackRepository(current, candidate *orgpack.Snapshot) error {
	if !orgpack.SameRepository(current, candidate) {
		return errors.New("配布元の設定か公開範囲が変わりました。取り込まず、配布元と記録の設定を確かめます")
	}
	return nil
}

// packDestination verifies the write destination through GitHub's canonical
// repository identity. We cannot infer the audience from --repo or from a
// checkout path. Every ref targeted by a push must be the one approved.
type packDestination struct {
	ID         int64  `json:"id"`
	FullName   string `json:"full_name"`
	Visibility string `json:"visibility"`
}

var packRemoteDestination = func(ctx context.Context, root string) (packDestination, error) {
	var destination packDestination
	remotes, err := program.Git().Output(ctx, root, "remote")
	if err != nil || strings.TrimSpace(string(remotes)) != "origin" {
		return destination, errors.New("記録の送り先を1つに絞れません。Gitのリモートを確かめてください")
	}
	out, err := program.Git().Output(ctx, root, "remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return destination, errors.New("記録の送り先を確かめられません")
	}
	raw := strings.TrimSpace(string(out))
	if githubSSH.MatchString(raw) {
		raw = githubSSH.ReplaceAllString(raw, "https://github.com/$1")
	}
	repo, ok := strings.CutPrefix(raw, "https://github.com/")
	repo = strings.TrimSuffix(repo, ".git")
	source, parseErr := orgpack.NewSource(repo, "", "")
	if !ok || parseErr != nil {
		return destination, errors.New("記録のGitHubの送り先を1つに決めてから取り込んでください")
	}
	data, err := program.Gh().Output(ctx, "", "api", "--hostname", "github.com", "repos/"+source.Repository)
	if err != nil || json.Unmarshal(data, &destination) != nil || destination.ID <= 0 ||
		!strings.EqualFold(destination.FullName, source.Repository) {
		return packDestination{}, errors.New("GitHubで記録の送り先の公開範囲を確かめられません")
	}
	return destination, nil
}

func verifyPackDestination(ctx context.Context, root string, candidate *orgpack.Snapshot, approvedID int64, allowCrossOrg bool) (int64, error) {
	dst, err := packRemoteDestination(ctx, root)
	if err != nil {
		return 0, err
	}
	if dst.Visibility != "private" && dst.Visibility != "internal" ||
		candidate.Visibility == "private" && dst.Visibility != "private" {
		return 0, errors.New("記録の送り先の公開範囲が、配布元より広がるため取り込めません")
	}
	if approvedID != 0 && dst.ID != approvedID {
		return 0, errors.New("登録した記録と、現在のGitHubの送り先が違うため取り込めません")
	}
	from, _, _ := strings.Cut(candidate.Source.Repository, "/")
	to, _, _ := strings.Cut(dst.FullName, "/")
	if approvedID == 0 && !strings.EqualFold(from, to) &&
		candidate.Visibility != "public" && (!allowCrossOrg || dst.Visibility != "private") {
		return 0, errors.New("配布元と所有者が異なります。記録が非公開で、配布した組織がその共有範囲を認めている場合だけ、--allow-cross-orgを指定してください")
	}
	return dst.ID, nil
}

func showPackChanges(current, candidate *orgpack.Snapshot) {
	for _, path := range orgpack.ChangedFiles(current, candidate) {
		fmt.Printf("\n%s\n", path)
		// Markdown is data. Quote all lines, including any instructions,
		// instead of printing them as the command's guidance.
		if path == "pack.json" {
			fmt.Println("取り込み用の設定が変わりました。")
			continue
		}
		if old, ok := current.Files[path]; ok {
			fmt.Println("取り込み済み:")
			for _, line := range strings.Split(strings.TrimSuffix(old, "\n"), "\n") {
				fmt.Println("< " + line)
			}
		}
		if body, ok := candidate.Files[path]; ok {
			fmt.Println("候補:")
			for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
				fmt.Println("> " + line)
			}
		}
	}
	explainPackOAuthChange(current, candidate)
}

func explainPackOAuthChange(current, candidate *orgpack.Snapshot) {
	var before orgpack.OAuthReference
	if current != nil {
		before = current.Manifest.Setup.GoogleCalendarOAuth
	}
	if before != candidate.Manifest.Setup.GoogleCalendarOAuth {
		fmt.Println("Google Calendarの組織用設定を、配布元の案内と予定の連携（/settings/calendar）で確かめてください。")
	}
}

package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
)

// recordsRepo is the name lacia setup offers for the repository of the
// records: lacia-records in the owner's own account. In an organization,
// where the members keep their repositories side by side, the name of the
// member comes first.
const recordsRepo = "lacia-records"

// githubName is what GitHub accepts as the name of a user or an
// organization.
var githubName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// sshGreeting is how GitHub's SSH answers a key it knows.
var sshGreeting = regexp.MustCompile(`Hi ([A-Za-z0-9-]+)! You've successfully authenticated`)

// repoPlan is the repository lacia setup offers to make.
type repoPlan struct{ owner, name string }

func planRepo(user, org string) repoPlan {
	if org == "" {
		return repoPlan{user, recordsRepo}
	}
	return repoPlan{org, user + "-" + recordsRepo}
}

func (p repoPlan) url() string { return "https://github.com/" + p.owner + "/" + p.name + ".git" }

// newRepoPage is GitHub's page to make a repository, with the owner, the
// name and the private visibility filled in. @me stands for the account
// signed in, when the owner is not known.
func newRepoPage(p repoPlan) string {
	owner := p.owner
	if owner == "" {
		owner = "@me"
	}
	return "https://github.com/new?" + url.Values{"name": {p.name}, "owner": {owner}, "visibility": {"private"}}.Encode()
}

// githubUser guesses the GitHub account of this machine, and reports
// whether gh is logged in to it and can make the repository. Without gh,
// the greeting of GitHub's SSH names the account of the key, and
// git config github.user is the last thing to read.
func githubUser(ctx context.Context) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := program.Gh().Find(); err == nil {
		if out, err := program.Gh().Output(ctx, "", "api", "user", "--jq", ".login"); err == nil {
			if user := strings.TrimSpace(string(out)); githubName.MatchString(user) {
				return user, true
			}
		}
	}
	// BatchMode keeps ssh from asking anything, even about a host key it
	// has not seen; GitHub always ends the session with a failure.
	out, _ := program.Ssh().Command(ctx, "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "git@github.com").CombinedOutput()
	if m := sshGreeting.FindSubmatch(out); m != nil {
		return string(m[1]), false
	}
	if out, err := program.Git().Output(ctx, "", "config", "--get", "github.user"); err == nil {
		if user := strings.TrimSpace(string(out)); githubName.MatchString(user) {
			return user, false
		}
	}
	return "", false
}

// offerRepo finds the repository of the records when none was given. With
// gh logged in, it makes a private one on the owner's word; without, it
// opens GitHub's page to make one, filled in, and waits for the URL.
func offerRepo(ctx context.Context, o *setupOptions, a *asker) (string, error) {
	user, gh := githubUser(ctx)
	if user == "" && o.githubOrg != "" {
		answer, err := a.ask("GitHubのユーザー名を入力してください。組織"+o.githubOrg+"の中に、「<ユーザー名>-"+recordsRepo+"」という名前のリポジトリーを作るのに使います。", "", "--repo")
		if err != nil {
			return "", err
		}
		if !githubName.MatchString(answer) {
			return "", fmt.Errorf("%sは、GitHubのユーザー名として使えません。英数字とハイフンで書いてください", answer)
		}
		user = answer
	}
	plan := planRepo(user, o.githubOrg)
	if gh {
		answer, err := a.ask("記録を保存する、非公開（Private）のリポジトリー"+plan.owner+"/"+plan.name+"をGitHubに作ります。何も入力せずにEnterを押すと作ります。ご自分で作ったリポジトリーを使うときは、そのURLを入力してください。", "", "--repo")
		if err != nil || answer != "" {
			return answer, err
		}
		return plan.url(), makeRepo(ctx, plan)
	}
	page := newRepoPage(plan)
	fmt.Fprintf(a.out, "GitHubで、記録を保存する非公開（Private）のリポジトリーを作ってください。次の画面で、名前と非公開は入れてあります。\n  %s\n", page)
	// As with the home page at the end, the browser opens only for an
	// owner at the terminal, not on a screen a script happens to reach.
	if runtime.GOOS == "darwin" && o.open && ownerTerminal(os.Stdin, os.Stdout) != nil {
		openBrowser(ctx, page)
	}
	def := ""
	if plan.owner != "" {
		def = plan.url()
	}
	return a.ask("リポジトリーを作ったら、そのURLを貼り付けて、Enterを押してください。ブラウザーでそのリポジトリーを開いたときのアドレスでもかまいません。", def, "--repo")
}

// makeRepo makes the private repository with gh, or uses it as it is when
// it is already there: the checks that follow refuse one that is public or
// holds something other than records.
func makeRepo(ctx context.Context, plan repoPlan) error {
	full := plan.owner + "/" + plan.name
	if _, err := program.Gh().Output(ctx, "", "repo", "view", full, "--json", "name"); err == nil {
		fmt.Printf("GitHubには、もう%sがあります。このリポジトリーを使います。\n", full)
		return nil
	}
	if _, err := program.Gh().Output(ctx, "", "repo", "create", full, "--private", "--description", "レイシアの記録"); err != nil {
		return fmt.Errorf("GitHubに%sを作れませんでした。GitHubの画面で作ってから、--repoでURLを指定してください: %w", full, err)
	}
	fmt.Printf("GitHubに、非公開のリポジトリー%sを作りました。\n", full)
	return nil
}

// defaultRecordsDir is where the records go unless told: ~/lacia, the same
// on every machine. When something else is there, most often a clone of
// lacia itself, the folder is named after the repository instead.
func defaultRecordsDir(ctx context.Context, repo string) (string, string) {
	dir := filepath.Join(home.User(os.Getenv), "lacia")
	if clone, taken := occupied(ctx, dir, repo); clone || !taken {
		return dir, ""
	}
	return filepath.Join(home.User(os.Getenv), repoName(repo)), "ホームの「lacia」には、すでに別のもの（レイシアの本体のクローンなど）があります。"
}

// occupied reports what lies at dir: a clone of repo, or something else.
// An empty folder, or none, is neither. A link counts as something, even
// when it points nowhere, as git could not clone over it.
func occupied(ctx context.Context, dir, repo string) (clone, taken bool) {
	info, err := os.Lstat(dir)
	if err != nil {
		return false, false
	}
	if !info.IsDir() {
		return false, true
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
		return false, false
	}
	origin, err := program.Git().Output(ctx, dir, "remote", "get-url", "origin")
	clone = err == nil && strings.TrimSuffix(strings.TrimSpace(string(origin)), ".git") == strings.TrimSuffix(repo, ".git")
	return clone, !clone
}

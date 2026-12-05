package orgpack

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

const (
	apiTimeout      = 90 * time.Second
	maxTreeEntries  = 1024
	maxTreeRequests = 120
)

// Fetcher works with the GitHub CLI login of the process doing the fetch.
type Fetcher struct {
	get func(context.Context, string, any) error
}

func (f Fetcher) Fetch(ctx context.Context, source Source, commit, version string) (*Snapshot, error) {
	if err := source.validate(); err != nil {
		return nil, err
	}
	if commit != "" && !commitPattern.MatchString(commit) {
		return nil, errors.New("組織パックのコミットを完全なコミットIDで指定してください")
	}
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	snapshot := &Snapshot{Source: source, Commit: commit, Files: make(map[string]string)}
	if err := f.resolve(ctx, snapshot); err != nil {
		return nil, err
	}
	tree, err := f.packTree(ctx, snapshot)
	if err != nil {
		return nil, err
	}
	if err := f.readPack(ctx, snapshot, tree, version); err != nil {
		return nil, err
	}
	if err := snapshot.validate(); err != nil {
		return nil, err
	}
	return snapshot, nil
}

func (f Fetcher) resolve(ctx context.Context, snapshot *Snapshot) error {
	base := endpoint(snapshot.Source)
	var repo struct {
		ID         int64  `json:"id"`
		Visibility string `json:"visibility"`
		FullName   string `json:"full_name"`
	}
	if err := f.api(ctx, base, &repo); err != nil {
		return err
	}
	if repo.ID <= 0 || !validVisibility(repo.Visibility) {
		return errors.New("GitHub の応答から組織パックの取得元を確認できません")
	}
	// GitHub answers for a repository's old name after a rename. Follow it
	// within the same owner, and read the rest under the new name.
	if name := strings.ToLower(repo.FullName); name != snapshot.Source.Repository {
		renamed := snapshot.Source
		renamed.Repository = name
		if !sameOwner(snapshot.Source.Repository, name) || renamed.validate() != nil {
			return errors.New("GitHub の応答から組織パックの取得元を確認できません")
		}
		snapshot.Source = renamed
		base = endpoint(renamed)
	}
	snapshot.RepositoryID, snapshot.Visibility = repo.ID, repo.Visibility
	if snapshot.Commit != "" {
		return nil
	}

	var ref struct {
		Ref    string `json:"ref"`
		Object struct {
			SHA  string `json:"sha"`
			Type string `json:"type"`
		} `json:"object"`
	}
	refName := "heads/" + snapshot.Source.Branch
	if err := f.api(ctx, base+"/git/ref/"+refName, &ref); err != nil {
		return err
	}
	if ref.Ref != "refs/"+refName || ref.Object.Type != "commit" || !commitPattern.MatchString(ref.Object.SHA) {
		return errors.New("GitHub の応答から組織パックのブランチを確認できません")
	}
	snapshot.Commit = ref.Object.SHA
	return nil
}

type treeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	Size int    `json:"size"`
	SHA  string `json:"sha"`
}

type treeReader struct {
	root      string
	fetcher   Fetcher
	base      string
	remaining int
}

func (f Fetcher) packTree(ctx context.Context, snapshot *Snapshot) (treeReader, error) {
	base := endpoint(snapshot.Source)
	reader := treeReader{fetcher: f, base: base, remaining: maxTreeRequests}
	var commit struct {
		SHA  string `json:"sha"`
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := f.api(ctx, base+"/git/commits/"+snapshot.Commit, &commit); err != nil {
		return reader, err
	}
	if commit.SHA != snapshot.Commit || !commitPattern.MatchString(commit.Tree.SHA) {
		return reader, errors.New("GitHub の応答から固定した組織パックのコミットを確認できません")
	}
	reader.root = commit.Tree.SHA
	return reader, nil
}

func (r *treeReader) entries(ctx context.Context, sha string) ([]treeEntry, error) {
	if r.remaining == 0 || !commitPattern.MatchString(sha) {
		return nil, errors.New("組織パックのディレクトリーを取得できません")
	}
	r.remaining--
	var tree struct {
		SHA       string      `json:"sha"`
		Entries   []treeEntry `json:"tree"`
		Truncated bool        `json:"truncated"`
	}
	if err := r.fetcher.api(ctx, r.base+"/git/trees/"+sha, &tree); err != nil {
		return nil, err
	}
	if tree.SHA != sha || tree.Truncated || len(tree.Entries) > maxTreeEntries {
		return nil, errors.New("GitHub の応答から組織パックのディレクトリー全体を確認できません")
	}
	return tree.Entries, nil
}

func (r *treeReader) directory(ctx context.Context, sha, location string) ([]treeEntry, error) {
	entries, err := r.entries(ctx, sha)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(location, "/") {
		var child string
		for _, entry := range entries {
			if entry.Path != part {
				continue
			}
			if entry.Mode != "040000" || entry.Type != "tree" {
				return nil, errors.New("組織パックの置き場所には通常のディレクトリーを指定してください")
			}
			child = entry.SHA
			break
		}
		if child == "" {
			return nil, fmt.Errorf("固定したコミットに組織パックのディレクトリー %q がありません", location)
		}
		entries, err = r.entries(ctx, child)
		if err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (f Fetcher) readPack(ctx context.Context, snapshot *Snapshot, tree treeReader, version string) error {
	entries, err := tree.directory(ctx, tree.root, snapshot.Source.Directory)
	if err != nil {
		return err
	}
	files := make(map[string]treeEntry)
	if err := tree.files(ctx, entries, "", files); err != nil {
		return err
	}
	manifest, ok := files[manifestPath]
	if !ok {
		return errors.New("組織パックに pack.json がありません")
	}
	data, err := f.blob(ctx, tree.base, manifest)
	if err != nil {
		return err
	}
	if err := decodeStrict(data, &snapshot.Manifest); err != nil {
		return fmt.Errorf("組織パックの pack.json を読めません。%w", err)
	}
	if err := snapshot.Manifest.validate(); err != nil {
		return err
	}
	if err := checkVersion(snapshot.Manifest.Requires, version); err != nil {
		return err
	}
	for name, entry := range files {
		if name == manifestPath {
			continue
		}
		data, err := f.blob(ctx, tree.base, entry)
		if err != nil {
			return err
		}
		snapshot.Files[name] = string(data)
	}
	return nil
}

func (r *treeReader) files(ctx context.Context, entries []treeEntry, prefix string, files map[string]treeEntry) error {
	if len(entries) > maxFiles+1 {
		return errors.New("組織パックの項目が多すぎます")
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := prefix + entry.Path
		key := strings.ToLower(entry.Path)
		if !validPath(name) || strings.Contains(entry.Path, "/") || seen[key] || !commitPattern.MatchString(entry.SHA) {
			return fmt.Errorf("組織パックの項目 %q の名前または種類を確認できません", name)
		}
		seen[key] = true
		if entry.Type == "tree" && entry.Mode == "040000" && documentDirectory(name) {
			children, err := r.entries(ctx, entry.SHA)
			if err != nil {
				return err
			}
			if err := r.files(ctx, children, name+"/", files); err != nil {
				return err
			}
			continue
		}
		if err := includeFile(name, entry, files); err != nil {
			return err
		}
	}
	return nil
}

func documentDirectory(name string) bool {
	return name == "rules" || name == "knowledge" || strings.HasPrefix(name, "knowledge/") ||
		name == "procedures" || strings.HasPrefix(name, "procedures/")
}

func includeFile(name string, entry treeEntry, files map[string]treeEntry) error {
	validSize := entry.Size >= 0 && entry.Size <= maxDocumentBytes
	if name == manifestPath {
		validSize = entry.Size > 0 && entry.Size <= maxManifestBytes
	}
	if entry.Mode != "100644" || entry.Type != "blob" || name != manifestPath && !documentPath(name) || !validSize {
		return fmt.Errorf("組織パックの項目 %q は取り込める文書ではありません", name)
	}
	if len(files) >= maxFiles+1 {
		return errors.New("組織パックの文書が多すぎます")
	}
	total := entry.Size
	for _, present := range files {
		total += present.Size
	}
	if total > maxPackBytes {
		return errors.New("組織パックの文書が大きすぎます")
	}
	files[name] = entry
	return nil
}

func (f Fetcher) blob(ctx context.Context, base string, entry treeEntry) ([]byte, error) {
	var blob struct {
		SHA      string `json:"sha"`
		Size     int    `json:"size"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := f.api(ctx, base+"/git/blobs/"+entry.SHA, &blob); err != nil {
		return nil, err
	}
	if blob.SHA != entry.SHA || blob.Size != entry.Size || blob.Encoding != "base64" ||
		len(blob.Content) > base64.StdEncoding.EncodedLen(entry.Size)+entry.Size/16+4 {
		return nil, errors.New("GitHub の応答から固定した組織パックの文書を確認できません")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(blob.Content)
	if err != nil || len(data) != entry.Size || gitBlobSHA(data) != entry.SHA {
		return nil, errors.New("取得した組織パックの文書が固定したコミットと一致しません")
	}
	return data, nil
}

// GitHub Git objects use this format to identify a blob.
func gitBlobSHA(data []byte) string {
	sum := sha1.New()
	fmt.Fprintf(sum, "blob %d%c", len(data), 0)
	sum.Write(data)
	return fmt.Sprintf("%x", sum.Sum(nil))
}

func (f Fetcher) FastForward(ctx context.Context, source Source, base, head string) (bool, error) {
	if err := source.validate(); err != nil {
		return false, err
	}
	if !commitPattern.MatchString(base) || !commitPattern.MatchString(head) {
		return false, errors.New("組織パックの差分には完全なコミットIDを指定してください")
	}
	if base == head {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	var comparison struct {
		Status    string `json:"status"`
		MergeBase struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
	}
	err := f.api(ctx, endpoint(source)+"/compare/"+base+"..."+head+"?per_page=1&page=1", &comparison)
	return err == nil && comparison.Status == "ahead" && comparison.MergeBase.SHA == base, err
}

func validVisibility(visibility string) bool {
	return visibility == "private" || visibility == "internal" || visibility == "public"
}

func endpoint(source Source) string {
	return "repos/" + source.Repository
}

func (f Fetcher) api(ctx context.Context, path string, target any) error {
	if f.get != nil {
		return f.get(ctx, path, target)
	}
	command := program.Gh().Command(ctx, "api", "--hostname", "github.com", "--method", "GET", path)
	var output boundedOutput
	command.Stdout = &output
	// gh or a credential helper may print secrets. Keep its output out of records.
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("組織パックの GitHub リクエストを続けられません。%w", ctx.Err())
		}
		return fmt.Errorf("組織パックの GitHub リクエストに失敗しました（%s）。GitHub CLI のログインと読み取り権限を確かめてください", path)
	}
	if err := json.Unmarshal(output.buffer.Bytes(), target); err != nil {
		return errors.New("GitHub の応答の形式を確認できません")
	}
	return nil
}

type boundedOutput struct{ buffer bytes.Buffer }

func (o *boundedOutput) Write(data []byte) (int, error) {
	if o.buffer.Len()+len(data) > 8<<20 {
		return 0, errors.New("GitHub の応答が大きすぎます")
	}
	return o.buffer.Write(data)
}

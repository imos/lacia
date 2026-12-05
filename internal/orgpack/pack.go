// Package orgpack fetches and stores the organization documents approved for a record.
package orgpack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultBranch    = "main"
	DefaultDirectory = "defaults"
	manifestPath     = "pack.json"
	maxDocumentBytes = 128 << 10
	maxManifestBytes = 16 << 10
	maxPackBytes     = 1 << 20
	maxFiles         = 100
)

var (
	ownerPattern   = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z0-9]+)*$`)
	namePattern    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	branchPattern  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)
	commitPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	versionPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
)

type Source struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Directory  string `json:"directory"`
}

func NewSource(repository, branch, directory string) (Source, error) {
	if branch == "" {
		branch = DefaultBranch
	}
	if directory == "" {
		directory = DefaultDirectory
	}
	for _, char := range repository {
		if char > unicode.MaxASCII {
			return Source{}, errors.New("組織パックの取得元は GitHub の owner/repo で指定してください")
		}
	}
	source := Source{strings.ToLower(repository), branch, directory}
	return source, source.validate()
}

// SameRepository says whether next comes from the repository current was
// taken from. A repository renamed within its owner keeps its ID, and GitHub
// answers for the old name, so the new name is taken as the same source; a
// move to another owner is not.
func SameRepository(current, next *Snapshot) bool {
	if current == nil || next == nil || current.RepositoryID != next.RepositoryID || current.Visibility != next.Visibility {
		return false
	}
	if current.Source == next.Source {
		return true
	}
	return current.Source.Branch == next.Source.Branch && current.Source.Directory == next.Source.Directory &&
		sameOwner(current.Source.Repository, next.Source.Repository)
}

func sameOwner(a, b string) bool {
	ownerA, _, okA := strings.Cut(a, "/")
	ownerB, _, okB := strings.Cut(b, "/")
	return okA && okB && ownerA == ownerB
}

func (s Source) validate() error {
	owner, repo, ok := strings.Cut(s.Repository, "/")
	if !ok || !validOwner(owner) || len(repo) > 100 || !namePattern.MatchString(repo) ||
		strings.HasSuffix(strings.ToLower(repo), ".git") || strings.HasSuffix(repo, ".") ||
		strings.ToLower(s.Repository) != s.Repository {
		return errors.New("組織パックの取得元は GitHub の owner/repo で指定してください")
	}
	if len(s.Branch) > 200 || !branchPattern.MatchString(s.Branch) ||
		s.Branch == "HEAD" || strings.HasPrefix(s.Branch, "refs/") || strings.Contains(s.Branch, "..") {
		return errors.New("組織パックを取得するブランチの名前を確かめてください")
	}
	for _, part := range strings.Split(s.Branch, "/") {
		if strings.HasSuffix(part, ".lock") || strings.HasSuffix(part, ".") {
			return errors.New("組織パックを取得するブランチの名前を確かめてください")
		}
	}
	if !validPath(s.Directory) {
		return errors.New("組織パックのディレクトリーをリポジトリー内の相対名で指定してください")
	}
	return nil
}

func validOwner(owner string) bool {
	return len(owner) <= 39 && ownerPattern.MatchString(owner)
}

func validPath(name string) bool {
	if name == "" || len(name) > 240 {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if len(part) > 100 || !namePattern.MatchString(part) || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

type Manifest struct {
	Schema   int    `json:"schema"`
	Name     string `json:"name"`
	Requires string `json:"requires,omitempty"`
	Setup    Setup  `json:"setup,omitzero"`
}

type Setup struct {
	GitHubOrg           string         `json:"github_org,omitempty"`
	GoogleCalendarOAuth OAuthReference `json:"google_calendar_oauth,omitzero"`
}

type OAuthReference struct {
	Path    string `json:"path,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Release string `json:"release,omitempty"`
	Asset   string `json:"asset,omitempty"`
	AssetID int64  `json:"asset_id,omitempty"`
}

func (m Manifest) validate() error {
	if m.Schema != 1 {
		return errors.New("この本体が使える組織パックの pack.json は schema 1 です")
	}
	if strings.TrimSpace(m.Name) != m.Name || m.Name == "" || len(m.Name) > 240 || strings.ContainsFunc(m.Name, unicode.IsControl) {
		return errors.New("pack.json の name を確かめてください")
	}
	if m.Requires != "" && !versionPattern.MatchString(m.Requires) {
		return errors.New("pack.json の requires に本体のバージョンを指定してください")
	}
	if m.Setup.GitHubOrg != "" && !validOwner(m.Setup.GitHubOrg) {
		return errors.New("pack.json の github_org に GitHub 組織の名前を指定してください")
	}
	return m.Setup.GoogleCalendarOAuth.validate()
}

func (r OAuthReference) validate() error {
	if r == (OAuthReference{}) {
		return nil
	}
	if r.Release != "" || r.Asset != "" || r.AssetID != 0 {
		if r.Path != "" || r.Commit != "" || len(r.Release) > 100 || !namePattern.MatchString(r.Release) ||
			len(r.Asset) > 100 || !namePattern.MatchString(r.Asset) || path.Ext(r.Asset) != ".json" || r.AssetID <= 0 {
			return errors.New("pack.json の google_calendar_oauth にリリースのタグと JSON 添付ファイルの名前・IDを指定してください")
		}
		return nil
	}
	if !validPath(r.Path) || path.Ext(r.Path) != ".json" || !commitPattern.MatchString(r.Commit) {
		return errors.New("pack.json の google_calendar_oauth に取得元内の JSON ファイルの相対名と固定コミットを指定してください")
	}
	return nil
}

type Snapshot struct {
	RepositoryID int64             `json:"repository_id"`
	Visibility   string            `json:"visibility"`
	Source       Source            `json:"source"`
	Commit       string            `json:"commit"`
	Manifest     Manifest          `json:"manifest"`
	Files        map[string]string `json:"files"`
}

func (s *Snapshot) validate() error {
	if s == nil || !commitPattern.MatchString(s.Commit) {
		return errors.New("組織パックのコミットを固定してください")
	}
	if err := s.Source.validate(); err != nil {
		return err
	}
	if err := s.Manifest.validate(); err != nil {
		return err
	}
	if s.RepositoryID <= 0 || !validVisibility(s.Visibility) {
		return errors.New("組織パックの取得元リポジトリーを確認してください")
	}
	if s.Manifest.Setup.GoogleCalendarOAuth.Release != "" && s.Visibility == "public" {
		return errors.New("予定の連携設定を含むリリースは、公開していないリポジトリーに置いてください")
	}
	if reference := strings.ToLower(s.Manifest.Setup.GoogleCalendarOAuth.Path); strings.HasPrefix(reference, strings.ToLower(s.Source.Directory)+"/") {
		return errors.New("予定を連携する設定は、組織パックの文書と別のディレクトリーに置いてください")
	}

	if len(s.Files) > maxFiles {
		return errors.New("組織パックの文書が多すぎます")
	}
	names := make(map[string]string, len(s.Files))
	var total int
	for name, contents := range s.Files {
		if !documentPath(name) {
			return fmt.Errorf("組織パックに取り込めないファイルがあります（%q）", name)
		}
		lower := strings.ToLower(name)
		if old, exists := names[lower]; exists {
			return fmt.Errorf("組織パックのファイル名が重なっています（%q、%q）", old, name)
		}
		names[lower] = name
		if err := validateDocument(name, contents); err != nil {
			return err
		}
		total += len(contents)
		if total > maxPackBytes {
			return errors.New("組織パックの文書が大きすぎます")
		}
	}
	return nil
}

func documentPath(name string) bool {
	dir, rest, ok := strings.Cut(name, "/")
	if !ok || !validPath(name) || path.Ext(rest) != ".md" {
		return false
	}
	switch dir {
	case "rules":
		return !strings.Contains(rest, "/")
	case "knowledge", "procedures":
		return true
	}
	return false
}

func validateDocument(name, contents string) error {
	if len(contents) > maxDocumentBytes || !utf8.ValidString(contents) ||
		strings.HasPrefix(strings.TrimSpace(contents), "#!") ||
		strings.ContainsFunc(contents, func(c rune) bool {
			return unicode.IsControl(c) && c != '\n' && c != '\r' && c != '\t' || c == '\uFEFF'
		}) {
		return fmt.Errorf("組織パックの文書 %q に取り込めるのは、小さい UTF-8 の Markdown です", name)
	}
	return nil
}

func checkVersion(required, running string) error {
	if required == "" {
		return nil
	}
	current := versionPattern.FindStringSubmatch(running)
	if current == nil {
		return fmt.Errorf("組織パックに必要な本体のバージョン %s を確認できません。リリース版で取り込んでください", required)
	}
	want := versionPattern.FindStringSubmatch(required)
	for i := 1; i <= 3; i++ {
		havePart, _ := strconv.Atoi(current[i])
		wantPart, _ := strconv.Atoi(want[i])
		if havePart > wantPart {
			return nil
		}
		if havePart < wantPart {
			return fmt.Errorf("組織パックを取り込むには本体を %s 以上に更新してください", required)
		}
	}
	return nil
}

func decodeStrict[T any](data []byte, target *T) error {
	if !utf8.Valid(data) {
		return errors.New("JSON を UTF-8 で書いてください")
	}
	if err := checkJSONValue(json.NewDecoder(bytes.NewReader(data))); err != nil {
		return errors.New("JSON の項目が重なっていないか確かめてください")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("JSON の形式と項目を確かめてください")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("JSON の後ろに別の値があります")
	}
	return nil
}

// JSON's struct decoder accepts repeated and case-insensitive keys. Reject
// ambiguous input before interpreting it as approval-sensitive settings.
func checkJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	start, composite := token.(json.Delim)
	if !composite {
		return nil
	}
	keys := make(map[string]bool)
	for decoder.More() {
		if start == '{' {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name := strings.ToLower(key.(string))
			if keys[name] {
				return errors.New("同じ JSON の項目が複数あります")
			}
			keys[name] = true
		}
		if err := checkJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

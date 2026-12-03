package orgpack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/imos/lacia-system/internal/effect/program"
)

const maxCalendarClientBytes = 32 << 10

// FetchCalendarClient reads a pinned desktop client from the same private or
// internal repository as the approved pack. It never stores the client there.
func (f Fetcher) FetchCalendarClient(ctx context.Context, pack *Snapshot) (id, secret string, err error) {
	return f.fetchCalendarClient(ctx, pack, downloadCalendarClient)
}

func (f Fetcher) fetchCalendarClient(ctx context.Context, pack *Snapshot, download func(context.Context, string) ([]byte, error)) (id, secret string, err error) {
	if err := pack.validate(); err != nil {
		return "", "", err
	}
	ref := pack.Manifest.Setup.GoogleCalendarOAuth
	if ref.Release == "" {
		return "", "", errors.New("組織パックに予定の連携設定のリリースが指定されていません")
	}
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	current := &Snapshot{Source: pack.Source, Commit: pack.Commit}
	if err := f.resolve(ctx, current); err != nil {
		return "", "", err
	}
	if current.RepositoryID != pack.RepositoryID || current.Visibility != pack.Visibility || current.Visibility == "public" {
		return "", "", errors.New("予定の連携設定の取得元が組織パックと一致しません")
	}
	base := endpoint(pack.Source) + "/releases"
	var release struct {
		Tag    string `json:"tag_name"`
		Draft  bool   `json:"draft"`
		Assets []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			Size   int    `json:"size"`
			State  string `json:"state"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := f.api(ctx, base+"/tags/"+ref.Release, &release); err != nil {
		return "", "", err
	}
	if release.Tag == ref.Release && !release.Draft {
		for _, asset := range release.Assets {
			if asset.ID != ref.AssetID || asset.Name != ref.Asset || asset.State != "uploaded" || asset.Size <= 0 || asset.Size > maxCalendarClientBytes {
				continue
			}
			data, err := download(ctx, fmt.Sprintf("%s/assets/%d", base, asset.ID))
			if err != nil || len(data) != asset.Size || asset.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) {
				return "", "", errors.New("予定の連携設定を取得できないか、リリースの添付ファイルと一致しません")
			}
			return parseCalendarClient(data)
		}
	}
	return "", "", errors.New("指定されたリリースに予定の連携設定の添付ファイルがありません")
}

func parseCalendarClient(data []byte) (id, secret string, err error) {
	var file struct {
		Installed struct {
			ID     string `json:"client_id"`
			Secret string `json:"client_secret"`
		} `json:"installed"`
	}
	if decodeStrict(data, &file) != nil || !validCalendarClientValue(file.Installed.ID) || !validCalendarClientValue(file.Installed.Secret) {
		return "", "", errors.New("予定の連携設定にはデスクトップアプリのクライアントIDとシークレットを指定してください")
	}
	return file.Installed.ID, file.Installed.Secret, nil
}

func validCalendarClientValue(value string) bool {
	return value != "" && len(value) <= 1024 && !strings.ContainsFunc(value, func(r rune) bool {
		return !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || strings.ContainsRune("-_.", r))
	})
}

func downloadCalendarClient(ctx context.Context, path string) ([]byte, error) {
	command := program.Gh().Command(ctx, "api", "--hostname", "github.com", "--method", "GET", "-H", "Accept: application/octet-stream", path)
	var output calendarClientOutput
	command.Stdout = &output
	if err := command.Run(); err != nil {
		return nil, errors.New("GitHub から予定の連携設定を取得できません")
	}
	return output.buffer.Bytes(), nil
}

type calendarClientOutput struct{ buffer bytes.Buffer }

func (o *calendarClientOutput) Write(data []byte) (int, error) {
	if o.buffer.Len()+len(data) > maxCalendarClientBytes {
		return 0, errors.New("予定の連携設定が大きすぎます")
	}
	return o.buffer.Write(data)
}

package orgpack

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestFetchCalendarClient(t *testing.T) {
	const repo = "repos/example/guide"
	const manifest = `{"schema":1,"name":"Example","setup":{"google_calendar_oauth":{"release":"oauth-v1","asset":"client.json","asset_id":12}}}`
	body := []byte(`{"installed":{"client_id":"synthetic.apps.example","client_secret":"test-value"}}`)
	for _, test := range []struct {
		name, visibility string
		repoID, assetID  int64
		draft, badDigest bool
		wantDownload     bool
	}{
		{name: "pinned", visibility: "private", repoID: 10, assetID: 12, wantDownload: true},
		{name: "draft", visibility: "private", repoID: 10, assetID: 12, draft: true},
		{name: "visibility changed", visibility: "public", repoID: 10, assetID: 12},
		{name: "repository changed", visibility: "private", repoID: 11, assetID: 12},
		{name: "asset replaced", visibility: "private", repoID: 10, assetID: 13},
		{name: "altered bytes", visibility: "private", repoID: 10, assetID: 12, badDigest: true, wantDownload: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			fixture := newGitFixture(manifest, func(*treeEntry) {})
			f := fixture.fetcher()
			pack, err := f.Fetch(ctx, sourceForTest(t), "", "0.1.6")
			if err != nil {
				t.Fatal(err)
			}
			fixture.response[repo] = map[string]any{"id": test.repoID, "full_name": "example/guide", "visibility": test.visibility}
			digest := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
			if test.badDigest {
				digest = "sha256:bad"
			}
			fixture.response[repo+"/releases/tags/oauth-v1"] = map[string]any{
				"tag_name": "oauth-v1", "draft": test.draft, "assets": []map[string]any{
					{"id": test.assetID, "name": "client.json", "size": len(body), "state": "uploaded", "digest": digest},
				},
			}
			var downloaded bool
			id, secret, err := f.fetchCalendarClient(ctx, pack, func(_ context.Context, path string) ([]byte, error) {
				downloaded = true
				if path != repo+"/releases/assets/12" {
					t.Fatal("unexpected download path", path)
				}
				return body, nil
			})
			if downloaded != test.wantDownload {
				t.Errorf("downloaded = %v, want %v", downloaded, test.wantDownload)
			}
			if test.name == "pinned" {
				if id != "synthetic.apps.example" || secret != "test-value" || err != nil {
					t.Error("could not load the pinned client", err)
				}
			} else if err == nil || id != "" || secret != "" {
				t.Error("accepted an unverified client")
			}
		})
	}
}

func TestParseCalendarClientRejectsUnexpectedValues(t *testing.T) {
	for _, body := range []string{
		`{"web":{"client_id":"id","client_secret":"secret"}}`,
		`{"installed":{"client_id":"id","client_secret":"secret","token_uri":"https://example.com"}}`,
		`{"installed":{"client_id":"id","client_secret":"secret","client_secret":"different"}}`,
		`{"installed":{"client_id":"id"}}`,
		`{"installed":{"client_id":"id","client_secret":"space in value"}}`,
	} {
		if _, _, err := parseCalendarClient([]byte(body)); err == nil {
			t.Error("accepted an invalid Desktop client")
		}
	}
}

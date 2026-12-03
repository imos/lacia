package gcal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ParseUpdateClient accepts the Google Cloud download for this server's type.
// Auth and token destinations come exclusively from the server configuration.
func ParseUpdateClient(data []byte, site, redirect string) (id, secret string, err error) {
	type client struct {
		ID        string   `json:"client_id"`
		Secret    string   `json:"client_secret"`
		Redirects []string `json:"redirect_uris"`
	}
	var file struct {
		Desktop *client `json:"installed"`
		Web     *client `json:"web"`
	}
	if json.Unmarshal(data, &file) != nil || (file.Desktop != nil && file.Web != nil) {
		return "", "", errors.New("Google Cloudからダウンロードした1つのクライアントのJSONファイルを選んでください")
	}
	selected := file.Desktop
	if site == "" && selected == nil {
		return "", "", errors.New("手元で動くサーバーには、デスクトップアプリ用のクライアントのJSONを選んでください")
	}
	if site != "" {
		selected = file.Web
		if selected == nil || !slices.Contains(selected.Redirects, redirect) {
			return "", "", errors.New("公開URLを使うサーバーには、このページに表示された戻り先を登録したウェブアプリケーション用のJSONを選んでください")
		}
	}
	id, secret = strings.TrimSpace(selected.ID), strings.TrimSpace(selected.Secret)
	if id == "" || secret == "" {
		return "", "", errors.New("クライアントIDとシークレットがそろったJSONファイルを選んでください")
	}
	return id, secret, nil
}

// VerifyUpdatedClient uses the refresh token, since that is what the server
// will use after the callback's access token expires.
func (c *Client) VerifyUpdatedClient(ctx context.Context, cred Credential, account, scope string, calendarIDs []string) (Credential, error) {
	t, err := c.refresh(ctx, cred)
	if err != nil {
		return Credential{}, errors.New("新しい設定で更新トークンを使えませんでした")
	}
	if t.Scope != "" {
		cred.GrantedScope = t.Scope
	}
	granted, want := strings.Fields(cred.GrantedScope), strings.Fields(scope)
	slices.Sort(granted)
	slices.Sort(want)
	if !slices.Equal(granted, want) {
		return Credential{}, errors.New("新しい設定で、必要な範囲の許可を確かめられませんでした")
	}
	owner, err := c.PrimaryID(ctx, t.AccessToken)
	if err != nil || !strings.EqualFold(owner, account) {
		return Credential{}, errors.New("新しい設定で、選んだGoogleアカウントを確かめられませんでした")
	}
	for _, calendarID := range calendarIDs {
		if err := c.readEventsAccess(ctx, t.AccessToken, calendarID); err != nil {
			return Credential{}, fmt.Errorf("新しい設定でカレンダー %s の予定を読めませんでした", calendarID)
		}
	}
	if t.RefreshToken != "" {
		cred.RefreshToken = t.RefreshToken
	}
	cred.UpdatedClient = true
	return cred, nil
}

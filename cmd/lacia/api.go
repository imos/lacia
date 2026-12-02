package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/effect/network"
	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/task"
)

// localAPI is the default loopback port for a read-only mirror that
// uses the notifier's port-forward to a server on another machine.
const localAPI = "http://127.0.0.1:18190"

const apiAddressHelp = "lacia serveの接続先が見つかりません。手元で使うときはlacia serveを起動してください。別のサーバーを使うときは、LACIA_APIに接続先のURLを指定してください"

// apiBase resolves an explicit address, a mirror's connection, or the
// address written by lacia serve while it runs against these records.
func apiBase() string {
	root, _ := findRoot("")
	return string(apiForRoot(root))
}

type apiClient string

// apiForRoot routes operations based on the repository they will affect.
func apiForRoot(root string) apiClient {
	if base := strings.TrimRight(os.Getenv("LACIA_API"), "/"); base != "" {
		return apiClient(base)
	}
	if root != "" && readOnlyCopy(root) {
		return localAPI
	}
	// A server that takes requests in this repository leaves its address.
	if root != "" {
		if note, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(serverNote))); err == nil {
			if base := strings.TrimSpace(string(note)); strings.HasPrefix(base, "http://") {
				return apiClient(base)
			}
		}
	}
	return ""
}

// readOnlyCopy reports whether pushing from the repository is disabled,
// which marks a copy that only the server may change.
func readOnlyCopy(root string) bool {
	config, err := os.ReadFile(filepath.Join(root, ".git", "config"))
	return err == nil && strings.Contains(string(config), "disabled://")
}

// copyEditWarnings tells, by task, which documents were edited in a read-only
// copy. Such an edit never reaches the server. A copy that merely lags behind
// matches its own commit and gives no warning.
func copyEditWarnings(root string, tasks ...task.Task) map[string]string {
	if !readOnlyCopy(root) || len(tasks) == 0 {
		return nil
	}
	ids := map[string]string{}
	// The copy is synced by another process, so its index is not locked.
	args := []string{"--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=all", "--"}
	for _, t := range tasks {
		ids[filepath.ToSlash(t.Dir)] = t.ID
		args = append(args, path.Join(filepath.ToSlash(t.Dir), task.TaskFile), path.Join(filepath.ToSlash(t.Dir), task.NotesFile))
	}
	out, err := program.Git().Output(context.Background(), root, args...)
	if err != nil {
		return nil
	}
	edited := map[string][]string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		if len(entry) > 3 {
			id := ids[path.Dir(entry[3:])]
			edited[id] = append(edited[id], path.Base(entry[3:]))
		}
	}
	warnings := map[string]string{}
	for id, names := range edited {
		warnings[id] = fmt.Sprintf("読み取り専用のコピーで、%sが書き換えられています。この書き換えはサーバーに届いていません。残す内容を別のファイルに写し、`lacia task write`で保存してください。", strings.Join(names, "と"))
	}
	return warnings
}

// me is the conversation that ran this command, found once.
var me = sync.OnceValue(caller.Detect)

func apiCall(method, path string, in, out any) error {
	return apiClient(apiBase()).call(method, path, in, out)
}

func (api apiClient) call(method, path string, in, out any) error {
	return api.request(method, path, in, out, 30*time.Second)
}

func (api apiClient) readTask(path string, out any) error {
	return api.request(http.MethodGet, path, nil, out, 5*time.Second)
}

type apiStatusError struct {
	code    int
	message string
}

func (err *apiStatusError) Error() string { return err.message }

func (api apiClient) request(method, path string, in, out any, timeout time.Duration) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, string(api)+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(caller.Header, me().Encode())
	resp, err := network.ServerRestarting(timeout).Do(req)
	if err != nil {
		return api.connectionError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return &apiStatusError{resp.StatusCode, e.Error}
		}
		return &apiStatusError{resp.StatusCode, fmt.Sprintf("サーバーがHTTP %dを返しました", resp.StatusCode)}
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (api apiClient) connectionError(err error) error {
	if api == localAPI {
		return fmt.Errorf("サーバー（%s）へつながりませんでした。ポート転送を使っているときは、通知アプリが動いているか、接続の認証が有効かを確かめてください。直接つなぐときはLACIA_APIに接続先のURLを指定します。\n%w", api, err)
	}
	return fmt.Errorf("サーバー（%s）へつながりませんでした。手元で使うときは、lacia serveが起動しているか、どのURLで待ち受けているかを確かめてください。別のサーバーを使うときは、接続先のURLと、そこまでの通信経路を確かめてください。\n%w", api, err)
}

// uploadTimeout is for a call that carries a file, which may travel through
// a port-forward.
const uploadTimeout = 10 * time.Minute

func (api apiClient) put(path string, body io.Reader) error {
	return api.putOut(path, body, nil)
}

func (api apiClient) putOut(path string, body io.Reader, out any) error {
	req, err := http.NewRequest(http.MethodPut, string(api)+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(caller.Header, me().Encode())
	resp, err := network.ServerRestarting(uploadTimeout).Do(req)
	if err != nil {
		return api.connectionError(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var out struct{ Error string }
		if json.Unmarshal(data, &out) == nil && out.Error != "" {
			return errors.New(out.Error)
		}
		return fmt.Errorf("サーバーがHTTP %sを返しました", resp.Status)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

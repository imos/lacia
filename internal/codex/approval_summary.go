package codex

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

var approvalName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
var approvalHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

// The body, form data and destination path may contain credentials. Only
// describe the kind of operation and validated identifiers from the protocol.
func summarizeApproval(event incoming) *interactiveStop {
	var params struct {
		Server string `json:"serverName"`
		Tool   string `json:"toolName"`
		Mode   string `json:"mode"`
		URL    string `json:"url"`
		Meta   struct {
			Tool string `json:"tool_name"`
			Kind string `json:"codex_approval_kind"`
			Type string `json:"codex_request_type"`
		} `json:"_meta"`
		Network struct {
			Host string `json:"host"`
		} `json:"networkApprovalContext"`
	}
	_ = json.Unmarshal(event.Params, &params)

	detail, host := "", ""
	switch event.Method {
	case "mcpServer/elicitation/request":
		switch params.Mode {
		case "url":
			detail = "連携ツールのブラウザーでの手続き"
		case "form", "openai/form", "openaiForm":
			detail = "連携ツールの確認フォーム"
		default:
			detail = "連携ツールの追加確認"
		}
		if params.Mode == "form" && params.Meta.Kind == "mcp_tool_call" && params.Meta.Type == "approval_request" {
			detail = "連携ツールの実行承認"
		}
		if approvalName.MatchString(params.Server) {
			detail += "（" + params.Server
			tool := params.Tool
			if params.Server == "node_repl" {
				tool = knownNodeReplTool(params.Meta.Tool)
			}
			if approvalName.MatchString(tool) {
				detail += " / " + tool
			}
			detail += "）"
		}
		if parsed, err := url.Parse(params.URL); err == nil && params.Mode == "url" &&
			(parsed.Scheme == "https" || parsed.Scheme == "http") && approvalHost.MatchString(parsed.Hostname()) {
			host = parsed.Hostname()
		}
	case "item/tool/requestUserInput":
		detail = "Codexからの追加の入力"
	case "item/commandExecution/requestApproval", "execCommandApproval":
		detail = "コマンド実行の承認"
		if approvalHost.MatchString(params.Network.Host) {
			host = params.Network.Host
		}
	case "item/fileChange/requestApproval", "applyPatchApproval":
		detail = "ファイル変更の承認"
	case "item/permissions/requestApproval":
		detail = "実行権限の追加の承認"
	default:
		return nil
	}
	reason := "端末のCodexが操作の承認または入力を求めたため、そこで止まりました。" + detail + "が必要です。"
	if host != "" {
		reason += "接続先は" + strings.ToLower(host) + "です。"
	}
	return &interactiveStop{Reason: reason + "ここまでの結果を確かめたうえで、続きは端末の対話で、表示された内容を確かめて進めてください。"}
}

func knownNodeReplTool(raw string) string {
	for _, tool := range []string{"js", "js_reset", "js_add_node_module_dir", "turn_ended"} {
		if raw == tool || raw == "mcp__node_repl__"+tool {
			return tool
		}
	}
	return ""
}

package codex

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestApprovalSummaryKeepsPrivateInputsOffTheWeb(t *testing.T) {
	for _, tc := range []struct {
		method, params, want string
	}{
		{"mcpServer/elicitation/request", `{"mode":"url","url":"https://private:private@Example.com/path-private?token=private#private","serverName":"node_repl","_meta":{"tool_name":"js"},"message":"private"}`,
			"連携ツールのブラウザーでの手続き（node_repl / js）が必要です。接続先はexample.comです。"},
		{"mcpServer/elicitation/request", `{"mode":"openai/form","serverName":"codex_apps","requestedSchema":{"secret":"private"},"url":"https://private"}`, "連携ツールの確認フォーム（codex_apps）が必要です。"},
		{"mcpServer/elicitation/request", `{"mode":"form","serverName":"bad/path/private","message":"secret"}`, "連携ツールの確認フォームが必要です。"},
		{"mcpServer/elicitation/request", `{"mode":"form","serverName":"node_repl","_meta":{"tool_name":"mcp__node_repl__js","codex_approval_kind":"mcp_tool_call","codex_request_type":"approval_request","tool_params":{"code":"private"}}}`, "連携ツールの実行承認（node_repl / js）が必要です。"},
		{"mcpServer/elicitation/request", `{"mode":"form","serverName":"node_repl","_meta":{"tool_name":"turn_ended","tool_params":{"session_id":"private"}}}`, "連携ツールの確認フォーム（node_repl / turn_ended）が必要です。"},
		{"item/commandExecution/requestApproval", `{"networkApprovalContext":{"host":"EXAMPLE.COM"},"command":"private"}`, "コマンド実行の承認が必要です。接続先はexample.comです。"},
		{"item/tool/requestUserInput", `{"questions":["private"]}`, "Codexからの追加の入力が必要です。"},
	} {
		got := summarizeApproval(incoming{Method: tc.method, Params: json.RawMessage(tc.params)})
		if got == nil || !strings.Contains(got.Error(), tc.want) || strings.Contains(got.Error(), "private") {
			t.Errorf("%s: %v", tc.method, got)
		}
	}
	if got := summarizeApproval(incoming{Method: "account/chatgptAuthTokens/refresh"}); got != nil {
		t.Fatalf("unsupported request is reported as an approval: %v", got)
	}
}

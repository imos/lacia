package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/imos/lacia-system/internal/effect/program"
)

const nativeApprovalWait = 90 * time.Second

var nativeApprovalGate sync.Mutex

// Browser Use identifies its one-origin access request with this tool name.
const browserSiteAccessTool = "access_browser_origin"

type nativeApproval struct {
	Request string `json:"request"`
	Origin  string `json:"origin"`
	callID  string
}

func (s *interactiveSession) nodeApproval(event incoming) (nativeApproval, bool) {
	var p struct {
		Thread string          `json:"threadId"`
		Server string          `json:"serverName"`
		Mode   string          `json:"mode"`
		Schema json.RawMessage `json:"requestedSchema"`
		Meta   struct {
			Tool   string          `json:"tool_name"`
			Kind   string          `json:"codex_approval_kind"`
			Type   string          `json:"codex_request_type"`
			CallID string          `json:"callId"`
			Args   json.RawMessage `json:"tool_params"`
		} `json:"_meta"`
	}
	if event.Method != "mcpServer/elicitation/request" || event.ID == nil ||
		json.Unmarshal(event.Params, &p) != nil {
		return nativeApproval{}, false
	}
	validForm := p.Mode == "form" && p.Meta.Kind == "mcp_tool_call" &&
		p.Meta.Type == "approval_request" && emptyApprovalSchema(p.Schema)
	knownTool := p.Meta.Tool == browserSiteAccessTool
	origin := requestedSiteOrigin(p.Meta.Args)
	sameOrigin := origin != "" && origin == s.requestOrigin
	fresh := p.Meta.CallID != "" && !s.usedCalls[p.Meta.CallID] && len(s.usedCalls) < 64
	eligible := s.confirm != nil && s.started && p.Server == "node_repl" &&
		validForm && knownTool && sameOrigin && fresh && s.verifyApprovalBrowserChild(p.Thread)
	// Never log the address, raw tool names, metadata values or arguments.
	slog.Info("device site approval checked", "request", s.request, "local_ui", s.confirm != nil,
		"node_repl", p.Server == "node_repl", "official_form", validForm, "site_tool", knownTool,
		"matching_origin", sameOrigin, "fresh_call", fresh, "eligible", eligible)
	if !eligible {
		return nativeApproval{}, false
	}
	return nativeApproval{Request: s.request, Origin: origin, callID: p.Meta.CallID}, true
}

func emptyApprovalSchema(raw json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return true
	}
	var schema struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	return json.Unmarshal(raw, &schema) == nil && schema.Type == "object" &&
		schema.Properties != nil && len(schema.Properties) == 0 && len(schema.Required) == 0
}

func confirmNativeApproval(ctx context.Context, path string, approval nativeApproval) bool {
	if !nativeApprovalGate.TryLock() {
		return false
	}
	defer nativeApprovalGate.Unlock()
	data, err := json.Marshal(approval)
	if err != nil {
		return false
	}
	cmd := program.NotifierApproval(path).Command(ctx, "--device-approval")
	cmd.Stdin = bytes.NewReader(data)
	var reply tailBuffer
	reply.limit = 32
	cmd.Stdout = &reply
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	return err == nil && ctx.Err() == nil && reply.String() == "accept\n"
}

type tailBuffer struct {
	limit int
	data  []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > b.limit {
		return 0, fmt.Errorf("端末の確認の返事が長すぎます")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *tailBuffer) String() string {
	return string(b.data)
}

package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

const browserChildFixture = "10000000-0000-0000-0000-000000000001"

func siteApprovalFixture() string {
	return fmt.Sprintf(`{"threadId":%q,"serverName":"node_repl","mode":"form",
		"requestedSchema":{"type":"object","properties":{}},
		"_meta":{"codex_approval_kind":"mcp_tool_call","codex_request_type":"approval_request","tool_name":%q,
		"callId":"fixture-call","tool_params":{"origin":"https://example.com"}}}`,
		browserChildFixture, browserSiteAccessTool)
}

func nativeApprovalFixture(params string) incoming {
	id := json.RawMessage(`"fixture-approval"`)
	return incoming{Method: "mcpServer/elicitation/request", ID: &id, Params: json.RawMessage(params)}
}

type approvalTestPipe struct{ bytes.Buffer }

func (b *approvalTestPipe) Close() error { return nil }

func nativeSessionFixture() interactiveSession {
	return interactiveSession{
		ctx: context.Background(), idle: time.Second, started: true, thread: "fixture",
		request: "chat-123456789abcdef0", approved: map[string]bool{}, usedCalls: map[string]bool{},
		requestOrigin: "https://example.com",
		confirm:       func(context.Context, nativeApproval) bool { return false },
	}
}

func inspectionFixture(id, parent, role string) incoming {
	number := json.RawMessage("101")
	body, _ := json.Marshal(map[string]any{"thread": map[string]string{
		"id": id, "parentThreadId": parent, "agentRole": role,
	}})
	return incoming{ID: &number, response: response{Result: body}}
}

func TestSiteApprovalOnlyAcceptsTheExactBrowserRequest(t *testing.T) {
	s := nativeSessionFixture()
	valid := siteApprovalFixture()
	for _, input := range []string{
		strings.Replace(valid, "node_repl", "other_server", 1),
		strings.Replace(valid, `"mode":"form"`, `"mode":"url"`, 1),
		strings.Replace(valid, "mcp_tool_call", "browser_auth", 1),
		strings.Replace(valid, "approval_request", "unknown", 1),
		strings.Replace(valid, browserSiteAccessTool, "js", 1),
		strings.Replace(valid, `"properties":{}`, `"properties":{"password":{"type":"string"}}`, 1),
		strings.Replace(valid, `"properties":{}`, `"properties":{},"required":["password"]`, 1),
		strings.Replace(valid, "https://example.com", "https://other.example", 1),
		strings.Replace(valid, "https://example.com", "http://example.com", 1),
		strings.Replace(valid, browserChildFixture, "fixture", 1),
	} {
		if _, ok := s.nodeApproval(nativeApprovalFixture(input)); ok {
			t.Errorf("unsupported input accepted: %s", input)
		}
	}
	out := &approvalTestPipe{}
	events := make(chan incoming, 1)
	events <- inspectionFixture(browserChildFixture, "fixture", "browser_work")
	s.in, s.events = out, events
	actual, ok := s.nodeApproval(nativeApprovalFixture(valid))
	if !ok || actual.Origin != s.requestOrigin || actual.Request != s.request || actual.callID != "fixture-call" {
		t.Fatalf("official approved origin was not recognized: %+v", actual)
	}
	s.usedCalls[actual.callID] = true
	if _, ok := s.nodeApproval(nativeApprovalFixture(valid)); ok {
		t.Fatal("reused site approval was offered again")
	}
}

func TestSiteApprovalOnlyAnswersThePendingRPCOnce(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		s := nativeSessionFixture()
		out := &approvalTestPipe{}
		events := make(chan incoming, 2)
		events <- nativeApprovalFixture(siteApprovalFixture())
		events <- inspectionFixture(browserChildFixture, "fixture", "browser_work")
		s.in, s.events = out, events
		s.confirm = func(_ context.Context, actual nativeApproval) bool {
			return accepted && actual.Origin == "https://example.com"
		}
		if _, err := s.read(time.Now().Add(time.Second)); (err == nil) != accepted {
			t.Fatalf("native input: %v", err)
		}
		switch {
		case accepted:
			const reply = "{\"id\":\"fixture-approval\",\"result\":{\"action\":\"accept\"}}\n"
			if !strings.HasSuffix(out.String(), reply) || !s.usedCalls["fixture-call"] {
				t.Errorf("unexpected approval reply: %q", out.String())
			}
			events <- nativeApprovalFixture(siteApprovalFixture())
			if _, err := s.read(time.Now().Add(time.Second)); err == nil ||
				strings.Count(out.String(), reply) != 1 {
				t.Fatal("same approval was answered again")
			}
		case strings.Contains(out.String(), `"action":"accept"`):
			t.Fatal("an approval was sent despite cancellation")
		}
	}
}

func TestSiteApprovalStopsIfAnotherIsPending(t *testing.T) {
	s := nativeSessionFixture()
	out := &approvalTestPipe{}
	events := make(chan incoming, 3)
	events <- nativeApprovalFixture(siteApprovalFixture())
	events <- inspectionFixture(browserChildFixture, "fixture", "browser_work")
	events <- nativeApprovalFixture(siteApprovalFixture())
	s.in, s.events = out, events
	s.confirm = func(ctx context.Context, _ nativeApproval) bool { <-ctx.Done(); return false }
	if _, err := s.read(time.Now().Add(time.Second)); err == nil ||
		strings.Contains(out.String(), `"action":"accept"`) {
		t.Fatal("approved while a different RPC was pending")
	}
}

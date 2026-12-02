package codex

import (
	"strings"
	"testing"
)

func TestApprovalChildVerificationUsesLiveBrowserRole(t *testing.T) {
	const other = "10000000-0000-0000-0000-000000000002"
	for _, tc := range []struct {
		name  string
		event incoming
		match bool
	}{
		{"owned", inspectionFixture(browserChildFixture, "fixture", "browser_work"), true},
		{"wrong_id", inspectionFixture(other, "fixture", "browser_work"), false},
		{"unrelated", inspectionFixture(browserChildFixture, other, "browser_work"), false},
		{"not_a_browser", inspectionFixture(browserChildFixture, "fixture", "worker"), false},
		{"another_approval", nativeApprovalFixture(siteApprovalFixture()), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := nativeSessionFixture()
			out := &approvalTestPipe{}
			events := make(chan incoming, 1)
			events <- tc.event
			close(events)
			s.in, s.events = out, events
			if got := s.verifyApprovalBrowserChild(browserChildFixture); got != tc.match {
				t.Fatalf("child matched=%t", got)
			}
			if !strings.Contains(out.String(), `"method":"thread/read"`) ||
				!strings.Contains(out.String(), `"includeTurns":false`) ||
				strings.Contains(out.String(), `"action":"accept"`) {
				t.Errorf("unexpected inspection wire messages: %s", out.String())
			}
		})
	}
}

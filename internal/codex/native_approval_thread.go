package codex

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"time"
)

var nativeThreadID = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

// Read live metadata from this execution's App Server. This purpose needs
// no transcript or persisted rollout and asks for neither.
func (s *interactiveSession) verifyApprovalBrowserChild(id string) bool {
	if id == s.thread || !nativeThreadID.MatchString(id) {
		return false
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	s.nextInspection++
	number := 100 + s.nextInspection
	params := map[string]any{"threadId": id, "includeTurns": false}
	if err := s.send(map[string]any{"id": number, "method": "thread/read", "params": params}, deadline); err != nil {
		return false
	}
	for {
		select {
		case <-ctx.Done():
			return false
		case event, ok := <-s.events:
			if !ok || ctx.Err() != nil || event.Method == "turn/completed" || event.ID != nil && event.Method != "" {
				return false
			}
			if event.ID == nil || string(*event.ID) != strconv.Itoa(number) {
				continue
			}
			var result struct {
				Thread struct {
					ID     string `json:"id"`
					Parent string `json:"parentThreadId"`
					Role   string `json:"agentRole"`
				} `json:"thread"`
			}
			return event.Error == nil && json.Unmarshal(event.Result, &result) == nil &&
				result.Thread.ID == id && result.Thread.Parent == s.thread &&
				result.Thread.Role == "browser_work"
		}
	}
}

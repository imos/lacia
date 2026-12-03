package agentcli

import (
	"strings"
	"testing"
)

// A login paid for by use is not chosen for a new conversation because it
// was used last, nor as the default while a flat one exists. The model is
// decided when the conversation starts.
func TestNewConversationLeavesMeteredLogins(t *testing.T) {
	model := func() []string { return []string{"-m", "gpt-6.2-sol"} }
	d := Device{
		Logins: []Login{{Name: "metered", Home: "/metered", Command: []string{"codex-m"}, Metered: true}, {Name: "work", Home: "/work", Command: []string{"codex-w"}, Model: model}},
		Alive:  func(int) bool { return false },
	}
	sessions := func() []Session {
		return []Session{{Key: "m", Thread: "thread-m", Home: "/metered", Active: true, PIDs: []int{11}}}
	}
	for _, offer := range []Offer{{Reuse: true}, {}} {
		pick := OpenAICodex{}.Locate(d, offer, sessions)
		if pick.Login.Name != "work" {
			t.Fatalf("%+v: login = %+v", offer, pick.Login)
		}
		if got := strings.Join(OpenAICodex{}.Continue(pick.Login), " "); !strings.Contains(got, "-m gpt-6.2-sol") || !strings.HasSuffix(got, "exec -C {dir} -") {
			t.Errorf("continue = %s", got)
		}
	}
}

package store

import "testing"

// TestSwitchAgent: what is remembered is the agent that ran, not each choice
// made on the way to the next start.
func TestSwitchAgent(t *testing.T) {
	s := Session{Agent: "claude"}
	for _, step := range []struct{ to, from string }{
		{"claude", ""}, {"codex", "claude"}, {"cathode", "claude"}, {"claude", ""},
	} {
		if s.SwitchAgent(step.to); s.Agent != step.to || s.SwitchedFrom != step.from {
			t.Errorf("after %s: agent %q, switched from %q, want %q", step.to, s.Agent, s.SwitchedFrom, step.from)
		}
	}
}

package ui

// Moves one session between the real CLIs, both ways and back. Opt-in, for the
// reasons in live_codex_test.go:
//
//	DECK_LIVE=1 go test -run TestLiveHandoff ./internal/ui/

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/tripledownab/deck/internal/agent"
	"github.com/tripledownab/deck/internal/coord"
	"github.com/tripledownab/deck/internal/store"
)

// TestLiveHandoff looks each time for a word that only the agent before knew.
// The last switch returns to an agent with a conversation of its own, so the
// first prompt has to work after a resume too.
func TestLiveHandoff(t *testing.T) {
	if os.Getenv("DECK_LIVE") == "" {
		t.Skip("set DECK_LIVE=1 to run; this test drives the real claude and codex")
	}
	dir := realDir(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	st := &store.State{}
	p := st.AddProject(store.Project{Name: "demo", Path: dir})
	sess := st.AddSession(store.Session{ProjectID: p.ID, Name: "s", Title: "work", Agent: "claude",
		Dir: dir, Isolated: true, CreatedAt: time.Now()})
	c, err := coord.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	m := sized(New(st, "claude", nil), 160, 50)
	m.screen, m.coord = screenSession, c
	t.Cleanup(func() { m.Close() })

	first := exec.Command("claude", "-p", "We will build a command line tool named heron17. Nothing is built yet. Reply with OK.")
	first.Dir, first.Env = dir, agent.ScrubbedEnv()
	if out, err := first.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	move := func(to string, args []string, want string) *agent.Runner {
		t.Helper()
		if r := m.runners[sess.ID]; r != nil {
			r.Stop()
		}
		m.agentArgs = args
		next, cmd := pick(m, sess, to)
		if m = next; len(m.handoffs) != 1 {
			t.Fatalf("no handoff to %s: %s %v", to, m.notice, m.fault)
		}
		m = update(m, cmd())
		if m.fault != nil || !strings.Contains(m.notice, "handed over a note") {
			t.Fatalf("notice %q, fault %v", m.notice, m.fault)
		}
		r := m.runners[sess.ID]
		// claude asks about a directory it has not been in.
		if awaitCodex(t, r, 60*time.Second, want, "Itrustthisfolder") != want {
			for _, key := range []string{"\x1b[B", "\r"} { // the first row is "No, exit"
				time.Sleep(time.Second)
				if err := r.Write([]byte(key)); err != nil {
					t.Fatal(err)
				}
			}
			awaitCodex(t, r, 60*time.Second, want)
		}
		return r
	}
	// A prompt typed during a turn waits for it, and stopping the agent then
	// loses the prompt, so each step waits for the turn before it to end.
	codexArgs := []string{"-c", "check_for_update_on_startup=false", "--dangerously-bypass-hook-trust"}
	idle := func(r *agent.Runner) {
		t.Helper()
		l := &liveCodex{c: c, sess: *sess}
		l.awaitState(t, r, coord.StateWorking)
		l.awaitState(t, r, coord.StateIdle)
	}

	r := move("codex", codexArgs, "heron17")
	idle(r)
	typeCodex(t, r, "Decision: the tool is written in Zig. Reply with OK and do nothing else.")
	idle(r)

	r = move("claude", nil, "Zig")
	idle(r)
	typeCodex(t, r, "Decision: the licence is MPL. Reply with OK and do nothing else.")
	idle(r)

	r = move("codex", codexArgs, "MPL")
	idle(r)
	t.Logf("codex, back again:\n%s", strings.Join(r.Render(false, nil, nil), "\n"))
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("an agent wrote %v before the user answered", left)
	}
}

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
	l := newLiveHandoff(t)

	r := l.move("codex", liveCodexArgs, "heron17")
	l.idle(r)
	typeCodex(t, r, "Decision: the tool is written in Zig. Reply with OK and do nothing else.")
	l.idle(r)

	r = l.move("claude", nil, "Zig")
	l.idle(r)
	typeCodex(t, r, "Decision: the licence is MPL. Reply with OK and do nothing else.")
	l.idle(r)

	r = l.move("codex", liveCodexArgs, "MPL")
	l.idle(r)
	t.Logf("codex, back again:\n%s", strings.Join(r.Render(false, nil, nil), "\n"))
	l.wroteNothing()
}

// TestLiveHandoffThroughCathode needs a cathode that takes a first prompt.
func TestLiveHandoffThroughCathode(t *testing.T) {
	l := newLiveHandoff(t)

	// The end of a turn is a line cathode draws itself, so it cannot come from
	// the note.
	r := l.move("cathode", nil, "—done·")
	t.Logf("cathode:\n%s", strings.Join(r.Render(false, nil, nil), "\n"))
	typeCodex(t, r, "Decision: the tool is written in Zig. Reply with ZIG-NOTED and do nothing else.")
	// Twice on the screen: in the request, and then in the reply.
	for end := time.Now().Add(60 * time.Second); strings.Count(codexFrame(r), "ZIG-NOTED") < 2; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no reply:\n%s", strings.Join(r.Render(false, nil, nil), "\n"))
		}
	}
	time.Sleep(time.Second) // the reply is recorded as the turn ends

	l.idle(l.move("codex", liveCodexArgs, "Zig"))
	l.wroteNothing()
}

var liveCodexArgs = []string{"-c", "check_for_update_on_startup=false", "--dangerously-bypass-hook-trust"}

// liveHandoff is one session, with a conversation claude has had in it.
type liveHandoff struct {
	t    *testing.T
	m    Model
	sess *store.Session
	c    *coord.Coordinator
}

func newLiveHandoff(t *testing.T) *liveHandoff {
	t.Helper()
	if os.Getenv("DECK_LIVE") == "" {
		t.Skip("set DECK_LIVE=1 to run; this test drives the real CLIs")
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
	l := &liveHandoff{t: t, m: sized(New(st, "claude", nil), 160, 50), sess: sess, c: c}
	l.m.screen, l.m.coord = screenSession, c
	t.Cleanup(func() { l.m.Close() })

	first := exec.Command("claude", "-p", "We will build a command line tool named heron17. Nothing is built yet. Reply with OK.")
	first.Dir, first.Env = dir, agent.ScrubbedEnv()
	if out, err := first.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return l
}

// move switches the session to another agent, and waits until its screen shows
// want.
func (l *liveHandoff) move(to string, args []string, want string) *agent.Runner {
	l.t.Helper()
	if r := l.m.runners[l.sess.ID]; r != nil {
		r.Stop()
	}
	l.m.agentArgs = args
	next, cmd := pick(l.m, l.sess, to)
	if l.m = next; len(l.m.handoffs) != 1 {
		l.t.Fatalf("no handoff to %s: %s %v", to, l.m.notice, l.m.fault)
	}
	l.m = update(l.m, cmd())
	if l.m.fault != nil || !strings.Contains(l.m.notice, "handed over a note") {
		l.t.Fatalf("notice %q, fault %v", l.m.notice, l.m.fault)
	}
	r := l.m.runners[l.sess.ID]
	// claude asks about a directory it has not been in.
	if awaitCodex(l.t, r, 60*time.Second, want, "Itrustthisfolder") != want {
		for _, key := range []string{"\x1b[B", "\r"} { // the first row is "No, exit"
			time.Sleep(time.Second)
			if err := r.Write([]byte(key)); err != nil {
				l.t.Fatal(err)
			}
		}
		awaitCodex(l.t, r, 60*time.Second, want)
	}
	return r
}

// idle waits for a turn to run and end. A prompt typed during a turn waits for
// it, and stopping the agent then loses the prompt.
func (l *liveHandoff) idle(r *agent.Runner) {
	l.t.Helper()
	c := &liveCodex{c: l.c, sess: *l.sess}
	c.awaitState(l.t, r, coord.StateWorking)
	c.awaitState(l.t, r, coord.StateIdle)
}

func (l *liveHandoff) wroteNothing() {
	l.t.Helper()
	if left, _ := os.ReadDir(l.sess.Dir); len(left) != 0 {
		l.t.Errorf("an agent wrote %v before the user answered", left)
	}
}

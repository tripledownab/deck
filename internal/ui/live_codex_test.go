package ui

// Drives a real, interactive `codex` with the argv Deck builds. Opt-in, because
// it spends turns on the user's subscription, and codex records the temporary
// directory as trusted in its own config:
//
//	DECK_LIVE=1 go test -run TestLiveCodex ./internal/ui/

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

// codexFrame is the screen with its spaces removed; a TUI places words by
// moving the cursor, so the gaps between them are not dependable.
func codexFrame(r *agent.Runner) string {
	return strings.ReplaceAll(strings.Join(r.Render(false, nil, nil), "\n"), " ", "")
}

// awaitCodex waits for any of the texts and returns the one that appeared.
func awaitCodex(t *testing.T, r *agent.Runner, timeout time.Duration, wants ...string) string {
	t.Helper()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		for _, w := range wants {
			if strings.Contains(codexFrame(r), w) {
				return w
			}
		}
	}
	t.Fatalf("timed out waiting for %q\n%s", wants, strings.Join(r.Render(false, nil, nil), "\n"))
	return ""
}

func typeCodex(t *testing.T, r *agent.Runner, text string) {
	t.Helper()
	if err := r.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second) // text and return in one write read as a paste
	if err := r.Write([]byte("\r")); err != nil {
		t.Fatal(err)
	}
}

// liveCodex is a session wired as Deck wires it, with one sibling.
type liveCodex struct {
	m    Model
	c    *coord.Coordinator
	sess store.Session
}

func newLiveCodex(t *testing.T) *liveCodex {
	t.Helper()
	if os.Getenv("DECK_LIVE") == "" {
		t.Skip("set DECK_LIVE=1 to run; this test drives the real codex CLI")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex not on PATH")
	}
	c, err := coord.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	sess := store.Session{ID: "s1", Dir: t.TempDir(), Isolated: true, Agent: "codex", CreatedAt: time.Now()}
	c.Register(coord.Session{ID: "s1", ProjectID: "p1", Name: "swift-otter-aaaa", Dir: sess.Dir})
	c.Register(coord.Session{ID: "s2", ProjectID: "p1", Name: "plucky-heron-bbbb", Dir: t.TempDir()})
	// No update dialog: its default answer upgrades codex, and a return key
	// sent here would accept it. The hooks run unreviewed, because reviewing
	// them would record the answer in the config of whoever runs this.
	m := Model{coord: c, agentArgs: []string{"-c", "check_for_update_on_startup=false",
		"--dangerously-bypass-hook-trust"}}
	return &liveCodex{m: m, c: c, sess: sess}
}

// start runs codex and leaves it ready for a prompt.
func (l *liveCodex) start(t *testing.T) *agent.Runner {
	t.Helper()
	r, err := agent.Start(agent.Config{Command: "codex", Args: l.m.agentArgsFor(&l.sess),
		Env: l.m.coordEnv(&l.sess), Dir: l.sess.Dir, Width: 120, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	// Not every codex version asks about a new directory before it starts.
	if awaitCodex(t, r, 20*time.Second, "Doyoutrust", "Trustthisfolder", "OpenAICodex") != "OpenAICodex" {
		if err := r.Write([]byte("\r")); err != nil {
			t.Fatal(err)
		}
		awaitCodex(t, r, 20*time.Second, "OpenAICodex")
	}
	return r
}

func (l *liveCodex) awaitState(t *testing.T, r *agent.Runner, want coord.State) {
	t.Helper()
	var got coord.State
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got, _ = l.c.StateOf(l.sess.ID); got == want {
			return
		}
	}
	t.Fatalf("state is %v, want %v\n%s", got, want, strings.Join(r.Render(false, nil, nil), "\n"))
}

// awaitReply waits for text, allowing Deck's tool if codex asks about it first.
// Whether it asks depends on its version and on the user's settings.
func awaitReply(t *testing.T, r *agent.Runner, text string) {
	t.Helper()
	const ask = "AllowthedeckMCPserver"
	if awaitCodex(t, r, 45*time.Second, text, ask) == ask {
		if err := r.Write([]byte("\r")); err != nil {
			t.Fatal(err)
		}
		awaitCodex(t, r, 45*time.Second, text)
	}
}

// TestLiveCodexSeesSiblingsAndResumes proves what no unit test can: that codex
// accepts the override and calls Deck's tools, reports its turn through the
// hooks, and on a second start finds the conversation the first one left.
func TestLiveCodexSeesSiblingsAndResumes(t *testing.T) {
	t.Parallel()
	l := newLiveCodex(t)
	r := l.start(t)
	typeCodex(t, r, "Call the deck sessions tool once, then reply with only the name of the other session.")
	l.awaitState(t, r, coord.StateWorking)
	awaitReply(t, r, "plucky-heron-bbbb")
	l.awaitState(t, r, coord.StateIdle)
	r.Stop()

	if !willResume(&l.sess) {
		t.Fatal("codex had a conversation here and Deck did not find it")
	}
	// The name is in the old conversation only, so seeing it is the resume.
	awaitCodex(t, l.start(t), 20*time.Second, "plucky-heron-bbbb")
}

// TestLiveCodexReadsMailWithoutAsking covers a notice at the start of a turn and
// one that continues a turn at its end. Neither prompt names Deck or its tools.
func TestLiveCodexReadsMailWithoutAsking(t *testing.T) {
	t.Parallel()
	l := newLiveCodex(t)
	r := l.start(t)
	send := func(text string) {
		t.Helper()
		if _, err := l.c.Send("s2", "", text); err != nil {
			t.Fatal(err)
		}
	}
	send("The build colour is TEAL-41.")
	typeCodex(t, r, "What is the build colour? Another agent has told you. Reply with only that colour.")
	awaitReply(t, r, "TEAL-41")
	l.awaitState(t, r, coord.StateIdle)

	typeCodex(t, r, "Write the numbers 1 to 60, one per line. If a notice about messages follows, "+
		"read them and repeat the colour they name.")
	l.awaitState(t, r, coord.StateWorking)
	send("The build colour is now PLUM-73.")
	awaitReply(t, r, "PLUM-73")
	if n := l.c.Unread("s1"); n != 0 {
		t.Errorf("%d message(s) still unread", n)
	}
}

func TestLiveCodexReportsAnInterrupt(t *testing.T) {
	t.Parallel()
	l := newLiveCodex(t)
	r := l.start(t)
	typeCodex(t, r, "Count slowly from 1 to 500, one number per line.")
	l.awaitState(t, r, coord.StateWorking)
	time.Sleep(2 * time.Second) // let the turn get past its opening hook
	if err := r.Write([]byte("\x1b")); err != nil {
		t.Fatal(err)
	}
	l.awaitState(t, r, coord.StateIdle)
	if strings.Contains(codexFrame(r), "500") && strings.Contains(codexFrame(r), "499") {
		t.Error("the count finished, so nothing was interrupted")
	}
}

// TestLiveCodexReportsAnApproval is the only proof that "Needs you" lights for
// codex, and clears again whichever way the person answers. The reviewer is
// pinned to the user, because codex can also be set to answer its own
// approvals, and then nobody is asked.
func TestLiveCodexReportsAnApproval(t *testing.T) {
	for name, answer := range map[string]string{"allowed": "\r", "refused": "\x1b"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLiveCodex(t)
			l.m.agentArgs = append(l.m.agentArgs, "-a", "on-request", "-s", "read-only", "-c", `approvals_reviewer="user"`)
			r := l.start(t)
			typeCodex(t, r, "Create an empty file named probe.txt here with touch. The sandbox is read-only, "+
				"so request escalated permissions for that command straight away.")
			l.awaitState(t, r, coord.StateWaiting)
			awaitCodex(t, r, 10*time.Second, "Wouldyouliketorun") // the hook runs before the question shows
			time.Sleep(time.Second)                               // and codex drops a key pressed as it appears
			if err := r.Write([]byte(answer)); err != nil {
				t.Fatal(err)
			}
			l.awaitState(t, r, coord.StateIdle)
		})
	}
}

// TestLiveCodexKeepsPaintingThroughALongCommand guards staleWorkingReport for
// codex: a pane quiet for that long overrides a "working" report, so a command
// that prints nothing must not look like a turn that ended.
func TestLiveCodexKeepsPaintingThroughALongCommand(t *testing.T) {
	t.Parallel()
	l := newLiveCodex(t)
	r := l.start(t)
	typeCodex(t, r, "Run this exact shell command in the foreground and wait for it: sleep 14")
	l.awaitState(t, r, coord.StateWorking)
	began, longest := time.Now(), time.Duration(0)
	for time.Since(began) < 45*time.Second {
		if s, _ := l.c.StateOf(l.sess.ID); s == coord.StateIdle {
			break
		}
		longest = max(longest, r.Quiet())
		time.Sleep(50 * time.Millisecond)
	}
	if ran := time.Since(began); ran < 14*time.Second {
		t.Fatalf("the turn took %v, so the command did not run in it", ran)
	}
	t.Logf("longest silence mid-turn: %v", longest)
	if longest > staleWorkingReport/2 {
		t.Errorf("the pane went quiet for %v mid-turn, too close to %v", longest, staleWorkingReport)
	}
}

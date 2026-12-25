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

// TestLiveCodexSeesSiblingsAndResumes proves what no unit test can: that codex
// accepts the override and calls Deck's tools, and that a second start finds
// the conversation the first one left.
func TestLiveCodexSeesSiblingsAndResumes(t *testing.T) {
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

	// No update dialog: its default answer upgrades codex, and the return key
	// below would accept it.
	m := Model{coord: c, agentArgs: []string{"-c", "check_for_update_on_startup=false"}}
	start := func() *agent.Runner {
		r, err := agent.Start(agent.Config{Command: "codex", Args: m.agentArgsFor(&sess),
			Dir: sess.Dir, Width: 120, Height: 40})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Stop)
		return r
	}

	r := start()
	// Not every codex version asks about a new directory before it starts.
	if awaitCodex(t, r, 20*time.Second, "Doyoutrust", "OpenAICodex") == "Doyoutrust" {
		if err := r.Write([]byte("\r")); err != nil {
			t.Fatal(err)
		}
		awaitCodex(t, r, 20*time.Second, "OpenAICodex")
	}
	typeCodex(t, r, "Call the deck sessions tool once, then reply with only the name of the other session.")
	// codex may ask before it calls a tool; the first choice allows it once.
	if awaitCodex(t, r, 60*time.Second, "plucky-heron-bbbb", "Allow") == "Allow" {
		t.Logf("codex asked first:\n%s", strings.Join(r.Render(false, nil, nil), "\n"))
		if err := r.Write([]byte("\r")); err != nil {
			t.Fatal(err)
		}
		awaitCodex(t, r, 60*time.Second, "plucky-heron-bbbb")
	}
	r.Stop()

	if !willResume(&sess) {
		t.Fatal("codex had a conversation here and Deck did not find it")
	}
	// The name is in the old conversation only, so seeing it is the resume.
	awaitCodex(t, start(), 20*time.Second, "plucky-heron-bbbb")
}

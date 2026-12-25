package ui

// What a codex session is started with: the coordination override, and resume
// only where codex has a conversation of its own to resume.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tripledownab/deck/internal/coord"
	"github.com/tripledownab/deck/internal/store"
)

// writeRollout records a codex conversation the way codex files one, and returns
// its id. source is raw JSON, because codex writes an object for a subagent.
func writeRollout(t *testing.T, home, dir, source string, day time.Time) string {
	t.Helper()
	folder := filepath.Join(home, "sessions", day.Format("2006/01/02"))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("id-%d", time.Now().UnixNano())
	line := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"source":%s}}`+"\n{}\n", id, dir, source)
	name := "rollout-" + id + ".jsonl"
	if err := os.WriteFile(filepath.Join(folder, name), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return id
}

// realDir is a temporary directory as codex records it, symlinks resolved.
func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCodexResumesOnlyItsOwnConversation(t *testing.T) {
	now := time.Now()
	dir, other := realDir(t), realDir(t)
	link := filepath.Join(realDir(t), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, ranIn, source string
		day                 time.Time
		sess                store.Session
		want                bool
	}{
		{"its own", dir, `"cli"`, now, store.Session{Dir: dir, Isolated: true}, true},
		{"through a symlink", dir, `"cli"`, now, store.Session{Dir: link, Isolated: true}, true},
		{"another directory", other, `"cli"`, now, store.Session{Dir: dir, Isolated: true}, false},
		{"a codex exec run", dir, `"exec"`, now, store.Session{Dir: dir, Isolated: true}, false},
		{"a subagent", dir, `{"subagent":"review"}`, now, store.Session{Dir: dir, Isolated: true}, false},
		{"another program's conversation", dir, `"vscode"`, now, store.Session{Dir: dir, Isolated: true}, false},
		{"filed a day early", dir, `"cli"`, now.AddDate(0, 0, -1), store.Session{Dir: dir, Isolated: true}, true},
		{"before the session", dir, `"cli"`, now.AddDate(0, 0, -9), store.Session{Dir: dir, Isolated: true}, false},
		{"the project directory", dir, `"cli"`, now, store.Session{Dir: dir}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("CODEX_HOME", home)
			writeRollout(t, home, tc.ranIn, tc.source, tc.day)
			tc.sess.Agent, tc.sess.CreatedAt = "codex", now
			if got := willResume(&tc.sess); got != tc.want {
				t.Errorf("willResume = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCodexArgs pins the order as well as the content: resume is a subcommand,
// so the user's own flags and the override have to come before it.
func TestCodexArgs(t *testing.T) {
	c, err := coord.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	sess := store.Session{ID: "s1", Dir: realDir(t), Isolated: true, Agent: "codex", CreatedAt: time.Now()}
	m := Model{coord: c, agentArgs: []string{"--search"}}

	fresh := m.agentArgsFor(&sess)
	if len(fresh) != 3 || fresh[0] != "--search" || fresh[1] != "-c" ||
		!strings.HasPrefix(fresh[2], `mcp_servers.deck.url="http://127.0.0.1:`) ||
		!strings.HasSuffix(fresh[2], `/mcp/s1"`) {
		t.Errorf("args = %q", fresh)
	}

	id := writeRollout(t, home, sess.Dir, `"cli"`, time.Now())
	if got, want := m.agentArgsFor(&sess), append(fresh, "resume", id); !slices.Equal(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}

	// codex refuses two resumes, so the user's own one stands alone.
	m.agentArgs = []string{"resume", "--last"}
	if got := m.agentArgsFor(&sess); len(got) != 4 || got[2] != "-c" {
		t.Errorf("args = %q, want the user's resume and the override only", got)
	}
}

// TestCodexResumesTheNewestConversation covers both orders: within a day, and
// past a day folder older than the session, which ends the search.
func TestCodexResumesTheNewestConversation(t *testing.T) {
	home, dir, now := t.TempDir(), realDir(t), time.Now()
	t.Setenv("CODEX_HOME", home)
	writeRollout(t, home, dir, `"cli"`, now.AddDate(0, 0, -40))
	writeRollout(t, home, dir, `"cli"`, now.AddDate(0, 0, -1))
	writeRollout(t, home, dir, `"cli"`, now)
	want := writeRollout(t, home, dir, `"cli"`, now)
	writeRollout(t, home, dir, `"vscode"`, now)
	if got := codexConversation(dir, now.AddDate(0, 0, -5)); got != want {
		t.Errorf("resumes %q, want the newest, %q", got, want)
	}
}

// TestCodexTranscriptReadWhileBeingWritten guards the cache: a first line that
// was incomplete when the pane asked must be read again, not remembered.
func TestCodexTranscriptReadWhileBeingWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-1.jsonl")
	line := `{"payload":{"id":"a","cwd":"/work","source":"cli"}}`
	if err := os.WriteFile(path, []byte(line[:20]), 0o600); err != nil {
		t.Fatal(err)
	}
	if codexOriginOf(path) != (codexOrigin{}) {
		t.Fatal("half a line was taken for a conversation")
	}
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if codexOriginOf(path).ID != "a" {
		t.Error("the finished line was not read")
	}
}

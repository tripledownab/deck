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
	"github.com/tripledownab/deck/internal/gittest"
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
	if len(fresh) < 3 || fresh[0] != "--search" || fresh[1] != "-c" ||
		!strings.HasPrefix(fresh[2], `mcp_servers.deck.url="http://127.0.0.1:`) ||
		!strings.HasSuffix(fresh[2], `/mcp/s1"`) {
		t.Errorf("args = %q", fresh)
	}

	if !slices.Equal(fresh[3:], coord.CodexHookArgs()) {
		t.Errorf("args after the server are %q, want the hooks", fresh[3:])
	}

	id := writeRollout(t, home, sess.Dir, `"cli"`, time.Now())
	if got, want := m.agentArgsFor(&sess), append(fresh, "resume", id); !slices.Equal(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}

	// codex refuses two resumes, so the user's own one stands alone.
	m.agentArgs = []string{"resume", "--last"}
	if got, want := m.agentArgsFor(&sess), append([]string{"resume", "--last"}, fresh[1:]...); !slices.Equal(got, want) {
		t.Errorf("args = %q, want %q", got, want)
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

// TestCodexStartsIdleAndWired covers what start adds around the argv: codex
// reports nothing before its first prompt, so Deck says it is idle, and the
// hooks find their address in the environment.
func TestCodexStartsIdleAndWired(t *testing.T) {
	fakeBin(t, map[string]string{"codex": "#!/bin/sh\necho \"at=$DECK_HOOKS_URL\"\nexec /bin/sleep 30\n"})
	st := &store.State{}
	p := st.AddProject(store.Project{Name: "demo", Path: t.TempDir()})
	sess := st.AddSession(store.Session{ProjectID: p.ID, Name: "s", Agent: "codex", Dir: t.TempDir()})
	c, err := coord.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	m := sized(New(st, "codex", nil), 160, 30)
	m.coord = c
	t.Cleanup(func() { m.Close() })

	next, _ := m.start(sess, "")
	m = next.(Model)
	if m.fault != nil {
		t.Fatal(m.fault)
	}
	if got, ok := c.StateOf(sess.ID); !ok || got != coord.StateIdle {
		t.Errorf("state = %v, reported %v; want Idle", got, ok)
	}
	want := "/hooks/" + sess.ID
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		screen := strings.Join(m.runners[sess.ID].Render(false, nil, nil), "")
		if strings.Contains(screen, "at=http://127.0.0.1:") && strings.Contains(screen, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the agent was not given its hook address:\n%s", screen)
		}
	}
}

// TestACodexSessionIsReviewedByCodex starts the session as Deck does, because
// the coordinator only knows which reviewer to use from what start tells it.
func TestACodexSessionIsReviewedByCodex(t *testing.T) {
	path := os.Getenv("PATH")
	bin := fakeBin(t, map[string]string{
		"codex": `#!/bin/sh
[ "$1" = exec ] || exec sleep 30
cat >/dev/null
echo '{"type":"item.completed","item":{"type":"agent_message","text":"by codex"}}'
echo '{"type":"turn.completed","usage":{"output_tokens":7}}'
`,
		"claude": "#!/bin/sh\nexit 1\n",
	})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+path)
	repo, head := gittest.RepoWith(t, "router.go", "package gateway\n")
	if err := os.WriteFile(filepath.Join(repo, "router.go"), []byte("package gateway // changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := &store.State{}
	p := st.AddProject(store.Project{Name: "demo", Path: repo})
	sess := st.AddSession(store.Session{ProjectID: p.ID, Name: "s", Agent: "codex", Dir: t.TempDir()})
	c, err := coord.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	m := sized(New(st, "codex", nil), 120, 30)
	m.coord = c
	t.Cleanup(func() { m.Close() })
	next, _ := m.start(sess, "")
	if m = next.(Model); m.fault != nil {
		t.Fatal(m.fault)
	}
	c.Register(coord.Session{ID: "them", ProjectID: p.ID, Name: "wily-crane-bbbb", Dir: repo, Isolated: true, BaseRef: head})

	job, err := c.Analyse(sess.ID, "wily-crane-bbbb", "")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); job.State == coord.JobRunning && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		if job, err = c.Analysis(sess.ID, job.ID); err != nil {
			t.Fatal(err)
		}
	}
	if job.Answer != "by codex" {
		t.Errorf("job = %+v, want codex's answer", job)
	}
}

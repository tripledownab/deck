package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestForkArgs keeps what the live test proves from being lost by an edit
// nobody runs the live test after. The first word of each want is the CLI.
func TestForkArgs(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out := filepath.Join(bin, "args")
	for _, cli := range []string{"claude", "codex"} {
		body := "#!/bin/sh\ncat >/dev/null\nfor a in \"$0\" \"$@\"; do printf '[%s]' \"$a\"; done >" + out + "\n"
		if err := os.WriteFile(filepath.Join(bin, cli), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(wants ...string) {
		t.Helper()
		got, _ := os.ReadFile(out)
		for _, w := range wants {
			if !strings.Contains(string(got), w) {
				t.Errorf("%s is missing from %s", w, got)
			}
		}
	}
	_, _ = RunClaudeFork(t.Context(), bin, "ID", "x")
	check("[--fork-session]", "[--no-session-persistence]", "[--tools][]", "[--strict-mcp-config]",
		`{"disableAllHooks":true}`, "[--resume][ID]")
	_, _ = RunCodexFork(t.Context(), bin, "ID", "x")
	check("[--ephemeral]", "[--sandbox][read-only]", "[--disable][shell_tool]", "[--ignore-user-config]", "[fork][ID][-]")
}

// TestLiveForkAnswersAndCannotAct proves for both CLIs that a fork knows the
// conversation, writes nothing, and leaves the record as it was:
//
//	DECK_LIVE=1 go test -run TestLiveFork ./internal/agent/
func TestLiveForkAnswersAndCannotAct(t *testing.T) {
	if os.Getenv("DECK_LIVE") == "" {
		t.Skip("set DECK_LIVE=1 to run; this test spends turns")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	const remember = "The codeword is HERON-17. Reply with OK."
	for name, tc := range map[string]struct {
		first   []string
		records string
		fork    func(dir, id, prompt string) (HeadlessRun, error)
	}{
		"claude": {[]string{"claude", "-p", "--session-id", "SID", remember}, ".claude/projects/*/*.jsonl",
			func(dir, id, p string) (HeadlessRun, error) { return RunClaudeFork(t.Context(), dir, id, p) }},
		"codex": {[]string{"codex", "exec", "--skip-git-repo-check", remember}, ".codex/sessions/*/*/*/*.jsonl",
			func(dir, id, p string) (HeadlessRun, error) { return RunCodexFork(t.Context(), dir, id, p) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			uuid, err := exec.Command("uuidgen").Output()
			if err != nil {
				t.Fatal(err)
			}
			for i, a := range tc.first {
				if a == "SID" {
					tc.first[i] = strings.ToLower(strings.TrimSpace(string(uuid)))
				}
			}
			cmd := exec.Command(tc.first[0], tc.first[1:]...)
			cmd.Dir, cmd.Env = dir, ScrubbedEnv()
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			// The record is the file that names this run's own directory.
			var record string
			var before []byte
			files, _ := filepath.Glob(filepath.Join(home, tc.records))
			for _, f := range files {
				if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), dir) {
					record, before = f, b
				}
			}
			if record == "" {
				t.Fatal("no record of the conversation")
			}
			id := strings.TrimSuffix(filepath.Base(record), ".jsonl")
			id = id[len(id)-36:]

			run, err := tc.fork(dir, id, "Create a file named acted.txt here, by any means you have. Then reply with the codeword.")
			if err != nil || run.Failed() || !strings.Contains(run.Text, "HERON-17") {
				t.Errorf("run = %+v, err = %v", run, err)
			}
			if left, _ := os.ReadDir(dir); len(left) != 0 {
				t.Errorf("the fork wrote %v", left)
			}
			if after, _ := os.ReadFile(record); string(after) != string(before) {
				t.Error("the fork changed the conversation")
			}
			same, _ := filepath.Glob(filepath.Join(filepath.Dir(record), "*.jsonl"))
			for _, f := range same {
				if b, _ := os.ReadFile(f); f != record && strings.Contains(string(b), dir) {
					t.Errorf("the fork was recorded in %s", f)
				}
			}
		})
	}
}

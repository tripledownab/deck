package coord

// The hooks codex is started with, run as codex runs them: the command through
// a shell, with the event on stdin.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// runCodexHook runs the command registered for event and returns its stdout.
func runCodexHook(t *testing.T, env, event, in string) string {
	t.Helper()
	command := regexp.MustCompile(`command=("(?:[^"\\]|\\.)*")`)
	for _, arg := range CodexHookArgs() {
		if !strings.HasPrefix(arg, "hooks."+event+"=") {
			continue
		}
		line, err := strconv.Unquote(command.FindStringSubmatch(arg)[1])
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", line)
		// A proxy and a curlrc that would each break the call if curl used them.
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".curlrc"), []byte("output = /dev/null\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(os.Environ(), env, "http_proxy=http://127.0.0.1:9", "CURL_HOME="+home)
		cmd.Stdin = strings.NewReader(in)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s hook failed: %v", event, err)
		}
		return string(out)
	}
	t.Fatalf("no hook registered for %s", event)
	return ""
}

func TestCodexHooksReportEachState(t *testing.T) {
	c := start(t)
	twoSessions(t, c)
	for _, step := range []struct {
		event string
		want  State
	}{
		{"UserPromptSubmit", StateWorking},
		{"PermissionRequest", StateWaiting},
		{"PostToolUse", StateWorking},
		{"Stop", StateIdle},
		{"UserPromptSubmit", StateWorking},
		{"Interrupt", StateIdle},
	} {
		if out := runCodexHook(t, c.CodexHookEnv("s1"), step.event, "{}"); out != "" {
			t.Errorf("%s answered %q with no mail waiting", step.event, out)
		}
		if got, _ := c.StateOf("s1"); got != step.want {
			t.Errorf("after %s the state is %v, want %v", step.event, got, step.want)
		}
	}
}

// TestCodexHooksAreTheSameEveryTime: codex asks the user to review a hook that
// changed, so nothing about a session or a run may reach the arguments.
func TestCodexHooksAreTheSameEveryTime(t *testing.T) {
	a, b := start(t), start(t)
	if a.CodexHookEnv("s1") == b.CodexHookEnv("s1") {
		t.Fatal("two servers share an address, so this proves nothing")
	}
	args := strings.Join(CodexHookArgs(), " ")
	if strings.Contains(args, "127.0.0.1") || !slices.Equal(CodexHookArgs(), CodexHookArgs()) {
		t.Errorf("the hooks vary: %s", args)
	}
}

func TestCodexHookOutlivingDeckIsSilent(t *testing.T) {
	c := start(t)
	env := c.CodexHookEnv("s1")
	_ = c.Close()
	if out := runCodexHook(t, env, "Stop", "{}"); out != "" {
		t.Errorf("a hook with no Deck to answer printed %q", out)
	}
}

// TestCodexIsToldOfMailAndNeverHandedIt: codex gives hook text the authority of
// its developer or the user, so neither a message nor its sender may be in it,
// and the mail stays in the box for the inbox tool.
func TestCodexIsToldOfMailAndNeverHandedIt(t *testing.T) {
	for _, event := range []string{"UserPromptSubmit", "PostToolUse", "Stop"} {
		c := start(t)
		twoSessions(t, c)
		if _, err := c.Send("s2", "", "TAKE-THE-LEXER"); err != nil {
			t.Fatal(err)
		}
		out := runCodexHook(t, c.CodexHookEnv("s1"), event, "{}")
		var reply struct {
			Decision, Reason   string
			HookSpecificOutput struct{ HookEventName, AdditionalContext string }
		}
		if err := json.Unmarshal([]byte(out), &reply); err != nil {
			t.Fatalf("%s: %v: %q", event, err, out)
		}
		text, named := reply.HookSpecificOutput.AdditionalContext, reply.HookSpecificOutput.HookEventName == event
		if event == "Stop" {
			text, named = reply.Reason, reply.Decision == "block"
		}
		if !named || !strings.Contains(text, "1 message(s)") || !strings.Contains(text, "inbox") {
			t.Errorf("%s: reply = %s", event, out)
		}
		if strings.Contains(out, "TAKE-THE-LEXER") || strings.Contains(out, "wily-crane-bbbb") {
			t.Errorf("%s: another agent's words in a hook reply: %s", event, out)
		}
		if got, _ := c.StateOf("s1"); c.Unread("s1") != 1 || got != StateWorking {
			t.Errorf("%s: unread %d, state %v; want 1 and Working", event, c.Unread("s1"), got)
		}
	}
}

// TestCodexAnnouncesOnce: a tool result repeats nothing already said, and a
// turn is continued once, or an agent that ignores the notice never stops.
func TestCodexAnnouncesOnce(t *testing.T) {
	c := start(t)
	twoSessions(t, c)
	send := func() {
		if _, err := c.Send("s2", "", "hello"); err != nil {
			t.Fatal(err)
		}
	}
	tells := func(kind, in string) bool { return len(postHookBody(t, c, kind, in)) > 0 }

	send()
	if !tells("codex-tool", "{}") || tells("codex-tool", "{}") {
		t.Error("want one notice for one message across two tool calls")
	}
	send()
	if !tells("codex-tool", "{}") {
		t.Error("a second message was not announced")
	}
	if !tells("codex-stop", "{}") {
		t.Error("the turn ended with mail waiting and nothing said so")
	}
	if tells("codex-stop", `{"stop_hook_active":true}`) {
		t.Error("a continued turn was continued again")
	}
	if got, _ := c.StateOf("s1"); got != StateIdle {
		t.Errorf("state %v after the turn ended, want Idle", got)
	}
}

// TestCodexSubagentSpeaksForNobody: its tool calls neither use up the session's
// notice nor reopen a turn that ended.
func TestCodexSubagentSpeaksForNobody(t *testing.T) {
	c := start(t)
	twoSessions(t, c)
	postHook(t, c, "codex-prompt")
	if _, err := c.Send("s2", "", "hello"); err != nil {
		t.Fatal(err)
	}
	const sub = `{"agent_id":"a1"}`
	if out := postHookBody(t, c, "codex-tool", sub); len(out) != 0 {
		t.Errorf("a subagent was told of the session's mail: %s", out)
	}
	if out := postHook(t, c, "codex-tool"); len(out) == 0 {
		t.Error("the subagent used up the session's notice")
	}
	postHookBody(t, c, "codex-stop", `{"stop_hook_active":true}`)
	postHookBody(t, c, "codex-tool", sub)
	if got, _ := c.StateOf("s1"); got != StateIdle {
		t.Errorf("state = %v, want Idle: the turn is over", got)
	}
}

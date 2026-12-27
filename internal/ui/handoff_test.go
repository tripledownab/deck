package ui

// Handing a conversation over on a switch. Fake CLIs stand in for the agents:
// asked for a note they answer or fail, and otherwise they record their argv.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/tripledownab/deck/internal/store"
)

const (
	writesNote = `case " $* " in *" --fork-session "*) /bin/cat >/dev/null; echo "$*" >"$0.asked"
echo '{"type":"result","result":"THE-NOTE","total_cost_usd":0.25}'; exit 0;; esac
`
	refusesNote = `case " $* " in *" --fork-session "*) /bin/cat >/dev/null
echo '{"type":"result","is_error":true,"subtype":"error","result":"usage limit reached"}'; exit 1;; esac
`
	neverAnswers = `case " $* " in *" --fork-session "*) exec /bin/sleep 30;; esac
`
	recordsArgs = `printf '%s\n' "$@" >"$0.tmp"; /bin/mv "$0.tmp" "$0.args"; exec /bin/sleep 30
`
)

// switching is a session whose claude has exited, leaving a conversation, on a
// machine where claude behaves as given.
func switching(t *testing.T, claude string, isolated bool) (m Model, sess *store.Session, bin string) {
	t.Helper()
	m, sess = oneSession(t, "claude")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	sess.Isolated, sess.CreatedAt = isolated, time.Now().Add(-time.Hour)
	exited := startAgent(t, sess.Dir, "exit 0")
	waitExited(t, exited)
	m.runners[sess.ID], m.ranSince[sess.ID] = exited, agentRun{sess.Dir, exited.Started()}
	writeClaude(t, sess.Dir, "conv-1", time.Now(),
		`{"type":"user","message":{"role":"user","content":"BUILD-THE-GATE"}}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"HIDDEN-META"}}`,
		`{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":"HIDDEN-SUBAGENT"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"HIDDEN"},{"type":"text","text":"GATE-HALF-DONE"}]}}`)
	bin = fakeBin(t, map[string]string{"claude": "#!/bin/sh\n" + claude + recordsArgs, "codex": "#!/bin/sh\n" + recordsArgs})
	return m, sess, bin
}

// writeClaude records a claude conversation, last changed at the given time.
func writeClaude(t *testing.T, dir, id string, changed time.Time, lines ...string) {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(os.Getenv("HOME"), ".claude", "projects", claudeSlug(real))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, id+".jsonl")
	if err := os.WriteFile(path, []byte(`{"cwd":"`+real+`"}`+"\n"+strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
}

// pick chooses an agent from the list for the session.
func pick(m Model, sess *store.Session, agentCmd string) (Model, tea.Cmd) {
	m.pickerSubject = sess.ID
	next, cmd := m.agentPicked(agentCmd)
	return next.(Model), cmd
}

func update(m Model, msg tea.Msg) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

// startedArgs waits for a fake agent to say what it was started with.
func startedArgs(t *testing.T, bin, name string) string {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(bin, name+".args")); err == nil {
			return string(b)
		}
	}
	t.Fatalf("%s never started", name)
	return ""
}

func TestASwitchHandsOverANote(t *testing.T) {
	m, sess, bin := switching(t, writesNote, true)
	old := m.runners[sess.ID]
	m, cmd := pick(m, sess, "codex")
	if m.runners[sess.ID] != old || !strings.Contains(m.renderPane(100, 12), "claude is writing a handoff note for codex") {
		t.Fatalf("codex did not wait for the note:\n%s", m.renderPane(100, 12))
	}
	m = update(m, cmd())

	args := startedArgs(t, bin, "codex")
	if !strings.HasPrefix(args, "--\nYou are taking over this work from another agent, claude.") || !strings.Contains(args, "THE-NOTE") {
		t.Errorf("codex was started with %q", args)
	}
	asked, _ := os.ReadFile(filepath.Join(bin, "claude.asked"))
	if !strings.Contains(string(asked), "--resume conv-1") {
		t.Errorf("claude was asked with %q, not about its conversation", asked)
	}
	if !m.attached || !strings.Contains(m.notice, "handed over a note ($0.25)") {
		t.Errorf("attached %v, notice %q", m.attached, m.notice)
	}
	saved, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Session(sess.ID); got.Agent != "codex" || got.SwitchedFrom != "" {
		t.Errorf("saved agent %q, switched from %q", got.Agent, got.SwitchedFrom)
	}
}

func TestTheMessagesGoWhenThereIsNoNote(t *testing.T) {
	m, sess, bin := switching(t, refusesNote, true)
	m, cmd := pick(m, sess, "codex")
	m = update(m, cmd())
	args := startedArgs(t, bin, "codex")
	for _, want := range []string{"It left no note", "user: BUILD-THE-GATE", "assistant: GATE-HALF-DONE"} {
		if !strings.Contains(args, want) {
			t.Errorf("codex was not given %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "HIDDEN") {
		t.Errorf("handed over something neither of them said to the other:\n%s", args)
	}
	if !strings.Contains(m.notice, "usage limit reached") {
		t.Errorf("notice = %q, want why there is no note", m.notice)
	}
}

func TestEnterStartsWithoutWaitingForTheNote(t *testing.T) {
	for name, prefixed := range map[string]bool{"↵": false, "^g ↵": true} {
		t.Run(name, func(t *testing.T) {
			m, sess, bin := switching(t, neverAnswers, true)
			m, cmd := pick(m, sess, "codex")
			got := make(chan tea.Msg, 1)
			go func() { got <- cmd() }()
			if prefixed {
				m = sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlG})
			}
			m = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
			select {
			case msg := <-got:
				m = update(m, msg)
			case <-time.After(5 * time.Second):
				t.Fatal("↵ did not end the wait")
			}
			if args := startedArgs(t, bin, "codex"); !strings.Contains(args, "GATE-HALF-DONE") {
				t.Errorf("codex was started with %q", args)
			}
			if !strings.Contains(m.notice, "not waited for") {
				t.Errorf("notice = %q", m.notice)
			}
		})
	}
}

// TestXCancelsTheSwitch for both ways to switch, and with a save made during
// the wait, which must not write down a switch that then does not happen.
func TestXCancelsTheSwitch(t *testing.T) {
	for name, inForm := range map[string]bool{"in the list": false, "in the form": true} {
		t.Run(name, func(t *testing.T) {
			m, sess, _ := switching(t, writesNote, true)
			old := m.runners[sess.ID]
			var cmd tea.Cmd
			if inForm {
				next, _ := m.editSession(sess.ID, "work", "codex")
				m = next.(Model)
			}
			m, cmd = pick(m, sess, "codex")
			if err := m.setTitle(sess.ID, "retitled"); err != nil {
				t.Fatal(err)
			}
			m = sendKey(m, typed("x"))
			saved, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []*store.Session{sess, saved.Session(sess.ID)} {
				if m.picker != nil || s.Agent != "claude" || s.SwitchedFrom != "" {
					t.Errorf("picker %v, agent %q, switched from %q", m.picker, s.Agent, s.SwitchedFrom)
				}
			}
			if m = update(m, cmd()); m.runners[sess.ID] != old {
				t.Error("a cancelled switch started an agent")
			}
		})
	}
}

// TestOpeningAWaitingSessionKeepsItsNote: ↵ on the dashboard is "show me", and
// only under the pane does it mean "do not wait".
func TestOpeningAWaitingSessionKeepsItsNote(t *testing.T) {
	m, sess, bin := switching(t, writesNote, true)
	m, cmd := pick(m, sess, "codex")
	m.screen = screenDashboard
	next, _ := m.openFromDashboard()
	if m = next.(Model); m.screen != screenSession {
		t.Fatal("the session did not open")
	}
	update(m, cmd())
	if args := startedArgs(t, bin, "codex"); !strings.Contains(args, "THE-NOTE") {
		t.Errorf("codex was started with %q", args)
	}
}

// TestStoppingFirstStillHandsOver: the form says the old agent runs until it is
// stopped, so stopping it is the expected next step, and it removes the runner.
func TestStoppingFirstStillHandsOver(t *testing.T) {
	m, sess, _ := switching(t, writesNote, false)
	next, _ := m.editSession(sess.ID, "work", "codex")
	m = next.(Model)
	m.stopRunner(sess.ID)
	next, _ = m.attach()
	if m = next.(Model); len(m.handoffs) != 1 {
		t.Errorf("no handoff: %s", m.notice)
	}
}

// TestTheFooterShowsTheOutcome where a narrow terminal cuts the line, and after
// the version check has completed it.
func TestTheFooterShowsTheOutcome(t *testing.T) {
	m, sess, _ := switching(t, writesNote, true)
	sess.Agent = "codex"
	writeRollout(t, os.Getenv("CODEX_HOME"), realOf(t, sess.Dir), `"cli"`, time.Now())
	m, _ = pick(sized(m, 100, 30), sess, "claude")
	next, cmd := m.handoffReady(handoffMsg{id: sess.ID, h: m.handoffs[sess.ID], note: handoffNote{text: "N", cost: "$0.25"}})
	m = next.(Model)
	msg := cmd().(agentVersionMsg)
	msg.info = "2.0.9"
	m = update(m, msg)
	if !strings.Contains(m.View(), "handed over a note ($0.25)") || !strings.Contains(m.notice, "(2.0.9)") {
		t.Errorf("notice %q\n%s", m.notice, m.View())
	}
}

// TestALateNoteTakesNothingFromThePerson: they went to the dashboard, and a
// form there must not lose the keyboard to the agent that starts behind it.
func TestALateNoteTakesNothingFromThePerson(t *testing.T) {
	m, sess, bin := switching(t, writesNote, true)
	m, cmd := pick(m, sess, "codex")
	m.screen = screenDashboard
	m = update(m, cmd())
	startedArgs(t, bin, "codex")
	if m.screen != screenDashboard || m.attached {
		t.Errorf("screen %v, attached %v", m.screen, m.attached)
	}
}

// TestAFormSwitchHandsOverToo: the form only changes what starts next, so the
// handoff has to outlive it, and Deck itself.
func TestAFormSwitchHandsOverToo(t *testing.T) {
	m, sess, bin := switching(t, writesNote, true)
	next, _ := m.editSession(sess.ID, "work", "codex")
	m = next.(Model)
	saved, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Session(sess.ID).SwitchedFrom; got != "claude" {
		t.Fatalf("saved as switched from %q", got)
	}
	delete(m.runners, sess.ID) // as after a restart
	next, cmd := m.attach()
	update(next.(Model), cmd())
	if saved, err = store.Load(); err != nil {
		t.Fatal(err)
	}
	if got := saved.Session(sess.ID).SwitchedFrom; got != "" {
		t.Errorf("still saved as switched from %q, so the next start would hand over again", got)
	}
	if args := startedArgs(t, bin, "codex"); !strings.Contains(args, "THE-NOTE") {
		t.Errorf("codex was started with %q", args)
	}
}

func TestAFailedStartPutsTheAgentBack(t *testing.T) {
	m, sess, bin := switching(t, writesNote, true)
	if err := os.Remove(filepath.Join(bin, "codex")); err != nil {
		t.Fatal(err)
	}
	m, _ = pick(m, sess, "codex")
	if len(m.handoffs) != 0 {
		t.Error("a note was asked for though codex is not there to read it")
	}
	if m.fault == nil || sess.Agent != "claude" || sess.SwitchedFrom != "" {
		t.Errorf("fault %v, agent %q, switched from %q", m.fault, sess.Agent, sess.SwitchedFrom)
	}
}

func TestEndingASessionDropsItsNote(t *testing.T) {
	m, sess, _ := switching(t, writesNote, true)
	m, cmd := pick(m, sess, "codex")
	id := sess.ID
	m.closeSession(*sess)
	if len(m.handoffs) != 0 {
		t.Error("the run was left going for a session that has ended")
	}
	if m = update(m, cmd()); m.runners[id] != nil || m.fault != nil {
		t.Errorf("runner %v, fault %v for a session that has ended", m.runners[id], m.fault)
	}
}

// TestEditingTheTitleKeepsTheSwitch, saved before the note arrives or after:
// the form shows the agent waited for, so leaving that alone changes nothing.
func TestEditingTheTitleKeepsTheSwitch(t *testing.T) {
	for name, late := range map[string]bool{"before": false, "after": true} {
		t.Run(name, func(t *testing.T) {
			m, sess, _ := switching(t, writesNote, true)
			m, cmd := pick(m, sess, "codex")
			next, _ := m.openSessionRename()
			m = next.(Model)
			shown := m.form.fields[editSessionFieldAgent].value()
			if late {
				m = update(m, cmd())
			}
			next, _ = m.editSession(sess.ID, "retitled", shown)
			if m = next.(Model); !late {
				if sess.Agent != "claude" {
					t.Error("the switch was written down before codex ran")
				}
				m = update(m, cmd())
			}
			if shown != "codex" || sess.Agent != "codex" || sess.SwitchedFrom != "" || sess.Title != "retitled" {
				t.Errorf("form showed %q; session %+v", shown, sess)
			}
		})
	}
}

// TestTheFormCanCancelTheSwitch by choosing the agent that ran.
func TestTheFormCanCancelTheSwitch(t *testing.T) {
	m, sess, _ := switching(t, writesNote, true)
	old := m.runners[sess.ID]
	m, cmd := pick(m, sess, "codex")
	next, _ := m.editSession(sess.ID, "work", "claude")
	if m = update(next.(Model), cmd()); m.runners[sess.ID] != old || sess.Agent != "claude" || sess.SwitchedFrom != "" {
		t.Errorf("agent %q, switched from %q, notice %q", sess.Agent, sess.SwitchedFrom, m.notice)
	}
}

func TestSameDirAsksTheFileSystem(t *testing.T) {
	dir, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if !sameDir(dir, link) || sameDir(dir, filepath.Dir(link)) || sameDir("", dir) {
		t.Error("sameDir is wrong about a link, another directory or no directory")
	}
}

// TestChoosingAnotherAgentWhileTheNoteIsWritten: the note is for the one chosen
// first, and an agent that takes no prompt would lose it.
func TestChoosingAnotherAgentWhileTheNoteIsWritten(t *testing.T) {
	m, sess, _ := switching(t, writesNote, true)
	old := m.runners[sess.ID]
	m, cmd := pick(m, sess, "codex")
	next, _ := m.editSession(sess.ID, "work", "cathode")
	m = update(next.(Model), cmd())
	if len(m.handoffs) != 0 || m.runners[sess.ID] != old || sess.Agent != "cathode" || sess.SwitchedFrom != "claude" {
		t.Errorf("agent %q, switched from %q, notice %q", sess.Agent, sess.SwitchedFrom, m.notice)
	}
}

func TestLeavingDeckStopsTheNote(t *testing.T) {
	m, sess, _ := switching(t, neverAnswers, true)
	m, cmd := pick(m, sess, "codex")
	h := m.handoffs[sess.ID]
	go cmd()
	time.Sleep(100 * time.Millisecond) // let the run start
	m.Close()
	select {
	case <-h.done:
	default:
		t.Error("Deck left while the run was still going")
	}
}

// TestNoHandoffSaysWhy: the agent starts all the same, and the footer explains.
func TestNoHandoffSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		isolated bool
		arrange  func(t *testing.T, m Model, sess *store.Session)
		want     string
	}{
		"two conversations in a shared directory": {false, func(t *testing.T, _ Model, sess *store.Session) {
			writeClaude(t, sess.Dir, "conv-2", time.Now(), "{}")
		}, "more than one conversation"},
		"a shared directory after a restart": {false, func(_ *testing.T, m Model, sess *store.Session) {
			delete(m.ranSince, sess.ID)
		}, "has not run since Deck started"},
		"another session in a shared directory": {false, func(_ *testing.T, m Model, sess *store.Session) {
			m.ranSince["closed since"] = agentRun{sess.Dir, time.Now()}
		}, "another session ran"},
		"a directory with the same folder": {true, func(t *testing.T, _ Model, sess *store.Session) {
			folder, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".claude", "projects", "*", "conv-1.jsonl"))
			if err := os.WriteFile(folder[0], []byte(`{"cwd":"/other"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "claude left no conversation"},
		"nothing said": {true, func(t *testing.T, _ Model, sess *store.Session) {
			writeClaude(t, sess.Dir, "conv-1", sess.CreatedAt.Add(-time.Hour), "{}")
		}, "claude left no conversation"},
		"an agent Deck cannot read": {true, func(_ *testing.T, _ Model, sess *store.Session) {
			sess.Agent = "gemini"
		}, "cannot read a gemini conversation"},
	} {
		t.Run(name, func(t *testing.T) {
			m, sess, bin := switching(t, writesNote, tc.isolated)
			tc.arrange(t, m, sess)
			m, _ = pick(m, sess, "codex")
			if args := startedArgs(t, bin, "codex"); strings.TrimSpace(args) != "" {
				t.Errorf("codex was started with %q", args)
			}
			if !strings.Contains(m.notice, tc.want) {
				t.Errorf("notice = %q, want %q", m.notice, tc.want)
			}
		})
	}
}

// TestCathodeIsGivenTheNote after its own flags, which it stops reading at the
// first argument that is not one.
func TestCathodeIsGivenTheNote(t *testing.T) {
	m, sess, bin := switching(t, writesNote, true)
	m.agentArgs = []string{"-mode", "ask"}
	if err := os.WriteFile(filepath.Join(bin, "cathode"), []byte("#!/bin/sh\n"+recordsArgs), 0o755); err != nil {
		t.Fatal(err)
	}
	m, cmd := pick(m, sess, "cathode")
	if cmd == nil || len(m.handoffs) != 1 {
		t.Fatalf("no handoff: %s", m.notice)
	}
	m = update(m, cmd())
	args := startedArgs(t, bin, "cathode")
	if !strings.HasPrefix(args, "-mode\nask\n--\nYou are taking over this work from another agent, claude.") || !strings.Contains(args, "THE-NOTE") {
		t.Errorf("cathode was started with %q", args)
	}
	if sess.Agent != "cathode" || !strings.Contains(m.notice, "handed over a note") {
		t.Errorf("agent %q, notice %q", sess.Agent, m.notice)
	}
}

// TestAnAgentThatTakesNoPromptIsNotWaitedFor: the note would be paid for and
// lost.
func TestAnAgentThatTakesNoPromptIsNotWaitedFor(t *testing.T) {
	m, sess, bin := switching(t, writesNote, true)
	if err := os.WriteFile(filepath.Join(bin, "gemini"), []byte("#!/bin/sh\n"+recordsArgs), 0o755); err != nil {
		t.Fatal(err)
	}
	m, _ = pick(m, sess, "gemini")
	if len(m.handoffs) != 0 || !strings.Contains(m.notice, "gemini takes no first prompt") {
		t.Errorf("%d notes being written, notice %q", len(m.handoffs), m.notice)
	}
}

// TestASharedDirectoryHandsOverItsOneConversation: an older one is left out,
// because it did not change while this session's agent ran.
func TestASharedDirectoryHandsOverItsOneConversation(t *testing.T) {
	m, sess, bin := switching(t, writesNote, false)
	writeClaude(t, sess.Dir, "older", time.Now().Add(-30*time.Minute), "{}")
	m, cmd := pick(m, sess, "codex")
	if cmd == nil {
		t.Fatalf("no handoff: %s", m.notice)
	}
	m = update(m, cmd())
	if got, want := m.ranSince[sess.ID].at, m.runners[sess.ID].Started(); !got.Equal(want) {
		t.Errorf("codex is on record as started at %v, want %v, so its own handoff would look in the wrong place", got, want)
	}
	if args := startedArgs(t, bin, "codex"); !strings.Contains(args, "THE-NOTE") {
		t.Errorf("codex was started with %q", args)
	}
}

// TestCathodeHandsOverWhicheverCLIItDrove also covers the one switch that needs
// no note: claude continues what cathode's claude recorded.
func TestCathodeHandsOverWhicheverCLIItDrove(t *testing.T) {
	m, sess, _ := switching(t, writesNote, true)
	sess.Agent = "cathode"
	if c, err := m.conversationOf(sess, "cathode"); err != nil || c.cli != "claude" || c.id != "conv-1" {
		t.Errorf("conversation %+v, %v", c, err)
	}
	next, cmd := pick(m, sess, "claude")
	if len(next.handoffs) != 0 || cmd == nil || strings.Contains(next.notice, "hand") {
		t.Errorf("claude was made to wait for its own conversation: %q", next.notice)
	}
	next.Close()

	writeClaude(t, sess.Dir, "conv-1", time.Now().Add(-time.Minute), "{}")
	id := writeRollout(t, os.Getenv("CODEX_HOME"), realOf(t, sess.Dir), `"vscode"`, time.Now())
	if c, err := m.conversationOf(sess, "cathode"); err != nil || c.cli != "codex" || c.id != id {
		t.Errorf("conversation %+v, %v; want codex's newer one", c, err)
	}
}

func realOf(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func TestWhatWasSaidToCodex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.jsonl")
	lines := `{"type":"session_meta","payload":{"id":"x"}}
{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"RULES"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>ENV"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<hook_prompt id=\"1\">HOOK"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<Button> is broken, fix it"}]}}
{"type":"response_item","payload":{"type":"function_call_output","output":"NOISE"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"fixed"}]}}`
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	said, err := conversation{path: path}.said()
	if got := strings.Join(said, "|"); err != nil || got != "user: <Button> is broken, fix it|assistant: fixed" {
		t.Errorf("said %q, %v", got, err)
	}
}

func TestLastMessagesKeepsTheGoalAndTheEnd(t *testing.T) {
	long := strings.Repeat("é", noteLimit)
	many := []string{"user: GOAL"}
	for range 100 {
		many = append(many, strings.Repeat("m", 1000))
	}
	for name, tc := range map[string]struct {
		said []string
		want []string
	}{
		"all of it":         {[]string{"user: GOAL", "b", "c"}, []string{"user: GOAL\n\nb\n\nc"}},
		"a long middle":     {append(many, "THE-END"), []string{"user: GOAL\n\n[...]", "THE-END"}},
		"one long message":  {[]string{long}, []string{"é"}},
		"a long last reply": {[]string{"user: GOAL", "b", long}, []string{"user: GOAL\n\n[...]", "é"}},
		"a NUL":             {[]string{"a\x00b"}, []string{"ab"}},
	} {
		got := lastMessages(tc.said)
		if len(got) > noteLimit || strings.ToValidUTF8(got, "?") != got {
			t.Errorf("%s: %d bytes, or half a character", name, len(got))
		}
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q is missing", name, w)
			}
		}
	}
}

package ui

// Handing a session's conversation to another agent. No CLI can open another's
// conversation, so the agent that had it writes a note, and the next one gets
// the note as its first prompt. What the note says is handoffnote.go.

import (
	"context"
	"os/exec"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/tripledownab/deck/internal/store"
)

const (
	// handoffTimeout bounds the writing of a note. The person is waiting, and
	// what replaces a late note is good enough to start on.
	handoffTimeout = 3 * time.Minute

	// handoffStopWait is how long leaving Deck waits for a cancelled run to be
	// killed. Without a wait Deck can exit first and leave it running.
	handoffStopWait = 2 * time.Second
)

// handoff is a note being written, and the switch that waits for it. The
// session itself is not touched until the new agent runs, so a save made while
// the note is written cannot keep a switch that never happens.
type handoff struct {
	from, to string // the agent writing it, and the one it is for
	cancel   context.CancelFunc
	done     chan struct{} // closed when the run is over
}

// stop ends the run and waits for it to be gone.
func (h *handoff) stop() {
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(handoffStopWait):
	}
}

// handoffMsg says a session's note is ready, or that there is something in its
// place.
type handoffMsg struct {
	id   string
	h    *handoff
	note handoffNote
}

// launch starts agent to in a session. When another one ran there last, that one
// first writes a note, and the start waits for it.
func (m Model) launch(sess *store.Session, to string) (tea.Model, tea.Cmd) {
	from := sess.Agent
	if sess.SwitchedFrom != "" {
		from = sess.SwitchedFrom
	}
	if from == to {
		return m.land(sess, to, "", "")
	}
	if !takesOpening(to) {
		return m.land(sess, to, "", "no handoff: "+filepath.Base(to)+" takes no first prompt")
	}
	// Not on PATH, so the start will fail. Let it say so before a note is paid
	// for. A path is left to the start, which knows the directory it is in.
	if _, err := exec.LookPath(to); err != nil && filepath.Base(to) == to {
		return m.land(sess, to, "", "")
	}
	conv, err := m.conversationOf(sess, from)
	if err != nil {
		return m.land(sess, to, "", "no handoff: "+err.Error())
	}
	// cathode's conversations are claude's, so claude picks this one up itself.
	if sess.Isolated && conv.cli == "claude" && filepath.Base(to) == "claude" {
		return m.land(sess, to, "", "")
	}

	ctx, cancel := context.WithTimeout(context.Background(), handoffTimeout)
	h := &handoff{from: from, to: to, cancel: cancel, done: make(chan struct{})}
	m.handoffs[sess.ID] = h
	m.notice = from + " is writing a handoff note for " + to
	id, dir := sess.ID, sess.Dir
	return m, func() tea.Msg {
		defer close(h.done)
		defer cancel()
		return handoffMsg{id: id, h: h, note: writeHandoff(ctx, conv, dir)}
	}
}

// handoffReady starts the agent a note was written for.
//
// The person may have gone elsewhere while it was written. The agent starts all
// the same, but it takes neither the screen nor the keyboard from what they are
// doing now.
func (m Model) handoffReady(msg handoffMsg) (tea.Model, tea.Cmd) {
	sess := m.state.Session(msg.id)
	if m.handoffs[msg.id] != msg.h || sess == nil {
		return m, nil // cancelled, or the session has ended
	}
	delete(m.handoffs, msg.id)

	current := m.currentSession()
	watching := m.screen == screenSession && current != nil && current.ID == msg.id &&
		m.form == nil && m.picker == nil && m.browser == nil && !m.showHelp
	screen, attached := m.screen, m.attached
	next, cmd := m.land(sess, msg.h.to, msg.note.opening(msg.h.from), msg.note.outcome())
	nm := next.(Model)
	if !watching {
		nm.screen, nm.attached = screen, attached
	}
	return nm, cmd
}

// land starts agent to and keeps it as the session's, once it has started. One
// that is not installed, or a worktree that is gone, leaves the session as it
// was, and start reports why. A save that fails after a good start is reported,
// and the agent keeps running. said goes first in the footer, where a long path
// cannot push it off the line.
func (m Model) land(sess *store.Session, to, opening, said string) (tea.Model, tea.Cmd) {
	ran, agentCmd, from := m.runners[sess.ID], sess.Agent, sess.SwitchedFrom
	sess.Agent = to
	next, cmd := m.start(sess, opening)
	nm := next.(Model)
	if r := nm.runners[sess.ID]; r == nil || r == ran {
		sess.Agent = agentCmd
		return nm, cmd
	}
	if said != "" {
		nm.notice = said + " — " + nm.notice
	}
	sess.SwitchedFrom = ""
	if agentCmd != to || from != "" {
		if err := nm.state.Save(); err != nil {
			nm.fault = err
		}
	}
	return nm, cmd
}

// nextAgent is the agent the session starts next: the one a note is being
// written for, or the session's own.
func (m Model) nextAgent(sess *store.Session) string {
	if h := m.handoffs[sess.ID]; h != nil {
		return h.to
	}
	return sess.Agent
}

// enter is ↵ in the session view, plain or after the prefix. Under a pane that
// waits for a note it starts the agent without one. That is not in attach,
// because a click or ↵ on the dashboard opens a session too, and must not cost
// it its note.
func (m Model) enter() (tea.Model, tea.Cmd) {
	if sess := m.currentSession(); sess != nil && m.screen == screenSession && m.handoffs[sess.ID] != nil {
		m.handoffs[sess.ID].cancel() // it starts without; see handoffReady
		return m, nil
	}
	return m.attach()
}

// cancelSwitch is x while a note is written. The agent that ran last is the
// session's again, also when the switch was made in the edit form and saved.
func (m Model) cancelSwitch(sess *store.Session) (tea.Model, tea.Cmd) {
	from := m.handoffs[sess.ID].from
	m.dropHandoff(sess.ID)
	m.notice = "cancelled the switch, " + from + " stays"
	if sess.Agent != from {
		sess.SwitchAgent(from)
		if err := m.state.Save(); err != nil {
			m.fault = err
		}
	}
	return m, nil
}

// dropHandoff cancels a note nobody waits for any more.
func (m *Model) dropHandoff(sessionID string) {
	if h := m.handoffs[sessionID]; h != nil {
		h.cancel()
		delete(m.handoffs, sessionID)
	}
}

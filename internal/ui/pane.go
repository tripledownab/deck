package ui

// The agent pane: the emulated terminal screen, and what stands in for it
// when a session is closed or its process has gone.

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/tripledownab/deck/internal/agent"
)

// goneHint is what the pane offers for a session whose worktree was deleted by
// hand. ↵ is the usual hint and it would fail there, so x is named instead. It
// does not promise Recreate, which needs the branch to be there still.
const goneHint = "Press x to choose what happens to the session"

func (m Model) renderPane(width, height int) string {
	s := m.styles
	border := s.Pane
	if m.attached {
		border = s.PaneActive
	}

	sess := m.currentSession()
	if sess == nil {
		return border.Render(m.placeholder(width, height,
			"No session selected.",
			"Press n to open one, or ^g d for the dashboard."))
	}

	if h := m.handoffs[sess.ID]; h != nil {
		return border.Render(m.placeholder(width, height,
			h.from+" is writing a handoff note for "+h.to+".",
			"↵ starts "+h.to+" without the note · x cancels the switch"))
	}

	r := m.runners[sess.ID]
	// ↵ cannot start an agent in a directory that is not there, so both hints
	// below would send the user into an error. x is the way out of this state.
	gone := sess.Isolated && dirGone(sess.Dir)
	if r == nil && gone {
		return border.Render(m.placeholder(width, height,
			"The worktree of “"+firstLine(sess.Title, sess.Name)+"” is gone.", goneHint))
	}
	if r == nil {
		return border.Render(m.placeholder(width, height,
			"“"+firstLine(sess.Title, sess.Name)+"” is closed.",
			"Press ↵ to start "+sess.Agent+" in "+sess.Dir))
	}
	if r.Status() == agent.Exited {
		reason := "the agent exited."
		if err := r.Err(); err != nil {
			reason = "the agent exited: " + err.Error()
		}
		// An exited agent is a dead end without this line. The banner says
		// what happened; nothing said what to do about it, and the key that
		// fixes it is the same ↵ the closed-session placeholder advertises.
		// ↵ opens the agent list on this agent (attach), so the same key
		// restarts it or switches to another.
		// After a switch from the edit form the next start runs another
		// program than the one that exited, and "again" would be false.
		hint := "Press ↵ to start " + sess.Agent + " again"
		if r.Command() != sess.Agent {
			hint = "Press ↵ to start " + sess.Agent
		}
		if willResume(sess) {
			hint += ", resuming the conversation"
		}
		hint += ", or to pick another agent"
		if gone {
			hint = "Its worktree is gone. " + goneHint
		}
		// The emulator still holds the final screen, so show it under a
		// banner rather than clearing what the agent last said.
		lines := r.Render(false, nil, nil)
		lines = append([]string{
			s.Error.Render(truncate("! "+reason, width)),
			s.Faint.Render(truncate(hint, width)),
		}, lines...)
		return border.Render(strings.Join(clip(lines, height), "\n"))
	}

	lines := r.Render(m.attached, m.styles.P.CursorFg, m.styles.P.CursorBg)
	return border.Render(strings.Join(clip(lines, height), "\n"))
}

func (m Model) placeholder(width, height int, title, hint string) string {
	s := m.styles
	body := lipgloss.JoinVertical(lipgloss.Center,
		s.Muted.Render(truncate(title, width)),
		"",
		s.Faint.Render(truncate(hint, width)),
	)
	// Cut to the space as well as the width. Place hands back a body taller
	// than height whole, and a frame taller than the terminal loses its top.
	// Cut only: padding here as clip does would leave Place nothing to centre.
	if lines := strings.Split(body, "\n"); len(lines) > height {
		body = strings.Join(lines[:max(height, 0)], "\n")
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, body)
}

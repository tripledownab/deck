package ui

// A session's card in the sidebar: its title and branch lines, and the badge
// line that appears only when there is something to show.

import (
	"fmt"
	"strings"

	"github.com/tripledownab/deck/internal/coord"
	"github.com/tripledownab/deck/internal/store"
)

// sessionCard renders one session as two lines, title and branch, plus a third
// only when there is something the first two cannot hold.
//
// The status glyph sits on the title line. It used to have a line of its own
// with the state spelled out beside it, which spent a third of every card on a
// word that the shape already says — see the glyph constants for why the shape
// now carries it alone. What still earns a line is an exit error, and the mail,
// claim and review badges: those are facts about a session, not a restatement
// of its dot, and most cards have none of them.
//
// A non-empty label prefixes the title with that jump number; an empty one
// leaves the card unnumbered and the title that much longer.
func (m Model) sessionCard(sess *store.Session, active bool, width int, label string) []string {
	s := m.styles

	bar := "  "
	titleStyle := s.Value
	if active {
		bar = s.Accent.Render("▌ ")
		titleStyle = s.Value.Bold(true)
	}

	// The number sits on the title line only. Indenting the rest of the card
	// under it would redraw the whole thing on every ^g, and the other lines
	// are already keyed to the bar.
	num, numW := "", 0
	if label != "" {
		num, numW = s.Accent.Render(label)+" ", len(label)+1
	}

	title := sessionLabel(*sess)

	ref := sess.Branch
	if ref == "" {
		ref = "· project directory"
	}

	st := m.statusOf(sess)

	// What goes on the third line, if anything does. Built as parts and joined
	// rather than concatenated with leading spaces, so an absent first entry
	// does not indent the rest.
	var extra []string
	if st.detail != "" {
		extra = append(extra, st.style.Render(st.detail))
	}

	// Claims and waiting mail are the two things about a sibling worth seeing
	// at a glance: one shows two agents in the same files, the other shows a
	// message nobody has read. A claude or codex session hears of its mail at its
	// next turn boundary, but an idle one has none coming, and any other agent
	// sees mail only when it asks.
	// Mail first, because the line truncates from the right and the two
	// badges are not equally urgent. Unread mail means a sibling asked for
	// something and nobody has read it; a claim is a fact about files.
	//
	// Both reach agents by other routes — coord.Siblings reports claims, and
	// mail goes out through the hooks or the unread count on tool results.
	// Neither reaches the person scanning the sidebar any other way, so the
	// order here decides only what a narrow column drops.
	if m.coord != nil {
		if n := m.coord.Unread(sess.ID); n > 0 {
			extra = append(extra, s.Accent.Render(fmt.Sprintf("✉ %d", n)))
		}
		if n := m.coord.ClaimCount(sess.ID); n > 0 {
			extra = append(extra, s.Faint.Render(fmt.Sprintf("⊙ %d", n)))
		}
		// A spawned review is the one thing here that costs money while
		// nobody is watching it: it has no pane, and the session that asked
		// for it has moved on. The badge is what makes it visible, and the
		// figure stays after the last one finishes so a total is not lost the
		// moment it stops moving.
		//
		// Coloured by the same rule as the two above. A run in flight is
		// spending now, which is the accent's job; a settled total is a fact
		// about the past, like a claim.
		//
		// A running badge shows tokens, not dollars. The CLI reports cost once,
		// in the result event, so the only figure that can move while a review
		// runs is the output it has produced — and a dollar figure that sat
		// still for the whole run would read as a review that was not costing
		// anything.
		// The total is kept alongside the live count rather than replaced by it.
		// A session that has spent two dollars over five reviews and is running
		// a sixth should not read as though it had spent nothing.
		b := m.coord.Analyses(sess.ID)
		if text := reviewBadge(b); b.Running > 0 {
			extra = append(extra, s.Accent.Render(text))
		} else if text != "" {
			extra = append(extra, s.Faint.Render(text))
		}
	}

	// The glyph and its trailing space cost the title two columns, which is
	// what the removed line gives back many times over.
	lines := []string{
		bar + num + st.style.Render(st.glyph) + " " + titleStyle.Render(truncate(title, width-5-numW)),
		bar + s.Faint.Render(truncate("⑂ "+ref, width-3)),
	}
	if len(extra) == 0 {
		return lines
	}
	// Truncated like the other two. This is the line whose length the caller
	// does not control — an exit error plus two badges with two-digit counts
	// passes 24 columns — and an over-long line does not widen the sidebar, it
	// wraps: the card gains a row, the remainder starts at column 0 with no
	// bar, and the column ends up taller than the pane beside it.
	return append(lines, bar+truncate(strings.Join(extra, "  "), width-3))
}

// reviewBadge is what a session's reviews are using and have used, or "". A
// figure of zero is left out, because it would read as free: codex counts
// tokens only when a turn ends, and never says what one cost.
func reviewBadge(b coord.Badge) string {
	var parts []string
	if b.Running > 0 {
		parts = append(parts, fmt.Sprint(b.Running))
	}
	if b.Output > 0 {
		parts = append(parts, compactCount(b.Output))
	}
	if b.Spent > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f", b.Spent))
	}
	if b.Unpriced > 0 {
		parts = append(parts, compactCount(b.Unpriced)+" tok")
	}
	if len(parts) == 0 {
		return ""
	}
	return "⚗ " + strings.Join(parts, " · ")
}

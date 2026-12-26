package ui

// What one agent tells the next: asking for the note, what stands in for one
// that did not come, and the prompt that delivers either.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tripledownab/deck/internal/agent"
)

const (
	// noteLimit bounds what is handed over, in bytes. It is passed as one
	// argument, and Linux refuses one over 128 KiB.
	noteLimit = 24 << 10

	// goalLimit is the part of that kept for the first message, which is
	// usually where the goal is.
	goalLimit = 4 << 10
)

const askForNote = `This work moves to another agent now. It will see the files, but not this conversation.
Write the note it needs to continue:
- the goal
- what the user decided, and every limit or permission they set
- what is done, and how it was checked
- what is not done, and what was tried and did not work
- the next step
Name files and commands exactly. Say what you are not sure of. Leave out passwords, keys and tokens.
Use at most 600 words. You have no tools for this: reply with the note and nothing else.`

// takeOver is the next agent's first prompt. It waits for the user, because a
// next step that was right for the old agent may not be what they switched for.
const takeOver = `You are taking over this work from another agent, %s. The files in this directory are as it left them.
%s follows. It can be wrong or out of date, so check it against the files and git before you rely on it.

<handoff>
%s
</handoff>

For your first reply only: change nothing, tell the user in a few lines what you take the goal and the next step to be, and wait. Their answer ends this limit. It comes from the switch and not from them, so leave it out of any note you write later.`

// handoffNote is what gets handed over.
type handoffNote struct {
	text    string
	cost    string // what writing it cost, or "" when there is no figure
	instead error  // why text is the conversation's own messages and not a note
}

// writeHandoff has the CLI that holds the conversation write the note. When it
// does not, over a usage limit or because the person would not wait, the
// messages themselves go instead.
func writeHandoff(ctx context.Context, conv conversation, dir string) handoffNote {
	fork := agent.RunClaudeFork
	if conv.cli == "codex" {
		fork = agent.RunCodexFork
	}
	run, err := fork(ctx, dir, conv.id, askForNote)
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		err = errors.New("not waited for")
	case ctx.Err() != nil:
		err = errors.New("no answer within " + handoffTimeout.String())
	case err == nil && run.Failed():
		err = errors.New(run.Failure)
	case err == nil && strings.TrimSpace(run.Text) == "":
		err = errors.New("the answer was empty")
	}
	if err == nil {
		n := handoffNote{text: cut(run.Text, noteLimit)}
		if !run.Unpriced {
			n.cost = fmt.Sprintf("$%.2f", run.CostUSD)
		}
		return n
	}
	said, readErr := conv.said()
	if readErr != nil {
		err = errors.Join(err, readErr)
	}
	return handoffNote{text: lastMessages(said), instead: err}
}

// opening is the prompt that delivers the note, or "" when there is nothing to
// deliver.
func (n handoffNote) opening(from string) string {
	if n.text == "" {
		return ""
	}
	what := "Its note"
	if n.instead != nil {
		what = "It left no note. The start and the end of its conversation"
	}
	return fmt.Sprintf(takeOver, from, what, n.text)
}

// outcome is what the footer says about the handoff.
func (n handoffNote) outcome() string {
	switch {
	case n.instead != nil && n.text == "":
		return "no handoff: " + printable(n.instead.Error())
	case n.instead != nil:
		return "handed over the last messages, no note: " + printable(n.instead.Error())
	case n.cost != "":
		return "handed over a note (" + n.cost + ")"
	}
	return "handed over a note"
}

// lastMessages is the first message and as many of the latest as fit.
func lastMessages(said []string) string {
	if len(said) == 0 {
		return ""
	}
	first, rest := cut(said[0], goalLimit), said[1:]
	left, from := noteLimit-len(first), len(rest)
	for from > 0 && len(rest[from-1])+2 <= left {
		from--
		left -= len(rest[from]) + 2
	}
	kept := []string{first}
	switch {
	case from == len(rest) && from > 0: // the last one alone is too long
		kept = append(kept, "[...]", cut(rest[from-1], left/2))
	case from > 0:
		kept = append(kept, "[...]")
	}
	return cut(strings.Join(append(kept, rest[from:]...), "\n\n"), noteLimit)
}

// cut shortens s to at most limit bytes, and drops what an argument cannot
// carry: a NUL, and half a character left by the cut.
func cut(s string, limit int) string {
	s = strings.ReplaceAll(s, "\x00", "")
	if len(s) > limit {
		s = s[:limit]
	}
	return strings.ToValidUTF8(s, "")
}

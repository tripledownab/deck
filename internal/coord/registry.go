package coord

// Sessions arriving and leaving: what the coordinator knows about a live agent
// and what it forgets when that agent goes.

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/tripledownab/deck/internal/store"
)

// Register adds or updates a live session.
func (c *Coordinator) Register(s Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions[s.ID] = s
}

// Retitle changes what a live session is called, which is what its siblings
// read when they list who else is working.
//
// A session nobody registered is ignored rather than reported. The title lives
// in the store, and a session whose agent is not running takes the new one from
// there when Register next announces it.
func (c *Coordinator) Retitle(id, title string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[id]
	if !ok {
		return
	}
	s.Title = title
	c.sessions[id] = s
}

// SetOwnTitle is an agent renaming its own session, through the title tool.
//
// The title is folded to one line, and refused when empty or past
// store.TitleLimit, the rule the rename form applies by construction. The
// folded title is returned, so the caller reports what was saved. It takes
// effect here at once, for siblings, and is queued for the UI to save: the
// store belongs to the UI's goroutine, and writing it from a tool call would
// race every frame that reads it.
func (c *Coordinator) SetOwnTitle(id, title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return "", errors.New("the title is empty")
	}
	if n := utf8.RuneCountInString(title); n > store.TitleLimit {
		return "", fmt.Errorf("the title is %d characters, and at most %d fit", n, store.TitleLimit)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[id]
	if !ok {
		return "", errors.New("unknown session")
	}
	s.Title = title
	c.sessions[id] = s
	c.titles[id] = title
	return title, nil
}

// TakeTitles hands over the titles agents have set since the last call, by
// session id, and forgets them. A session that set two keeps the later.
func (c *Coordinator) TakeTitles() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.titles) == 0 {
		return nil
	}
	taken := c.titles
	c.titles = map[string]string{}
	return taken
}

// Registered lists the session ids the coordinator currently knows about, so
// the caller can reconcile them against the processes that are actually alive.
func (c *Coordinator) Registered() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.sessions))
	for id := range c.sessions {
		ids = append(ids, id)
	}
	return ids
}

// Unregister drops a session and every claim it held.
//
// Releasing on exit is why claims are in memory and not on disk: a claim held
// by a process that is gone is worse than no claim at all, because the next
// agent believes someone is working there.
//
// Connections are not dropped here, and that is the difference between them
// and everything else in this list. A claim, an inbox and a spend belong to a
// running process; a connection belongs to the session, survives its agent
// exiting, and is removed only when the store removes the session itself.
func (c *Coordinator) Unregister(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, id)
	delete(c.claims, id)
	delete(c.inbox, id)
	delete(c.announced, id)
	delete(c.spend, id)
	delete(c.unpriced, id)
	for jid, j := range c.jobs {
		if j.From == id {
			delete(c.jobs, jid)
		}
	}
	c.status.clear(id)
}

package ui

// Finding the conversation a session's agent had, to hand it to another agent.
// Resuming one is agentargs.go, and reading one is transcript.go.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tripledownab/deck/internal/store"
)

// conversation is one that claude or codex has on record.
type conversation struct {
	cli      string // the CLI that holds it: claude or codex
	id, path string
	changed  time.Time
}

// agentRun is where and when an agent was started.
type agentRun struct {
	dir string
	at  time.Time
}

// conversationOf finds what the session's last agent, from, talked about. The
// error says why there is nothing to hand over.
//
// A worktree is the session's alone, so the newest conversation there is the
// one. A project directory is shared, and there it has to be the only one that
// changed since the agent started, and only when no other session has run
// there since Deck started: handing over a stranger's is worse than handing over none.
func (m Model) conversationOf(sess *store.Session, from string) (conversation, error) {
	var found []conversation
	switch filepath.Base(from) {
	case "claude":
		found = claudeConversations(sess.Dir)
	case "codex":
		found = codexConversations(sess, codexOwnUI)
	case "cathode": // drives either CLI
		found = append(claudeConversations(sess.Dir), codexConversations(sess, codexAppServer)...)
	default:
		return conversation{}, fmt.Errorf("Deck cannot read a %s conversation", filepath.Base(from))
	}
	since := sess.CreatedAt
	if !sess.Isolated {
		run, ran := m.ranSince[sess.ID]
		if !ran {
			return conversation{}, errors.New("its directory is shared, and its agent has not run since Deck started")
		}
		since = run.at
		for id, other := range m.ranSince {
			if id != sess.ID && sameDir(other.dir, sess.Dir) {
				return conversation{}, errors.New("another session ran in its directory")
			}
		}
	}
	found = slices.DeleteFunc(found, func(c conversation) bool { return c.changed.Before(since) })
	if len(found) == 0 {
		return conversation{}, fmt.Errorf("%s left no conversation here", filepath.Base(from))
	}
	if !sess.Isolated && len(found) > 1 {
		return conversation{}, errors.New("more than one conversation changed in its directory")
	}
	return slices.MaxFunc(found, func(a, b conversation) int { return a.changed.Compare(b.changed) }), nil
}

// claudeConversations lists what claude recorded in dir, one file each, named
// by id.
func claudeConversations(dir string) []conversation {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir = realPath(dir) // as claude names the folder
	files, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", claudeSlug(dir), "*.jsonl"))
	var found []conversation
	for _, f := range files {
		// Two directories can share a folder, because claudeSlug is not
		// reversible: my.app and my-app are one name there.
		if info, err := os.Stat(f); err == nil && sameDir(claudeCwd(f), dir) {
			id := strings.TrimSuffix(filepath.Base(f), ".jsonl")
			found = append(found, conversation{cli: "claude", id: id, path: f, changed: info.ModTime()})
		}
	}
	return found
}

// claudeCwd is the directory a claude transcript was started in, or "".
func claudeCwd(path string) string {
	var cwd string
	_ = eachLine(path, func(raw []byte) bool {
		var l struct{ Cwd string }
		_ = json.Unmarshal(raw, &l)
		cwd = l.Cwd
		return cwd == ""
	})
	return cwd
}

// sameDir reports whether two paths lead to one directory. The file system is
// asked, because on some a path can be written in more than one case.
func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}

// realPath is dir with its symlinks resolved, or as given when it is gone.
func realPath(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

// codexConversations is claudeConversations for codex.
func codexConversations(sess *store.Session, source string) []conversation {
	var found []conversation
	for f, o := range codexTranscripts(sess.Dir, sess.CreatedAt, source) {
		if info, err := os.Stat(f); err == nil {
			found = append(found, conversation{cli: "codex", id: o.ID, path: f, changed: info.ModTime()})
		}
	}
	return found
}

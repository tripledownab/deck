package ui

// The conversations codex held in a directory, read from the transcripts it keeps.

import (
	"encoding/json"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// What codex records as having started a conversation. A codex exec run and a
// subagent have others, and neither is one the user had in a pane.
const (
	codexOwnUI     = "cli"
	codexAppServer = "vscode" // any program on its app server, cathode included
)

// codexOrigin is the conversation a transcript holds, where it was recorded and
// what started it.
type codexOrigin struct{ ID, Cwd, Source string }

// codexOrigins keeps the origin of each transcript read, by path. The line it
// comes from is written once and never changes, and opening every file again on
// each frame costs more than the frame when there is nothing to find.
var codexOrigins sync.Map

// codexConversation returns the id of the newest conversation codex's own
// terminal UI recorded in dir since the given time, or "".
func codexConversation(dir string, since time.Time) string {
	for _, o := range codexTranscripts(dir, since, codexOwnUI) {
		return o.ID
	}
	return ""
}

// codexTranscripts walks the conversations recorded in dir since the given
// time and started by source, newest first, with the file each one is in.
// Anything missing or unreadable means there is none, as in dirHasHistory.
//
// codex files transcripts by day, sessions/YYYY/MM/DD, and names the directory
// only inside each one. since keeps the search to the days a session has
// existed, because the pane asks again on every frame. Newest first, so the
// conversation that just ended is found at once.
func codexTranscripts(dir string, since time.Time, source string) iter.Seq2[string, codexOrigin] {
	return func(yield func(string, codexOrigin) bool) {
		root := os.Getenv("CODEX_HOME")
		if root == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return
			}
			root = filepath.Join(home, ".codex")
		}
		// codex records the directory with its symlinks resolved.
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dir = real
		}
		// The day is codex's local one, so allow for a time zone changed since.
		first := since.Local().AddDate(0, 0, -1).Format("2006/01/02")

		sessions := filepath.Join(root, "sessions")
		days, _ := filepath.Glob(filepath.Join(sessions, "*", "*", "*"))
		slices.Reverse(days)
		for _, day := range days {
			rel, err := filepath.Rel(sessions, day)
			if err != nil || filepath.ToSlash(rel) < first {
				return
			}
			files, _ := filepath.Glob(filepath.Join(day, "rollout-*.jsonl"))
			slices.Reverse(files)
			for _, f := range files {
				if o := codexOriginOf(f); o.Cwd == dir && o.Source == source && !yield(f, o) {
					return
				}
			}
		}
	}
}

// codexOriginOf returns a transcript's origin, reading each file once. One that
// does not read is empty and not kept: codex may still be writing the line.
func codexOriginOf(transcript string) codexOrigin {
	if o, ok := codexOrigins.Load(transcript); ok {
		return o.(codexOrigin)
	}
	f, err := os.Open(transcript)
	if err != nil {
		return codexOrigin{}
	}
	defer func() { _ = f.Close() }()
	var meta struct {
		Payload struct {
			ID     string `json:"id"`
			Cwd    string `json:"cwd"`
			Source any    `json:"source"` // a string, or an object for a subagent
		} `json:"payload"`
	}
	if err := json.NewDecoder(f).Decode(&meta); err != nil {
		return codexOrigin{}
	}
	source, _ := meta.Payload.Source.(string)
	o := codexOrigin{ID: meta.Payload.ID, Cwd: meta.Payload.Cwd, Source: source}
	codexOrigins.Store(transcript, o)
	return o
}

package ui

// The argv a session's agent is started with: the coordination config, and
// whether to resume the agent's own prior conversation.

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/tripledownab/deck/internal/coord"
	"github.com/tripledownab/deck/internal/store"
)

// coordArgs wires the session's agent to the coordination server.
//
// The flag differs per agent, which is the one place Deck knows anything
// about the program it hosts: claude takes --mcp-config, cathode forwards a
// second config with -mcp, and codex takes the server's URL and its hooks as -c
// overrides and needs no file. Anything else gets nothing.
func (m Model) coordArgs(sess *store.Session) []string {
	if m.coord == nil {
		return nil
	}
	// Decide the flag before writing anything: an agent we cannot wire up gets
	// no config file either.
	var flag string
	switch filepath.Base(sess.Agent) {
	case "claude":
		flag = "--mcp-config"
	case "cathode":
		flag = "-mcp"
	case "codex":
		return append([]string{"-c", m.coord.CodexMCPOverride(sess.ID)}, coord.CodexHookArgs()...)
	default:
		return nil
	}

	dir, err := store.SessionConfigDir()
	if err != nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	mcpPath := filepath.Join(dir, sess.ID+".mcp.json")
	if err := os.WriteFile(mcpPath, []byte(m.coord.MCPConfigJSON(sess.ID)), 0o600); err != nil {
		return nil
	}
	args := []string{flag, mcpPath}

	// cathode gets no status hooks. It spawns its own claude with its own
	// argv, so a --settings we passed to cathode would never reach the process
	// the hooks describe; those sessions keep the activity heuristic.
	if flag == "--mcp-config" {
		hooksPath := filepath.Join(dir, sess.ID+".hooks.json")
		if err := os.WriteFile(hooksPath, []byte(m.coord.HooksConfigJSON(sess.ID)), 0o600); err == nil {
			args = append(args, "--settings", hooksPath)
		}
	}
	return args
}

// coordEnv is what coordArgs cannot say in an argument: where codex's hooks
// report. See coord.CodexHookArgs for why it is not in the hooks themselves.
func (m Model) coordEnv(sess *store.Session) []string {
	if m.coord == nil || filepath.Base(sess.Agent) != "codex" {
		return nil
	}
	return []string{m.coord.CodexHookEnv(sess.ID)}
}

// agentArgsFor builds the whole argv: the user's own arguments, the
// coordination config, then the resume. The resume goes last because codex's is
// a subcommand, and is left out when the user's arguments already hold one,
// because codex refuses to start on two.
func (m Model) agentArgsFor(sess *store.Session) []string {
	args := append([]string(nil), m.agentArgs...)
	args = append(args, m.coordArgs(sess)...)
	if slices.Contains(m.agentArgs, "resume") {
		return args
	}
	return append(args, resumeArgs(sess)...)
}

// takesOpening reports whether an agent accepts its first prompt as an
// argument, after a resume as well. A cathode from before it did ignores one
// without a word, and has no version to ask.
func takesOpening(command string) bool {
	switch filepath.Base(command) {
	case "claude", "codex", "cathode":
		return true
	}
	return false
}

// openingArgs passes that prompt. The -- keeps it from being read as one more
// value of the option before it: claude's --mcp-config takes a list.
func openingArgs(opening string) []string {
	if opening == "" {
		return nil
	}
	return []string{"--", opening}
}

// resumeArgs asks the agent to pick up its own prior conversation, or is empty
// when there is none to pick up.
//
// For an isolated session the directory is a worktree only this session ever
// used, so continuing the latest conversation recorded there is exactly right.
// For a session running in the project directory it is not: another tool, or
// another Deck session, may have been the last to run there, and we would
// silently attach to someone else's conversation. Those always start fresh.
//
// Each agent is asked about its own records. A worktree one agent used would
// otherwise make the next one claim a resume it cannot perform. cathode keeps
// its own session picker and needs nothing from us.
func resumeArgs(sess *store.Session) []string {
	if !sess.Isolated {
		return nil
	}
	switch filepath.Base(sess.Agent) {
	case "claude":
		if dirHasHistory(sess.Dir) {
			return []string{"--continue"}
		}
	case "codex":
		// By id and not --last, which also considers conversations other
		// programs held through codex, and could pick one Deck did not find.
		if id := codexConversation(sess.Dir, sess.CreatedAt); id != "" {
			return []string{"resume", id}
		}
	}
	return nil
}

// willResume reports whether starting sess picks its conversation back up.
//
// The pane promises this to the user and agentArgsFor delivers it, so both read
// resumeArgs. A hint that says "resume" where no resume is asked for is worse
// than no hint.
func willResume(sess *store.Session) bool { return len(resumeArgs(sess)) > 0 }

// dirHasHistory reports whether claude has a transcript for a directory. It
// is a hint for --continue, so a missing or unreadable state directory simply
// means "no history", not a failure worth reporting.
func dirHasHistory(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	entries, err := os.ReadDir(filepath.Join(home, ".claude", "projects"))
	if err != nil {
		return false
	}
	slug := claudeSlug(dir)
	for _, e := range entries {
		if e.Name() == slug {
			return true
		}
	}
	return false
}

// claudeSlug mirrors how claude partitions its per-project transcripts: every
// character outside [A-Za-z0-9-] becomes a dash, one dash per character, with
// no run collapsing. Cathode documents the same rule in projectdir.go.
func claudeSlug(path string) string {
	out := []rune(path)
	for i, r := range out {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
		default:
			out[i] = '-'
		}
	}
	return string(out)
}

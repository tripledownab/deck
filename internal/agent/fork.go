package agent

// One headless turn that answers from a conversation an agent has already had.
// The conversation itself is left as it was: the turn runs on a fork of it that
// is not recorded.

import (
	"context"
	"slices"
	"time"
)

// claudeForkArgs leave the turn no tools, no MCP servers and no hooks. The
// user's settings still load, because they can hold how claude signs in.
var claudeForkArgs = []string{
	"--fork-session", "--tools", "", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`,
}

// RunClaudeFork asks prompt of the conversation id, recorded in dir. It reports
// failure as RunClaude does.
func RunClaudeFork(ctx context.Context, dir, id, prompt string) (HeadlessRun, error) {
	return RunClaude(ctx, dir, prompt, nil, append(slices.Clone(claudeForkArgs), "--resume", id)...)
}

// RunCodexFork is RunClaudeFork for codex.
//
// A fork and not `codex exec resume`, which writes to the conversation even
// with --ephemeral. codex cannot refuse subagents to a fork, so unlike a review
// one could start here.
func RunCodexFork(ctx context.Context, dir, id, prompt string) (HeadlessRun, error) {
	began := time.Now()
	args := append(slices.Clone(codexAnswerArgs), "fork", id, "-")
	run, err := runHeadless(ctx, "codex", args, dir, prompt, readCodexStream)
	run.Took = time.Since(began) // codex does not say
	return run, err
}

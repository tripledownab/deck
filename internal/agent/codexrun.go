package agent

// One headless codex turn: how it is kept from acting, and reading the JSON
// lines `codex exec --json` prints.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
)

// codexAnswerArgs run a turn that can answer and change nothing.
//
// codex has no mode that refuses tools, so they are removed one by one, and
// the read-only sandbox with approvals off stops a write by what is left. The
// user's config is skipped because the MCP servers in it can act outside any
// sandbox; that skips their choice of model and provider too. A codex too old
// for one of these refuses to start, which is the right way round.
var codexAnswerArgs = []string{
	"exec", "--json", "--ephemeral", "--skip-git-repo-check",
	"--ignore-user-config", "--ignore-rules",
	"--sandbox", "read-only", "-c", `approval_policy="never"`, "-c", `web_search="disabled"`,
	"--disable", "shell_tool", "--disable", "hooks", "--disable", "apps", "--disable", "plugins",
	"--disable", "browser_use", "--disable", "computer_use", "--disable", "image_generation",
	"--disable", "view_image", "--disable", "goals",
}

// codexReviewArgs also take subagents away, which codex allows only for a new
// conversation. The prompt is on stdin.
var codexReviewArgs = append(slices.Clone(codexAnswerArgs), "--no-subagents", "-")

// RunCodexReview runs one codex turn that can only answer. It reports failure
// as RunClaude does. There is no onUsage: codex says what a turn used only when
// the turn ends, and not at all when it fails.
//
// It runs in an empty directory of its own. The change is in the prompt, and
// the repository under review could otherwise instruct its own reviewer through
// an AGENTS.md.
func RunCodexReview(ctx context.Context, prompt string) (HeadlessRun, error) {
	dir, err := os.MkdirTemp("", "deck-review-")
	if err != nil {
		return HeadlessRun{}, fmt.Errorf("codex: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	began := time.Now()
	run, err := runHeadless(ctx, "codex", codexReviewArgs, dir, prompt, readCodexStream)
	run.Took = time.Since(began) // codex does not say
	return run, err
}

// codexEvent is one line of the stream.
type codexEvent struct {
	Type string `json:"type"`
	Item struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage struct {
		Input      int `json:"input_tokens"` // cached and written tokens included
		CacheRead  int `json:"cached_input_tokens"`
		CacheWrite int `json:"cache_write_input_tokens"`
		Output     int `json:"output_tokens"`
	} `json:"usage"`
}

// readCodexStream consumes the stream and returns what the turn reported.
//
// The answer is the last message: earlier ones are commentary. Only
// turn.failed is a failure, because codex also prints error events for things
// it recovers from. A line that does not parse is skipped, as in
// readClaudeStream, and for the same reason.
func readCodexStream(r io.Reader) (HeadlessRun, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxEventLine)

	// Read to the end even once the turn is over: a process whose output nobody
	// reads can block before it exits.
	run, ended := HeadlessRun{Unpriced: true}, false
	for sc.Scan() {
		var e codexEvent
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		switch e.Type {
		case "item.completed":
			if e.Item.Type == "agent_message" {
				run.Text = e.Item.Text
			}
		case "turn.failed":
			run.Text, run.Failure = "", e.Error.Message
			if run.Failure == "" {
				run.Failure = "codex gave no reason"
			}
			ended = true
		case "turn.completed":
			u := e.Usage
			run.Tokens = Tokens{Input: u.Input - u.CacheRead - u.CacheWrite,
				Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
			if run.Text == "" {
				run.Failure = "codex ended the turn without an answer"
			}
			ended = true
		}
	}
	if ended {
		return run, nil
	}
	if err := sc.Err(); err != nil {
		return HeadlessRun{}, fmt.Errorf("read codex output: %w", err)
	}
	return HeadlessRun{}, fmt.Errorf("codex did not finish the turn")
}

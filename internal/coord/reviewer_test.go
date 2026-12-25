package coord

// Which CLI reviews for a session, driven through stand-ins for both.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tripledownab/deck/internal/agent"
)

func TestTheSessionsOwnCLIReviews(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	argv := filepath.Join(t.TempDir(), "argv")
	for name, out := range map[string]string{
		"codex": `{"type":"item.completed","item":{"type":"agent_message","text":"codex"}}` + "\n" +
			`{"type":"turn.completed","usage":{"input_tokens":9,"output_tokens":7}}`,
		"claude": `{"type":"result","result":"claude","total_cost_usd":0.25}`,
	} {
		body := "#!/bin/sh\necho \"$@\" >'" + argv + "'\ncat >/dev/null\ncat <<'END'\n" + out + "\nEND\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for program, want := range map[string]string{
		"codex": "codex", "/opt/bin/codex": "codex",
		"claude": "claude", "cathode": "claude", "gemini": "claude",
	} {
		c := analysableWith(t, nil)
		me := c.sessions["me"]
		me.Agent = program
		c.Register(me)
		begun, err := c.Analyse("me", "wily-crane-bbbb", "")
		if err != nil {
			t.Fatal(err)
		}
		var done map[string]any
		for range 250 {
			got := rpc(t, c, "me", "tools/call", map[string]any{
				"name": "analysis", "arguments": map[string]any{"id": begun.ID},
			})
			if done = toolPayload(t, got.Result); done["state"] != "running" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if done["answer"] != want {
			t.Errorf("%s was reviewed by %v, want %s: %v", program, done["answer"], want, done)
		}

		// Plan mode is what keeps a claude review from acting.
		if raw, _ := os.ReadFile(argv); want == "claude" && !strings.Contains(string(raw), "--permission-mode plan") {
			t.Errorf("claude reviewed with %q", raw)
		}

		// codex names no price, and a zero would be read as one.
		_, priced := done["cost_usd"]
		badge := c.Analyses("me")
		if want == "codex" && (priced || done["cost"] == nil || badge.Unpriced != 7 || badge.Spent != 0) {
			t.Errorf("%s: an unpriced review reads as priced: %v, %+v", program, done, badge)
		}
		if want == "claude" && (done["cost_usd"] != 0.25 || badge.Unpriced != 0 || badge.Spent != 0.25) {
			t.Errorf("%s: %v, %+v", program, done, badge)
		}
		c.Unregister("me")
		if b := c.Analyses("me"); b != (Badge{}) {
			t.Errorf("%s: a session that ended left %+v", program, b)
		}
	}
}

// TestAFailedCodexReviewClaimsNoUsage: codex counts nothing for a turn that
// failed, and printing its zeros would say the turn used nothing.
func TestAFailedCodexReviewClaimsNoUsage(t *testing.T) {
	c := analysable(t, agent.HeadlessRun{Failure: "model not supported", Unpriced: true}, nil)
	job, err := c.Analyse("me", "wily-crane-bbbb", "")
	if err != nil {
		t.Fatal(err)
	}
	var done map[string]any
	for range 100 {
		got := rpc(t, c, "me", "tools/call", map[string]any{
			"name": "analysis", "arguments": map[string]any{"id": job.ID},
		})
		if done = toolPayload(t, got.Result); done["state"] == "failed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, counted := done["tokens"]
	if _, priced := done["cost_usd"]; done["error"] != "model not supported" || counted || priced {
		t.Errorf("result = %v", done)
	}
}

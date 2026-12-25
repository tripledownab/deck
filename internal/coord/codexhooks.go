package coord

// Wiring codex's hooks to the same endpoint claude's report to, and answering
// them.

import (
	"encoding/json"
	"fmt"
)

// codexHooksEnv names the variable that tells a codex hook where to report.
const codexHooksEnv = "DECK_HOOKS_URL"

// codexHooks are the events registered with codex, and the endpoint each posts
// to. Interrupt is one claude has no equal of: it closes a turn the person
// stopped. PostToolUse reopens a turn after an approval, as PostToolBatch does
// for claude.
var codexHooks = []struct{ event, kind string }{
	{"UserPromptSubmit", "codex-prompt"},
	{"PostToolUse", "codex-tool"},
	{"PermissionRequest", "waiting"},
	{"Stop", "codex-stop"},
	{"Interrupt", "codex-interrupt"},
}

// codexHookTimeout is in seconds, and three is the most codex allows Interrupt.
const codexHookTimeout = 3

// CodexHookArgs registers Deck's hooks with codex for one run.
//
// codex runs a hook only after the user has reviewed it, and remembers the
// answer by a hash of the hook. So the command is the same for every session
// and every start, and the address, which is not, travels in CodexHookEnv.
// Anything that varies in the command would ask the user again each time.
//
// codex has no http hook, hence curl. -q and --noproxy keep the user's curlrc
// and proxy out of a local call, and "|| true" keeps a hook that outlives Deck
// from showing as a failure on every turn.
func CodexHookArgs() []string {
	var args []string
	for _, h := range codexHooks {
		command := fmt.Sprintf(`curl -q -sf --noproxy '*' -m %d --data-binary @- "$%s/%s" || true`,
			codexHookTimeout-1, codexHooksEnv, h.kind)
		args = append(args, "-c", fmt.Sprintf(`hooks.%s=[{hooks=[{type="command",command=%q,timeout=%d}]}]`,
			h.event, command, codexHookTimeout))
	}
	return args
}

// CodexHookEnv is the variable one session's hooks read their address from.
func (c *Coordinator) CodexHookEnv(sessionID string) string {
	return codexHooksEnv + "=" + c.server.hooksURL(sessionID)
}

// announcement is all a codex hook ever says about mail.
const announcement = "Deck: %d message(s) from other agents on this project are waiting. " +
	"Read them with the deck inbox tool."

// announce is deliver for codex: it records the state and says that mail waits,
// and leaves the mail in the box.
//
// codex gives hook context the authority of its developer, and the reason of a
// Stop block that of the user. Another agent's text is owed neither, nor is its
// name, so the agent fetches both as a tool result. It also means nothing is
// lost when the hook fires somewhere the session never sees: codex's /review
// runs the session's hooks in a conversation of its own and does not say so.
//
// A prompt and a turn's end always announce. A tool call does only for mail
// that arrived since the last one, or every result would repeat it.
func (c *Coordinator) announce(sessionID string, route hookRoute, in hookInput) []byte {
	if in.AgentID != "" {
		// A subagent may never pass a notice on, so it gets none and the mail
		// stays new. It can also outlive the turn that started it, and its tool
		// calls do not mean the session is working again.
		if last, _ := c.status.get(sessionID); last != StateIdle {
			c.status.set(sessionID, route.state)
		}
		return nil
	}
	unread, fresh := c.countNewMail(sessionID)
	quiet := unread == 0 || in.StopHookActive ||
		route.event == "" || (route.event == "PostToolUse" && !fresh)
	if quiet {
		c.status.set(sessionID, route.state)
		return nil
	}
	c.status.set(sessionID, StateWorking)
	text := fmt.Sprintf(announcement, unread)
	// Only a block continues a turn that is ending.
	reply := map[string]any{"decision": "block", "reason": text}
	if route.event != "Stop" {
		reply = map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": route.event, "additionalContext": text,
		}}
	}
	// Marshal cannot fail here: the value is nothing but strings.
	body, _ := json.Marshal(reply)
	return body
}

// countNewMail returns how much mail waits, and whether there is more than the
// last time it was asked.
func (c *Coordinator) countNewMail(sessionID string) (unread int, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	unread = len(c.inbox[sessionID])
	fresh = unread > c.announced[sessionID]
	c.announced[sessionID] = unread
	return unread, fresh
}

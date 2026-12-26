package ui

// Reading what was said in a conversation from the transcript its CLI keeps.
// Finding the conversation is conversation.go.

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
)

// addedByCLI matches what a CLI writes in the user's name: a tag such as
// <system-reminder> or <hook_prompt id="1">, or the heading codex gives an
// AGENTS.md. The separator in the name leaves out plain HTML a user pasted. A
// custom element has one too, so a message that starts with one is lost.
var addedByCLI = regexp.MustCompile(`^(<[a-z]+[-_][a-z_-]+[ >]|# AGENTS\.md)`)

// transcriptLine is one line of either CLI's transcript. claude has the message
// under message, and codex under payload.
type transcriptLine struct {
	Type      string            `json:"type"`
	Meta      bool              `json:"isMeta"`
	Sidechain bool              `json:"isSidechain"`
	Message   transcriptMessage `json:"message"`
	Payload   transcriptMessage `json:"payload"`
}

type transcriptMessage struct {
	Type    string          `json:"type"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"` // a string, or a list of blocks
}

// said returns what the user and the agent wrote to each other, oldest first,
// each labelled with who wrote it. Tool calls and their output are left out.
func (c conversation) said() ([]string, error) {
	var out []string
	err := eachLine(c.path, func(raw []byte) bool {
		var l transcriptLine
		// A line that does not parse is skipped, as in readClaudeStream.
		if json.Unmarshal(raw, &l) != nil || l.Meta || l.Sidechain {
			return true
		}
		msg := l.Message
		switch {
		case l.Type == "response_item" && l.Payload.Type == "message":
			msg = l.Payload
		case l.Type != "user" && l.Type != "assistant":
			return true
		}
		if text := msg.text(); text != "" && (msg.Role == "user" || msg.Role == "assistant") {
			out = append(out, msg.Role+": "+text)
		}
		return true
	})
	return out, err
}

// eachLine calls f with each line of a file until f returns false. It is not a
// Scanner, because a line can hold a whole image, and one over a Scanner's
// limit would end the read.
func eachLine(path string, f func([]byte) bool) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	for r := bufio.NewReader(file); ; {
		raw, err := r.ReadBytes('\n')
		if len(raw) > 0 && !f(raw) || errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// text is the message without what a CLI adds in the user's name.
func (m transcriptMessage) text() string {
	var blocks []struct {
		Text string `json:"text"`
	}
	var whole string
	if json.Unmarshal(m.Content, &whole) == nil {
		blocks = append(blocks, struct {
			Text string `json:"text"`
		}{whole})
	} else if json.Unmarshal(m.Content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		t := strings.TrimSpace(b.Text)
		if t == "" || m.Role == "user" && addedByCLI.MatchString(t) {
			continue
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n")
}

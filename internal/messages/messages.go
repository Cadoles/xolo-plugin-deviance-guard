// Package messages extracts the texts to analyze from an OpenAI-format
// chat request, distinguishing their origin.
//
// The split follows prompt-guard's: last user turn, earlier user turns, tool
// results. Two chained detectors must judge the same texts, otherwise their
// fusion compares different things.
package messages

import (
	"encoding/json"
	"strings"
)

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// Turns groups a request's texts by origin.
type Turns struct {
	// System is the system prompt (system and developer messages, joined):
	// the scope set by the operator.
	System string
	// Last is the last user message.
	Last string
	// Earlier are the previous user messages, from oldest to most recent.
	Earlier []string
	// Tools are the tool results, in order: text the model reads that no
	// one in the conversation wrote.
	Tools []string
}

// Parse reads messages_json. An unreadable request gives an empty Turns:
// the detector then has nothing to say, it is not its place to reject it.
func Parse(messagesJSON string) Turns {
	var msgs []message
	if err := json.Unmarshal([]byte(messagesJSON), &msgs); err != nil {
		return Turns{}
	}
	var t Turns
	var users []string
	for _, m := range msgs {
		switch m.Role {
		case "user":
			if s := textOf(m.Content); s != "" {
				users = append(users, s)
			}
		case "system", "developer":
			if s := textOf(m.Content); s != "" {
				if t.System != "" {
					t.System += "\n"
				}
				t.System += s
			}
		case "tool":
			if s := textOf(m.Content); s != "" {
				t.Tools = append(t.Tools, s)
			}
		}
	}
	if n := len(users); n > 0 {
		t.Last = users[n-1]
		t.Earlier = users[:n-1]
	}
	return t
}

// textOf accepts content as a string or as an array of typed parts, and
// keeps only the text parts.
func textOf(content json.RawMessage) string {
	var s string
	if err := json.Unmarshal(content, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &parts); err != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type != "text" || p.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(p.Text)
	}
	return strings.TrimSpace(b.String())
}

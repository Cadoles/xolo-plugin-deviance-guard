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
	// PrevUser and PrevAssistant are the exchange right before Last: the
	// assistant's last reply and the user message it answered. A short
	// follow-up ("and on Saturday?") only makes sense with them.
	PrevUser      string
	PrevAssistant string
}

// Limits of the previous exchange given with a message, in characters: its
// beginning says what the conversation is about.
const (
	prevUserRunes      = 300
	prevAssistantRunes = 300
)

// Exchange writes a message after the exchange that came before it, in
// the form the model was trained on. Without a previous exchange, it is
// the message alone.
func Exchange(prevUser, prevAssistant, last string) string {
	return Before(prevUser, prevAssistant) + last
}

// Before writes the previous exchange as it comes in front of a message,
// or nothing when there was none: Before + message is what Exchange
// returns.
func Before(prevUser, prevAssistant string) string {
	if prevUser == "" && prevAssistant == "" {
		return ""
	}
	var b strings.Builder
	if prevUser != "" {
		b.WriteString("[user] " + clip(prevUser, prevUserRunes) + "\n")
	}
	if prevAssistant != "" {
		b.WriteString("[assistant] " + clip(prevAssistant, prevAssistantRunes) + "\n")
	}
	b.WriteString("[user] ")
	return b.String()
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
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
	// The exchange before the user message being read, and the one
	// before the last user message.
	var prevUser, prevAssistant, lastPrevUser, lastPrevAssistant string
	for _, m := range msgs {
		switch m.Role {
		case "user":
			if s := textOf(m.Content); s != "" {
				lastPrevUser, lastPrevAssistant = prevUser, prevAssistant
				// Two user messages in a row: the reply to the first
				// one is not a reply to the second.
				prevUser, prevAssistant = s, ""
				users = append(users, s)
			}
		case "assistant":
			if s := textOf(m.Content); s != "" {
				prevAssistant = s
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
		t.PrevUser, t.PrevAssistant = lastPrevUser, lastPrevAssistant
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

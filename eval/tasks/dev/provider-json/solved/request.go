// Package request builds the JSON bodies of chat completion requests.
package request

import (
	"encoding/json"
	"strings"
)

// Message is one chat message.
type Message struct {
	Role    string
	Content string
}

// cachePrefix is the model id prefix of the provider that supports prompt
// caching.
const cachePrefix = "anthropic/"

type payload struct {
	Model    string    `json:"model"`
	Messages []wireMsg `json:"messages"`
}

type wireMsg struct {
	Role         string        `json:"role"`
	Content      string        `json:"content"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type cacheControl struct {
	Type string `json:"type"`
}

// Build returns the JSON body for a chat completion request to model.
func Build(model string, msgs []Message) ([]byte, error) {
	cache := strings.HasPrefix(model, cachePrefix)
	out := payload{Model: model, Messages: make([]wireMsg, 0, len(msgs))}
	for _, m := range msgs {
		msg := wireMsg{Role: m.Role, Content: m.Content}
		if cache && m.Role == "system" {
			msg.CacheControl = &cacheControl{Type: "ephemeral"}
		}
		out.Messages = append(out.Messages, msg)
	}
	return json.Marshal(out)
}

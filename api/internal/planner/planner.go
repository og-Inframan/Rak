// Package planner talks to RAK's planner agent through the agent runtime's
// conversation API (Inframan, Finding #41): POST /v1/conversations, then each
// message with the conversation's ID in X-Inframan-Conversation, its answer
// read as server-sent events.
package planner

import (
	"context"
	"errors"
)

// ErrConversationNotFound is a conversation the planner no longer has: it was
// released again, or sat idle two hours. RAK starts another, seeded with what
// was said.
var ErrConversationNotFound = errors.New("planner: conversation not found")

// Event is one server-sent event of an answer.
type Event struct {
	// Kind is text, tool, done or error.
	Kind string `json:"kind"`
	// Delta is a text event's next words.
	Delta string `json:"delta,omitempty"`
	// Tool and Summary are a tool event's.
	Tool    string `json:"tool,omitempty"`
	Summary string `json:"summary,omitempty"`
	// CostMicros is a done event's.
	CostMicros int64 `json:"cost_micros,omitempty"`
	// Code and Message are an error event's.
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type Client interface {
	NewConversation(ctx context.Context) (string, error)
	// Send sends text and calls emit for each event of the answer, until done
	// or error. It returns ErrConversationNotFound for a 404.
	Send(ctx context.Context, conversationID, text string, emit func(Event)) error
}

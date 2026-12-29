package memory

import (
	"context"
	"time"
)

// Scope addresses a memory partition. Memory is keyed by repo (and optionally a
// chat channel, populated by a later sub-project); never by agent — memory is shared.
type Scope struct {
	Repo    string
	Channel string
}

// RunRecord is the episodic memory of one completed run.
type RunRecord struct {
	Scope         Scope
	SessionID     string
	TaskID        string
	Agent         string // metadata only, NOT a key
	Mode          string
	Prompt        string
	ResultSummary string
	ChangedPaths  []string
	Verdict       string
	Success       bool
	OccurredAt    time.Time
}

// Episode is a recalled past run.
type Episode struct {
	Summary    string    `json:"summary"`
	Agent      string    `json:"agent,omitempty"` // metadata only; memory is shared
	Mode       string    `json:"mode,omitempty"`
	Success    bool      `json:"success"`
	OccurredAt time.Time `json:"occurred_at,omitempty"`
}

// Fact is a recalled durable note about the repo.
type Fact struct {
	Text string   `json:"text"`
	Tags []string `json:"tags,omitempty"` // free-form labels for scoped recall; nil when unknown
}

// Recollection is what Recall returns; ContextText is ready to inject into a prompt.
type Recollection struct {
	Episodes    []Episode `json:"episodes,omitempty"`
	Knowledge   []Fact    `json:"knowledge,omitempty"`
	ContextText string    `json:"context_text,omitempty"`
}

// Memory is TagIt's advisory, best-effort, cross-agent memory port.
type Memory interface {
	Recall(ctx context.Context, scope Scope, query string, limit int) (Recollection, error)
	Record(ctx context.Context, rec RunRecord) error
	Note(ctx context.Context, scope Scope, fact string, tags []string) error
}

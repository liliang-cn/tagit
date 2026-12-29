package memory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/liliang-cn/cortexdb/v2/pkg/cortexdb"
)

// recallOverfetchFactor controls how many raw hits Recall asks the store for
// relative to the caller's limit so repo-scope filtering never starves results.
const recallOverfetchFactor = 3

// BackendInfo describes which memory backend is active.
type BackendInfo struct {
	Mode      string `json:"mode"` // "local", "remote", "none"
	Target    string `json:"target,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

// Reporter is optionally implemented by Memory backends to expose diagnostics.
type Reporter interface {
	Info() BackendInfo
}

// cortexMemory is a local embedded Memory backed directly by CortexDB v2
// (SQLite FTS5/BM25 lexical search; no embedder, no LLM, no network).
type cortexMemory struct {
	db        *cortexdb.DB
	path      string
	namespace string
}

// NewLocal opens (or creates) an embedded CortexDB store at dbPath.
func NewLocal(dbPath string) (Memory, error) {
	cfg := cortexdb.EmbeddedConfig(dbPath)
	db, err := cortexdb.Open(cfg)
	if err != nil {
		return nil, fmt.Errorf("open cortexdb at %q: %w", dbPath, err)
	}
	return &cortexMemory{db: db, path: dbPath, namespace: "tagit"}, nil
}

// NewAgentGo is retained as a compatibility alias for NewLocal.
func NewAgentGo(dbPath string) (Memory, error) {
	return NewLocal(dbPath)
}

func (m *cortexMemory) Info() BackendInfo {
	return BackendInfo{Mode: "local", Target: m.path, Namespace: m.namespace}
}

func (m *cortexMemory) Close() error {
	if m == nil || m.db == nil {
		return nil
	}
	return m.db.Close()
}

func (m *cortexMemory) Record(ctx context.Context, rec RunRecord) error {
	repo := strings.TrimSpace(rec.Scope.Repo)
	meta := map[string]any{
		"source":  "tagit",
		"repo":    repo,
		"agent":   rec.Agent,
		"mode":    rec.Mode,
		"success": rec.Success,
		"kind":    "run",
	}
	if rec.SessionID != "" {
		meta["session_id"] = rec.SessionID
	}
	if rec.TaskID != "" {
		meta["task_id"] = rec.TaskID
	}
	_, err := m.db.SaveMemory(ctx, cortexdb.MemorySaveRequest{
		MemoryID:   newMemoryID("run"),
		UserID:     repo,
		Scope:      cortexdb.MemoryScopeUser,
		Namespace:  m.namespace,
		Role:       "observation",
		Content:    renderRunRecord(rec),
		Importance: 0.5,
		Metadata:   meta,
	})
	if err != nil {
		return fmt.Errorf("record run for scope %q: %w", repo, err)
	}
	return nil
}

func (m *cortexMemory) Note(ctx context.Context, scope Scope, fact string, tags []string) error {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return nil
	}
	repo := strings.TrimSpace(scope.Repo)
	allTags := make([]string, 0, len(tags)+1)
	if repo != "" {
		allTags = append(allTags, repo)
	}
	allTags = append(allTags, tags...)
	meta := map[string]any{
		"source": "tagit",
		"repo":   repo,
		"kind":   "note",
		"tags":   allTags,
	}
	_, err := m.db.SaveMemory(ctx, cortexdb.MemorySaveRequest{
		MemoryID:   newMemoryID("note"),
		UserID:     repo,
		Scope:      cortexdb.MemoryScopeUser,
		Namespace:  m.namespace,
		Role:       "fact",
		Content:    fact,
		Importance: 0.7,
		Metadata:   meta,
	})
	if err != nil {
		return fmt.Errorf("note fact for scope %q: %w", repo, err)
	}
	return nil
}

func (m *cortexMemory) Recall(ctx context.Context, scope Scope, query string, limit int) (Recollection, error) {
	if limit <= 0 {
		limit = 5
	}
	repo := strings.TrimSpace(scope.Repo)
	resp, err := m.db.SearchMemory(ctx, cortexdb.MemorySearchRequest{
		Query:         query,
		UserID:        repo,
		Scope:         cortexdb.MemoryScopeUser,
		Namespace:     m.namespace,
		TopK:          limit * recallOverfetchFactor,
		RetrievalMode: "keyword",
		DisableGraph:  true,
	})
	if err != nil {
		return Recollection{}, fmt.Errorf("recall for scope %q: %w", repo, err)
	}
	return hitsToRecollection(resp.Results, repo, limit), nil
}

func hitsToRecollection(hits []cortexdb.MemorySearchHit, repo string, limit int) Recollection {
	var rec Recollection
	for _, h := range hits {
		mem := h.Memory
		// Strict repo scope isolation.
		memRepo := metaString(mem.Metadata, "repo")
		if memRepo == "" {
			memRepo = mem.UserID
		}
		if repo != "" && memRepo != repo {
			continue
		}
		if len(rec.Episodes)+len(rec.Knowledge) >= limit {
			break
		}
		kind := metaString(mem.Metadata, "kind")
		if kind == "note" || mem.Role == "fact" {
			rec.Knowledge = append(rec.Knowledge, Fact{
				Text: mem.Content,
				Tags: metaStringSlice(mem.Metadata, "tags"),
			})
		} else {
			rec.Episodes = append(rec.Episodes, Episode{
				Summary:    mem.Content,
				Agent:      metaString(mem.Metadata, "agent"),
				Mode:       metaString(mem.Metadata, "mode"),
				Success:    metaBool(mem.Metadata, "success"),
				OccurredAt: mem.CreatedAt,
			})
		}
	}
	rec.ContextText = renderRecollection(rec)
	return rec
}

func newMemoryID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("tagit:%s:%d:%s", prefix, time.Now().UnixNano(), hex.EncodeToString(b[:]))
}

// renderRunRecord turns a RunRecord into a readable multi-line string suitable
// for lexical indexing and later display.
func renderRunRecord(rec RunRecord) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Run by %s in %s mode (success=%t)\n", rec.Agent, rec.Mode, rec.Success)
	if p := strings.TrimSpace(rec.Prompt); p != "" {
		fmt.Fprintf(&b, "Prompt: %s\n", p)
	}
	if r := strings.TrimSpace(rec.ResultSummary); r != "" {
		fmt.Fprintf(&b, "Result: %s\n", r)
	}
	if len(rec.ChangedPaths) > 0 {
		fmt.Fprintf(&b, "Changed: %s\n", strings.Join(rec.ChangedPaths, ", "))
	}
	if v := strings.TrimSpace(rec.Verdict); v != "" {
		fmt.Fprintf(&b, "Verdict: %s\n", v)
	}
	return strings.TrimRight(b.String(), "\n")
}

// renderRecollection builds the prompt-ready ContextText. Returns "" when there
// is nothing to inject.
func renderRecollection(r Recollection) string {
	if len(r.Episodes) == 0 && len(r.Knowledge) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Memory context (from past runs in this repo; advisory, may be stale):")
	for _, f := range r.Knowledge {
		fmt.Fprintf(&b, "\n- Known: %s", oneLine(f.Text))
	}
	for _, e := range r.Episodes {
		fmt.Fprintf(&b, "\n- %s", oneLine(e.Summary))
	}
	return b.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func metaString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func metaBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	if v, ok := m[key].(bool); ok {
		return v
	}
	return false
}

func metaStringSlice(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

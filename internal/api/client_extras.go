package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/agents"
	"github.com/liliang-cn/tagit/internal/domain"
	"github.com/liliang-cn/tagit/internal/memory"
)

// WaitUntilAvailable waits until tagitd responds to health checks or timeout expires.
func (c *Client) WaitUntilAvailable(ctx context.Context, timeout time.Duration) error {
	if c.Available() {
		return nil
	}
	if timeout <= 0 {
		return fmt.Errorf("tagitd is not running")
	}
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if c.Available() {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("tagitd is not running")
			}
		}
	}
}

// UIURL returns the daemon's Web UI URL from api.json, or "" if disabled.
func (c *Client) UIURL() string {
	for _, metaPath := range c.metaPaths {
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var meta struct {
			UIURL string `json:"ui_url"`
		}
		if json.Unmarshal(raw, &meta) == nil && strings.TrimSpace(meta.UIURL) != "" {
			return strings.TrimSpace(meta.UIURL)
		}
	}
	return ""
}

// AgentsList fetches registered agents and their resolved availability from tagitd.
func (c *Client) AgentsList(ctx context.Context) ([]domain.AgentProfile, error) {
	httpClient, baseURL, err := c.httpClient()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/agents", nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("agents list returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var out AgentsListResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// AgentsDetect runs CLI auto-discovery on tagitd.
func (c *Client) AgentsDetect(ctx context.Context, add, pruneMissing bool) (agents.DetectReport, error) {
	httpClient, baseURL, err := c.httpClient()
	if err != nil {
		return agents.DetectReport{}, err
	}
	raw, _ := json.Marshal(AgentsDetectRequest{Add: add, PruneMissing: pruneMissing})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/agents/detect", bytes.NewReader(raw))
	if err != nil {
		return agents.DetectReport{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return agents.DetectReport{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return agents.DetectReport{}, fmt.Errorf("agents detect returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var out agents.DetectReport
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return agents.DetectReport{}, err
	}
	return out, nil
}

// MemoryInfo queries which memory backend tagitd is running.
func (c *Client) MemoryInfo(ctx context.Context) (memory.BackendInfo, error) {
	httpClient, baseURL, err := c.httpClient()
	if err != nil {
		return memory.BackendInfo{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/memory/info", nil)
	if err != nil {
		return memory.BackendInfo{}, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return memory.BackendInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return memory.BackendInfo{}, fmt.Errorf("memory info returned %s", resp.Status)
	}
	var out memory.BackendInfo
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return memory.BackendInfo{}, err
	}
	return out, nil
}

// MemoryRecall queries tagitd's memory backend.
func (c *Client) MemoryRecall(ctx context.Context, repo, query string, limit int) (memory.Recollection, error) {
	httpClient, baseURL, err := c.httpClient()
	if err != nil {
		return memory.Recollection{}, err
	}
	raw, _ := json.Marshal(MemoryRecallRequest{Repo: repo, Query: query, Limit: limit})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/memory/recall", bytes.NewReader(raw))
	if err != nil {
		return memory.Recollection{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return memory.Recollection{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return memory.Recollection{}, fmt.Errorf("memory recall returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var out memory.Recollection
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return memory.Recollection{}, err
	}
	return out, nil
}

// MemoryNote stores a durable repo fact via tagitd's memory backend.
func (c *Client) MemoryNote(ctx context.Context, repo, fact string, tags []string) error {
	httpClient, baseURL, err := c.httpClient()
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(MemoryNoteRequest{Repo: repo, Fact: fact, Tags: tags})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/memory/note", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("memory note returned %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

// clientMemory adapts *Client to memory.Memory so CLI/MCP processes delegate
// memory reads and writes to tagitd instead of opening cortex.db directly.
type clientMemory struct {
	c *Client
}

// NewMemoryClient returns a memory.Memory backed by tagitd's HTTP API.
func NewMemoryClient(c *Client) memory.Memory {
	return &clientMemory{c: c}
}

func (m *clientMemory) Recall(ctx context.Context, scope memory.Scope, query string, limit int) (memory.Recollection, error) {
	return m.c.MemoryRecall(ctx, scope.Repo, query, limit)
}

func (m *clientMemory) Record(_ context.Context, _ memory.RunRecord) error {
	return nil
}

func (m *clientMemory) Note(ctx context.Context, scope memory.Scope, fact string, tags []string) error {
	return m.c.MemoryNote(ctx, scope.Repo, fact, tags)
}

package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AgentSummary describes one configured coding-agent profile.
type AgentSummary struct {
	ID           string   `json:"id"`
	DisplayName  string   `json:"display_name"`
	Command      string   `json:"command"`
	Availability string   `json:"availability"`
	Aliases      []string `json:"aliases,omitempty"`
}

// AgentsOutput is what tagit_agents returns.
type AgentsOutput struct {
	Agents []AgentSummary `json:"agents"`
}

func (h *handlers) agentsList(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, AgentsOutput, error) {
	lister, ok := h.daemon.(AgentLister)
	if !ok {
		return nil, AgentsOutput{}, fmt.Errorf("agent listing not supported by this daemon")
	}
	items, err := lister.AgentsList(ctx)
	if err != nil {
		return nil, AgentsOutput{}, fmt.Errorf("list agents: %w", err)
	}
	out := make([]AgentSummary, 0, len(items))
	for _, p := range items {
		out = append(out, AgentSummary{
			ID:           p.ID,
			DisplayName:  p.DisplayName,
			Command:      p.Command,
			Availability: string(p.Availability),
			Aliases:      p.Aliases,
		})
	}
	return nil, AgentsOutput{Agents: out}, nil
}

func (h *handlers) jobApprove(ctx context.Context, _ *mcp.CallToolRequest, in JobInput) (*mcp.CallToolResult, JobOutput, error) {
	return h.jobDecision(ctx, in.JobID, true)
}

func (h *handlers) jobReject(ctx context.Context, _ *mcp.CallToolRequest, in JobInput) (*mcp.CallToolResult, JobOutput, error) {
	return h.jobDecision(ctx, in.JobID, false)
}

func (h *handlers) jobDecision(ctx context.Context, rawID string, approve bool) (*mcp.CallToolResult, JobOutput, error) {
	approver, ok := h.daemon.(JobApprover)
	if !ok {
		return nil, JobOutput{}, fmt.Errorf("job approval not supported by this daemon")
	}
	id := strings.TrimSpace(rawID)
	if id == "" {
		return nil, JobOutput{}, fmt.Errorf("job_id is required")
	}
	var err error
	if approve {
		_, err = approver.QueueApprove(ctx, id)
	} else {
		_, err = approver.QueueReject(ctx, id)
	}
	if err != nil {
		return nil, JobOutput{}, err
	}
	status := "rejected"
	if approve {
		status = "approved"
	}
	return nil, JobOutput{JobID: id, Status: status, Terminal: !approve}, nil
}

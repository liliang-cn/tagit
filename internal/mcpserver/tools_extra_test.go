package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/liliang-cn/tagit/internal/domain"
	"github.com/liliang-cn/tagit/internal/queue"
)

type fakeExtendedDaemon struct {
	fakeDaemon
	agents   []domain.AgentProfile
	approved []string
	rejected []string
}

func (f *fakeExtendedDaemon) AgentsList(_ context.Context) ([]domain.AgentProfile, error) {
	return f.agents, nil
}

func (f *fakeExtendedDaemon) QueueApprove(_ context.Context, id string) (queue.Request, error) {
	f.approved = append(f.approved, id)
	return queue.Request{ID: id, Status: queue.StatusRunning}, nil
}

func (f *fakeExtendedDaemon) QueueReject(_ context.Context, id string) (queue.Request, error) {
	f.rejected = append(f.rejected, id)
	return queue.Request{ID: id, Status: queue.StatusRejected}, nil
}

func TestMCPExtraToolsAgentsAndApproval(t *testing.T) {
	d := &fakeExtendedDaemon{
		agents: []domain.AgentProfile{
			{ID: "codex", DisplayName: "Codex", Command: "/opt/homebrew/bin/codex", Availability: domain.AgentAvailabilityAvailable},
		},
	}
	srv := NewServer(Options{Daemon: d, DefaultWorkingDir: t.TempDir()})
	c1, c2 := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Run(ctx, c1) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, c2, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "tagit_agents", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("tagit_agents error = %v", err)
	}
	var out AgentsOutput
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &out); err != nil {
		t.Fatalf("decode agents: %v", err)
	}
	if len(out.Agents) != 1 || out.Agents[0].ID != "codex" {
		t.Fatalf("unexpected agents: %+v", out.Agents)
	}

	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "tagit_approve", Arguments: map[string]any{"job_id": "job_1"}}); err != nil {
		t.Fatalf("tagit_approve error = %v", err)
	}
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "tagit_reject", Arguments: map[string]any{"job_id": "job_2"}}); err != nil {
		t.Fatalf("tagit_reject error = %v", err)
	}
	if len(d.approved) != 1 || d.approved[0] != "job_1" || len(d.rejected) != 1 || d.rejected[0] != "job_2" {
		t.Fatalf("decisions mismatch: approved=%v rejected=%v", d.approved, d.rejected)
	}
}

func TestMCPReadOnlyHidesApproveRejectKeepsAgents(t *testing.T) {
	d := &fakeExtendedDaemon{}
	srv := NewServer(Options{Daemon: d, ReadOnly: true, DefaultWorkingDir: t.TempDir()})
	c1, c2 := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Run(ctx, c1) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, c2, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer session.Close()

	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools error = %v", err)
	}
	have := map[string]bool{}
	for _, tl := range list.Tools {
		have[tl.Name] = true
	}
	if !have["tagit_agents"] {
		t.Fatal("expected tagit_agents in read-only mode")
	}
	if have["tagit_approve"] || have["tagit_reject"] {
		t.Fatalf("mutating approval tools exposed in read-only mode: %v", have)
	}
}

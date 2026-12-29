package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/liliang-cn/tagit/internal/domain"
)

func TestDetectAndSyncAddsAndPrunes(t *testing.T) {
	binDir := t.TempDir()
	fakeCodex := filepath.Join(binDir, "codex")
	if err := os.WriteFile(fakeCodex, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	reg, err := DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "agents.json")
	reg.SetUserConfigPath(cfgPath)
	if err := reg.Add(domain.AgentProfile{
		ID:           "ghost",
		DisplayName:  "Ghost",
		Command:      filepath.Join(binDir, "missing-cli"),
		Availability: domain.AgentAvailabilityPlanned,
	}); err != nil {
		t.Fatal(err)
	}

	report, err := DetectAndSync(context.Background(), reg, true, true)
	if err != nil {
		t.Fatalf("DetectAndSync() error = %v", err)
	}
	if len(report.Pruned) != 1 || report.Pruned[0] != "ghost" {
		t.Fatalf("expected ghost pruned, got %v", report.Pruned)
	}
	if len(report.Added) != 1 || report.Added[0] != "codex" {
		t.Fatalf("expected codex added, got %v", report.Added)
	}
	if _, ok := reg.Get("codex"); !ok {
		t.Fatal("codex should be registered")
	}
	if _, ok := reg.Get("ghost"); ok {
		t.Fatal("ghost should be pruned")
	}
}

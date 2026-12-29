package memory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRemoteConfigFromFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CORTEXDB_REMOTE", "")
	t.Setenv("CORTEXDB_TOKEN", "")
	t.Setenv("CORTEXDB_NAMESPACE", "")

	if _, ok := LoadRemoteConfig(dir); ok {
		t.Fatal("expected no remote config when unset")
	}

	if err := os.WriteFile(filepath.Join(dir, "memory.json"), []byte(`{"remote":"10.0.0.1:47821","token":"file-tok","namespace":"team"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, ok := LoadRemoteConfig(dir)
	if !ok || cfg.Remote != "10.0.0.1:47821" || cfg.Token != "file-tok" || cfg.Namespace != "team" {
		t.Fatalf("from file: got %+v ok=%v", cfg, ok)
	}

	t.Setenv("CORTEXDB_REMOTE", "10.0.0.2:47821")
	t.Setenv("CORTEXDB_TOKEN", "env-tok")
	cfg, ok = LoadRemoteConfig(dir)
	if !ok || cfg.Remote != "10.0.0.2:47821" || cfg.Token != "env-tok" || cfg.Namespace != "team" {
		t.Fatalf("env override: got %+v ok=%v", cfg, ok)
	}
}

func TestOpenFallsBackToLocal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CORTEXDB_REMOTE", "")
	mem, err := Open(dir)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	rep, ok := mem.(Reporter)
	if !ok {
		t.Fatalf("expected Reporter, got %T", mem)
	}
	info := rep.Info()
	if info.Mode != "local" || info.Target == "" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

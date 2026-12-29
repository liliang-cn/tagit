package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liliang-cn/cortexdb/v2/pkg/cortexdb"
	"github.com/liliang-cn/cortexdb/v2/pkg/rpc"
	rpcv1 "github.com/liliang-cn/cortexdb/v2/pkg/rpc/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/structpb"
)

// RemoteConfig configures a shared CortexDB gRPC backend.
type RemoteConfig struct {
	Remote    string `json:"remote"`
	Token     string `json:"token,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

// LoadRemoteConfig reads shared CortexDB configuration from environment
// variables (CORTEXDB_REMOTE, CORTEXDB_TOKEN, CORTEXDB_NAMESPACE) with
// fallback to <controlDir>/memory.json.
func LoadRemoteConfig(controlDir string) (RemoteConfig, bool) {
	cfg := RemoteConfig{}
	if strings.TrimSpace(controlDir) != "" {
		raw, err := os.ReadFile(filepath.Join(controlDir, "memory.json"))
		if err == nil {
			_ = json.Unmarshal(raw, &cfg)
		}
	}
	if v := strings.TrimSpace(os.Getenv("CORTEXDB_REMOTE")); v != "" {
		cfg.Remote = v
	}
	if v := strings.TrimSpace(os.Getenv("CORTEXDB_TOKEN")); v != "" {
		cfg.Token = v
	}
	if v := strings.TrimSpace(os.Getenv("CORTEXDB_NAMESPACE")); v != "" {
		cfg.Namespace = v
	}
	cfg.Remote = strings.TrimSpace(cfg.Remote)
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.Namespace = strings.TrimSpace(cfg.Namespace)
	if cfg.Namespace == "" {
		cfg.Namespace = "default"
	}
	return cfg, cfg.Remote != ""
}

// Open opens TagIt's memory backend for controlDir: if shared CortexDB is
// configured (env or memory.json), it connects over gRPC and falls back to
// local embedded CortexDB if the remote dial fails.
func Open(controlDir string) (Memory, error) {
	if cfg, ok := LoadRemoteConfig(controlDir); ok {
		remote, err := NewRemote(cfg)
		if err == nil {
			return remote, nil
		}
		log.Printf("[memory] shared CortexDB (%s) unavailable, falling back to local: %v", cfg.Remote, err)
	}
	dbPath := filepath.Join(controlDir, "memory", "cortex.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("mkdir memory dir: %w", err)
	}
	return NewLocal(dbPath)
}

type remoteMemory struct {
	conn      *grpc.ClientConn
	client    rpcv1.MemoryServiceClient
	endpoint  string
	token     string
	namespace string
}

// NewRemote connects to a shared CortexDB gRPC server (e.g. 192.168.123.253:47821).
func NewRemote(cfg RemoteConfig) (Memory, error) {
	if strings.TrimSpace(cfg.Remote) == "" {
		return nil, fmt.Errorf("remote cortexdb address is empty")
	}
	target, creds, err := rpc.Endpoint(cfg.Remote)
	if err != nil {
		return nil, fmt.Errorf("parse cortexdb remote %q: %w", cfg.Remote, err)
	}
	opts := append([]grpc.DialOption{grpc.WithTransportCredentials(creds)}, rpc.DialOptions()...)
	conn, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, fmt.Errorf("dial cortexdb %q: %w", target, err)
	}
	ns := strings.TrimSpace(cfg.Namespace)
	if ns == "" {
		ns = "default"
	}
	return &remoteMemory{
		conn:      conn,
		client:    rpcv1.NewMemoryServiceClient(conn),
		endpoint:  target,
		token:     strings.TrimSpace(cfg.Token),
		namespace: ns,
	}, nil
}

func (m *remoteMemory) Info() BackendInfo {
	return BackendInfo{Mode: "remote", Target: m.endpoint, Namespace: m.namespace}
}

func (m *remoteMemory) Close() error {
	if m == nil || m.conn == nil {
		return nil
	}
	return m.conn.Close()
}

func (m *remoteMemory) authCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if m.token != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+m.token)
		}
		return ctx, cancel
	}
	if m.token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+m.token)
	}
	return ctx, func() {}
}

func (m *remoteMemory) Record(ctx context.Context, rec RunRecord) error {
	repo := strings.TrimSpace(rec.Scope.Repo)
	metaStruct, _ := structpb.NewStruct(map[string]any{
		"source":     "tagit",
		"repo":       repo,
		"agent":      rec.Agent,
		"mode":       rec.Mode,
		"success":    rec.Success,
		"kind":       "run",
		"session_id": rec.SessionID,
		"task_id":    rec.TaskID,
	})
	rctx, cancel := m.authCtx(ctx)
	defer cancel()
	_, err := m.client.SaveMemory(rctx, &rpcv1.SaveMemoryRequest{
		MemoryId:   newMemoryID("run"),
		UserId:     repo,
		Scope:      cortexdb.MemoryScopeUser,
		Namespace:  m.namespace,
		Role:       "observation",
		Content:    renderRunRecord(rec),
		Importance: 0.5,
		Metadata:   metaStruct,
	})
	if err != nil {
		return fmt.Errorf("remote record run for scope %q: %w", repo, err)
	}
	return nil
}

func (m *remoteMemory) Note(ctx context.Context, scope Scope, fact string, tags []string) error {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return nil
	}
	repo := strings.TrimSpace(scope.Repo)
	tagVals := make([]any, 0, len(tags)+1)
	if repo != "" {
		tagVals = append(tagVals, repo)
	}
	for _, t := range tags {
		if strings.TrimSpace(t) != "" {
			tagVals = append(tagVals, t)
		}
	}
	metaStruct, _ := structpb.NewStruct(map[string]any{
		"source": "tagit",
		"repo":   repo,
		"kind":   "note",
		"tags":   tagVals,
	})
	rctx, cancel := m.authCtx(ctx)
	defer cancel()
	_, err := m.client.SaveMemory(rctx, &rpcv1.SaveMemoryRequest{
		MemoryId:   newMemoryID("note"),
		UserId:     repo,
		Scope:      cortexdb.MemoryScopeUser,
		Namespace:  m.namespace,
		Role:       "fact",
		Content:    fact,
		Importance: 0.7,
		Metadata:   metaStruct,
	})
	if err != nil {
		return fmt.Errorf("remote note fact for scope %q: %w", repo, err)
	}
	return nil
}

func (m *remoteMemory) Recall(ctx context.Context, scope Scope, query string, limit int) (Recollection, error) {
	if limit <= 0 {
		limit = 5
	}
	repo := strings.TrimSpace(scope.Repo)
	rctx, cancel := m.authCtx(ctx)
	defer cancel()
	resp, err := m.client.SearchMemory(rctx, &rpcv1.SearchMemoryRequest{
		Query:         query,
		UserId:        repo,
		Scope:         cortexdb.MemoryScopeUser,
		Namespace:     m.namespace,
		TopK:          int32(limit * recallOverfetchFactor),
		RetrievalMode: "auto",
	})
	if err != nil {
		return Recollection{}, fmt.Errorf("remote recall for scope %q: %w", repo, err)
	}
	converted := make([]cortexdb.MemorySearchHit, 0, len(resp.GetResults()))
	for _, hit := range resp.GetResults() {
		pm := hit.GetMemory()
		if pm == nil {
			continue
		}
		var meta map[string]any
		if pm.GetMetadata() != nil {
			meta = pm.GetMetadata().AsMap()
		}
		var createdAt time.Time
		if pm.GetCreatedAt() != nil {
			createdAt = pm.GetCreatedAt().AsTime()
		}
		converted = append(converted, cortexdb.MemorySearchHit{
			Score: hit.GetScore(),
			Memory: cortexdb.MemoryRecord{
				ID:         pm.GetId(),
				UserID:     pm.GetUserId(),
				Scope:      pm.GetScope(),
				Namespace:  pm.GetNamespace(),
				Role:       pm.GetRole(),
				Content:    pm.GetContent(),
				Metadata:   meta,
				Importance: pm.GetImportance(),
				CreatedAt:  createdAt,
			},
		})
	}
	return hitsToRecollection(converted, repo, limit), nil
}

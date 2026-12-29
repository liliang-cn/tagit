package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/agents"
	"github.com/liliang-cn/tagit/internal/artifacts"
	"github.com/liliang-cn/tagit/internal/curia"
	"github.com/liliang-cn/tagit/internal/domain"
	"github.com/liliang-cn/tagit/internal/history"
	"github.com/liliang-cn/tagit/internal/memory"
	"github.com/liliang-cn/tagit/internal/policy"
	"github.com/liliang-cn/tagit/internal/queue"
	"github.com/liliang-cn/tagit/internal/scheduler"
	"github.com/liliang-cn/tagit/internal/sqliteutil"
	"github.com/liliang-cn/tagit/internal/store"
	"github.com/liliang-cn/tagit/internal/syncdb"
	"github.com/liliang-cn/tagit/internal/tagitpath"
	"github.com/liliang-cn/tagit/internal/taskstore"
)

// ErrUnavailable indicates the current environment does not permit local listeners.
var ErrUnavailable = errors.New("local api transport unavailable")

// QueueCanceler interrupts a daemon-managed queue job.
type QueueCanceler interface {
	CancelQueueJob(ctx context.Context, id string) (queue.Request, error)
}

// Server exposes a JSON API over a Unix domain socket and an optional
// loopback HTTP listener for the embedded Web UI.
type Server struct {
	httpServer   *http.Server
	uiServer     *http.Server
	workDir      string
	metaPath     string
	network      string
	address      string
	socketPath   string
	uiAddr       string
	uiURL        string
	uiHandler    http.Handler
	queueStore   queue.Backend
	sessionStore history.Backend
	canceler     QueueCanceler
	registry     *agents.Registry
	mem          memory.Memory
	acpPort      int
}

// NewServer constructs the API server.
func NewServer(workDir string, queueStore queue.Backend, sessionStore history.Backend) *Server {
	socketPath := tagitpath.Join(workDir, "run", "tagitd.sock")
	server := &Server{
		workDir:      workDir,
		metaPath:     tagitpath.Join(workDir, "run", "api.json"),
		socketPath:   socketPath,
		queueStore:   queueStore,
		sessionStore: sessionStore,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", server.handleHealth)
	mux.HandleFunc("/status", server.handleStatus)
	mux.HandleFunc("/acp/status", server.handleAcpStatus)
	mux.HandleFunc("/submit", server.handleSubmit)
	mux.HandleFunc("/artifacts", server.handleArtifactList)
	mux.HandleFunc("/artifacts/", server.handleArtifactShow)
	mux.HandleFunc("/curia/reputation", server.handleCuriaReputation)
	mux.HandleFunc("/events", server.handleEventList)
	mux.HandleFunc("/events/", server.handleEventShow)
	mux.HandleFunc("/queue", server.handleQueueList)
	mux.HandleFunc("/queue/", server.handleQueueShow)
	mux.HandleFunc("/queue-inspect/", server.handleQueueInspect)
	mux.HandleFunc("/queue-events/", server.handleQueueEventStream)
	mux.HandleFunc("/recovery", server.handleRecoveryList)
	mux.HandleFunc("/results/", server.handleResultShow)
	mux.HandleFunc("/plans/", server.handlePlanShow)
	mux.HandleFunc("/plans/apply", server.handlePlanApply)
	mux.HandleFunc("/plans/inbox", server.handlePlanInbox)
	mux.HandleFunc("/plans/preview", server.handlePlanPreview)
	mux.HandleFunc("/plans/rollback", server.handlePlanRollback)
	mux.HandleFunc("/sessions", server.handleSessionList)
	mux.HandleFunc("/sessions/", server.handleSessionShow)
	mux.HandleFunc("/session-inspect/", server.handleSessionInspect)
	mux.HandleFunc("/tasks", server.handleTaskList)
	mux.HandleFunc("/tasks/", server.handleTaskShow)
	mux.HandleFunc("/workspaces", server.handleWorkspaceList)
	mux.HandleFunc("/workspaces/", server.handleWorkspaceShow)
	mux.HandleFunc("/agents", server.handleAgentsList)
	mux.HandleFunc("/agents/detect", server.handleAgentsDetect)
	mux.HandleFunc("/memory/info", server.handleMemoryInfo)
	mux.HandleFunc("/memory/recall", server.handleMemoryRecall)
	mux.HandleFunc("/memory/note", server.handleMemoryNote)
	mux.HandleFunc("/", server.handleRoot)

	server.httpServer = &http.Server{
		Handler: mux,
	}
	return server
}

// SetQueueCanceler attaches an optional daemon-owned queue canceler.
func (s *Server) SetQueueCanceler(canceler QueueCanceler) {
	s.canceler = canceler
}

// SetRegistry attaches the daemon's agent registry for /agents endpoints.
func (s *Server) SetRegistry(reg *agents.Registry) {
	s.registry = reg
}

// SetMemory attaches the daemon's memory backend for /memory endpoints.
func (s *Server) SetMemory(mem memory.Memory) {
	s.mem = mem
}

// SetUIAddr sets the optional TCP loopback address for the Web UI (e.g. "127.0.0.1:43820").
func (s *Server) SetUIAddr(addr string) {
	s.uiAddr = strings.TrimSpace(addr)
}

// SetUIHandler sets the HTTP handler served at "/" for the embedded Web UI.
func (s *Server) SetUIHandler(h http.Handler) {
	s.uiHandler = h
}

// UIURL returns the bound Web UI URL, or "" if the UI listener is disabled.
func (s *Server) UIURL() string {
	return s.uiURL
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if s.uiHandler != nil {
		s.uiHandler.ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

// SetACPPort attaches the configured ACP port.
func (s *Server) SetACPPort(port int) {
	s.acpPort = port
}

// Start begins serving on the Unix domain socket.
func (s *Server) Start(ctx context.Context) error {
	runDir := filepath.Dir(s.socketPath)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return fmt.Errorf("create socket directory: %w", err)
	}

	_ = os.Remove(s.socketPath)
	listener, err := net.Listen("unix", s.socketPath)
	if err == nil {
		s.network = "unix"
		s.address = s.socketPath
	} else {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		s.network = "tcp"
		s.address = listener.Addr().String()
	}
	var uiListener net.Listener
	if s.uiAddr != "" && !strings.EqualFold(s.uiAddr, "off") && !strings.EqualFold(s.uiAddr, "none") {
		ln, uiErr := net.Listen("tcp", s.uiAddr)
		if uiErr == nil {
			uiListener = ln
			s.uiURL = "http://" + ln.Addr().String()
			s.uiServer = &http.Server{
				Handler:           s.httpServer.Handler,
				ReadHeaderTimeout: 10 * time.Second,
			}
		}
	}

	if err := s.writeMeta(); err != nil {
		_ = listener.Close()
		if uiListener != nil {
			_ = uiListener.Close()
		}
		return err
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.httpServer.Shutdown(shutdownCtx)
		if s.uiServer != nil {
			_ = s.uiServer.Shutdown(shutdownCtx)
		}
		_ = os.Remove(s.socketPath)
		_ = os.Remove(s.metaPath)
	}()

	go func() {
		_ = s.httpServer.Serve(listener)
	}()
	if uiListener != nil && s.uiServer != nil {
		go func() {
			_ = s.uiServer.Serve(uiListener)
		}()
	}
	return nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleAcpStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, ACPStatusResponse{
		Enabled: s.acpPort > 0,
		Port:    s.acpPort,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	workDir := s.workDir
	queueItems, _ := s.queueStore.List(r.Context())
	sessionItems, _ := s.sessionStore.List(r.Context())
	artifactItems, _ := preferredArtifactStore(workDir).List(r.Context(), "")
	rageReviews := 0
	for _, item := range artifactItems {
		if item.Kind == domain.ArtifactKindRageReview {
			rageReviews++
		}
	}
	eventItems, _ := preferredEventStore(workDir).ListEvents(r.Context(), store.EventFilter{})
	activeLeases := 0
	releasedLeases := 0
	recoveredLeases := 0
	pendingApprovalTasks := 0
	if leaseStore, err := scheduler.NewLeaseStore(workDir); err == nil {
		if items, err := leaseStore.ListByStatus(r.Context(), scheduler.LeaseStatusActive); err == nil {
			activeLeases = len(items)
			for _, item := range items {
				pendingApprovalTasks += len(item.PendingApprovalTaskIDs)
			}
		}
		if items, err := leaseStore.ListByStatus(r.Context(), scheduler.LeaseStatusRecovered); err == nil {
			recoveredLeases = len(items)
			for _, item := range items {
				pendingApprovalTasks += len(item.PendingApprovalTaskIDs)
			}
		}
		if items, err := leaseStore.ListByStatus(r.Context(), scheduler.LeaseStatusReleased); err == nil {
			releasedLeases = len(items)
		}
	}
	preparedWorkspaces := 0
	releasedWorkspaces := 0
	reclaimedWorkspaces := 0
	mergedWorkspaces := 0
	if items, err := s.listAllWorkspaces(r.Context()); err == nil {
		for _, item := range items {
			switch item.Status {
			case "prepared":
				preparedWorkspaces++
			case "released":
				releasedWorkspaces++
			case "reclaimed":
				reclaimedWorkspaces++
			case "merged":
				mergedWorkspaces++
			}
		}
	}
	recoverableSessions := 0
	if items, err := scheduler.RecoverableSessions(r.Context(), workDir); err == nil {
		recoverableSessions = len(items)
	}
	sqlitePath := sqliteutil.DBPath(workDir)
	sqliteEnabled := false
	sqliteBytes := int64(0)
	if info, err := os.Stat(sqlitePath); err == nil {
		sqliteEnabled = true
		sqliteBytes = info.Size()
	}
	writeJSON(w, http.StatusOK, StatusResponse{
		QueueItems:           len(queueItems),
		Sessions:             len(sessionItems),
		Artifacts:            len(artifactItems),
		RageReviews:          rageReviews,
		Events:               len(eventItems),
		ActiveLeases:         activeLeases,
		ReleasedLeases:       releasedLeases,
		RecoveredLeases:      recoveredLeases,
		PendingApprovalTasks: pendingApprovalTasks,
		RecoverableSessions:  recoverableSessions,
		PreparedWorkspaces:   preparedWorkspaces,
		ReleasedWorkspaces:   releasedWorkspaces,
		ReclaimedWorkspaces:  reclaimedWorkspaces,
		MergedWorkspaces:     mergedWorkspaces,
		SQLiteEnabled:        sqliteEnabled,
		SQLitePath:           sqlitePath,
		SQLiteBytes:          sqliteBytes,
		UIURL:                s.uiURL,
		MemoryBackend:        s.memoryBackendInfo(),
	})
}

func (s *Server) handleCuriaReputation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	workDir := s.workDir
	store := curia.NewReputationStore(workDir)
	items, err := store.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reviewer := strings.TrimSpace(r.URL.Query().Get("reviewer"))
	if reviewer != "" {
		filtered := make([]curia.ReputationRecord, 0, 1)
		for _, item := range items {
			if item.AgentID == reviewer {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	writeJSON(w, http.StatusOK, CuriaReputationResponse{Items: items})
}

func (s *Server) writeMeta() error {
	meta := map[string]string{
		"network": s.network,
		"address": s.address,
	}
	if s.uiURL != "" {
		meta["ui_url"] = s.uiURL
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal api metadata: %w", err)
	}
	if err := os.WriteFile(s.metaPath, raw, 0o644); err != nil {
		return fmt.Errorf("write api metadata: %w", err)
	}
	return nil
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req SubmitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jobID := fmt.Sprintf("job_%d", time.Now().UTC().UnixNano())
	record := queue.Request{
		ID:                  jobID,
		GraphFile:           req.GraphFile,
		Graph:               toQueueGraph(req.Graph),
		Prompt:              req.Prompt,
		Mode:                req.Mode,
		StarterAgent:        req.StarterAgent,
		Delegates:           req.Delegates,
		WorkingDir:          req.WorkingDir,
		PolicyOverride:      req.PolicyOverride,
		PolicyOverrideActor: req.PolicyOverrideActor,
		Continuous:          req.Continuous,
		MaxRounds:           req.MaxRounds,
	}
	if record.PolicyOverride && record.PolicyOverrideActor == "" {
		record.PolicyOverrideActor = policy.OverrideActor()
	}
	if err := s.queueStore.Enqueue(r.Context(), record); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusAccepted, SubmitResponse{JobID: jobID})
}

func toQueueGraph(in *GraphSubmitRequest) *queue.GraphSpec {
	if in == nil {
		return nil
	}
	nodes := make([]queue.GraphNode, 0, len(in.Nodes))
	for _, node := range in.Nodes {
		nodes = append(nodes, queue.GraphNode{
			ID:              node.ID,
			Title:           node.Title,
			Agent:           node.Agent,
			Strategy:        node.Strategy,
			Dependencies:    node.Dependencies,
			Senators:        node.Senators,
			Quorum:          node.Quorum,
			ArbitrationMode: node.ArbitrationMode,
			Arbitrator:      node.Arbitrator,
		})
	}
	return &queue.GraphSpec{
		Prompt: in.Prompt,
		Nodes:  nodes,
	}
}

func preferredEventStore(workDir string) store.EventStore {
	sqliteStore, err := store.NewSQLiteEventStore(workDir)
	if err == nil {
		return sqliteStore
	}
	return store.NewFileEventStore(workDir)
}

func preferredHistoryStore(workDir string) history.Backend {
	sqliteStore, err := history.NewSQLiteStore(workDir)
	if err == nil {
		return sqliteStore
	}
	return history.NewStore(workDir)
}

func preferredTaskStore(workDir string) store.TaskStore {
	sqliteStore, err := taskstore.NewSQLiteStore(workDir)
	if err == nil {
		return sqliteStore
	}
	return taskstore.NewStore(workDir)
}

func preferredArtifactStore(workDir string) artifacts.Backend {
	sqliteStore, err := artifacts.NewSQLiteStore(workDir)
	if err == nil {
		return sqliteStore
	}
	return artifacts.NewFileStore(workDir)
}

func syncWorkspaceMetadata(ctx context.Context, workDir string) error {
	return syncdb.NewWorkspace(workDir).Run(ctx)
}

func (s *Server) updateSessionStatus(ctx context.Context, workDir, sessionID, status string) error {
	sessionStore := preferredHistoryStore(workDir)
	session, err := sessionStore.Get(ctx, sessionID)
	if err != nil {
		if s.sessionStore == nil {
			return err
		}
		session, err = s.sessionStore.Get(ctx, sessionID)
		if err != nil {
			return err
		}
	}
	session.Status = status
	session.UpdatedAt = time.Now().UTC()
	if err := sessionStore.Save(ctx, session); err != nil {
		if s.sessionStore == nil {
			return err
		}
	}
	if s.sessionStore == nil {
		return nil
	}
	if err := s.sessionStore.Save(ctx, session); err != nil {
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

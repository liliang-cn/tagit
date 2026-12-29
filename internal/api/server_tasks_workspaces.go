package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/events"
	"github.com/liliang-cn/tagit/internal/queue"
	"github.com/liliang-cn/tagit/internal/scheduler"
	"github.com/liliang-cn/tagit/internal/store"
	workspacepkg "github.com/liliang-cn/tagit/internal/workspace"
)

func (s *Server) handleArtifactList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	workDir := s.workDir
	store := preferredArtifactStore(workDir)
	items, err := store.List(r.Context(), r.URL.Query().Get("session"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleArtifactShow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/artifacts/")
	if id == "" {
		http.Error(w, "missing artifact id", http.StatusBadRequest)
		return
	}
	workDir := s.workDir
	store := preferredArtifactStore(workDir)
	item, err := store.Get(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleEventList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	workDir := s.workDir
	eventStore := preferredEventStore(workDir)
	items, err := eventStore.ListEvents(r.Context(), store.EventFilter{
		SessionID: r.URL.Query().Get("session"),
		TaskID:    r.URL.Query().Get("task"),
		Type:      events.Type(r.URL.Query().Get("type")),
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, EventListResponse{Items: items})
}

func (s *Server) handleEventShow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/events/")
	if id == "" {
		http.Error(w, "missing event id", http.StatusBadRequest)
		return
	}
	workDir := s.workDir
	eventStore := preferredEventStore(workDir)
	items, err := eventStore.ListEvents(r.Context(), store.EventFilter{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, item := range items {
		if item.ID != id {
			continue
		}
		writeJSON(w, http.StatusOK, item)
		return
	}
	http.Error(w, "event not found", http.StatusNotFound)
}

func (s *Server) handleRecoveryList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	workDir := s.workDir
	if err := syncWorkspaceMetadata(r.Context(), workDir); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	items, err := scheduler.RecoverableSessions(r.Context(), workDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, RecoveryListResponse{Items: items})
}

func (s *Server) handleTaskList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	workDir := s.workDir
	taskStore := preferredTaskStore(workDir)
	items, err := taskStore.ListTasksBySession(r.Context(), r.URL.Query().Get("session"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, TaskListResponse{Items: items})
}

func (s *Server) handleTaskShow(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/tasks/")
	if strings.HasSuffix(id, "/approve") {
		s.handleTaskApproval(w, r, strings.TrimSuffix(id, "/approve"), true)
		return
	}
	if strings.HasSuffix(id, "/reject") {
		s.handleTaskApproval(w, r, strings.TrimSuffix(id, "/reject"), false)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id == "" {
		http.Error(w, "missing task id", http.StatusBadRequest)
		return
	}
	workDir := s.workDir
	taskStore := preferredTaskStore(workDir)
	item, err := taskStore.GetTask(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleTaskApproval(w http.ResponseWriter, r *http.Request, id string, approved bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id == "" {
		http.Error(w, "missing task id", http.StatusBadRequest)
		return
	}
	workDir := s.workDir
	taskStore := preferredTaskStore(workDir)
	eventStore := preferredEventStore(workDir)
	lifecycle := scheduler.NewGraphLifecycle(taskStore, eventStore)
	var err error
	if approved {
		err = lifecycle.ApproveTask(r.Context(), id)
	} else {
		err = lifecycle.RejectTask(r.Context(), id)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	item, err := taskStore.GetTask(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	sessionStore := preferredHistoryStore(workDir)
	if session, err := sessionStore.Get(r.Context(), item.SessionID); err == nil {
		if approved {
			session.Status = "running"
		} else {
			session.Status = "failed"
		}
		session.UpdatedAt = time.Now().UTC()
		_ = sessionStore.Save(r.Context(), session)
	}
	if leaseStore, err := scheduler.NewLeaseStore(workDir); err == nil {
		if lease, err := leaseStore.Get(r.Context(), item.SessionID); err == nil {
			pending := make([]string, 0, len(lease.PendingApprovalTaskIDs))
			for _, taskID := range lease.PendingApprovalTaskIDs {
				if taskID == id {
					continue
				}
				pending = append(pending, taskID)
			}
			if err := leaseStore.UpdatePendingApprovalTaskIDs(r.Context(), item.SessionID, pending); err == nil {
				_ = eventStore.AppendEvent(r.Context(), events.Record{
					ID:         "evt_" + item.SessionID + "_lease_" + fmt.Sprintf("%d", time.Now().UTC().UnixNano()),
					SessionID:  item.SessionID,
					Type:       events.TypeSchedulerLeaseRecorded,
					ActorType:  events.ActorTypeScheduler,
					OccurredAt: time.Now().UTC(),
					ReasonCode: string(lease.Status),
					Payload: map[string]any{
						"owner_id":                  lease.OwnerID,
						"status":                    lease.Status,
						"ready_task_ids":            lease.ReadyTaskIDs,
						"workspace_refs":            lease.WorkspaceRefs,
						"pending_approval_task_ids": pending,
						"completed_task_ids":        lease.CompletedTaskIDs,
					},
				})
			}
		}
	}
	requests, err := s.queueStore.List(r.Context())
	if err == nil {
		for _, req := range requests {
			if req.SessionID != item.SessionID || req.Status != queue.StatusAwaitingApproval {
				continue
			}
			if approved {
				req.Status = queue.StatusPending
				req.Error = ""
			} else {
				req.Status = queue.StatusRejected
				req.Error = "task approval rejected"
			}
			_ = s.queueStore.Update(r.Context(), req)
		}
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleWorkspaceList(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && strings.TrimSuffix(r.URL.Path, "/") == "/workspaces" {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	items, err := s.listAllWorkspaces(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, WorkspaceListResponse{Items: items})
}

func (s *Server) handleWorkspaceShow(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/workspaces/")
	if rest == "cleanup" {
		s.handleWorkspaceCleanup(w, r)
		return
	}
	if strings.HasSuffix(rest, "/merge") {
		s.handleWorkspaceMerge(w, r, strings.TrimSuffix(rest, "/merge"))
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		http.Error(w, "workspace path must be /workspaces/{session}/{task}", http.StatusBadRequest)
		return
	}
	workspaceDir, err := s.workspaceRootForSession(r.Context(), parts[0])
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	item, err := workspacepkg.NewManager(workspaceDir, nil).Get(r.Context(), parts[0], parts[1])
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleWorkspaceMerge(w http.ResponseWriter, r *http.Request, rest string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		http.Error(w, "workspace path must be /workspaces/{session}/{task}/merge", http.StatusBadRequest)
		return
	}
	workspaceDir, err := s.workspaceRootForSession(r.Context(), parts[0])
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	manager := workspacepkg.NewManager(workspaceDir, preferredEventStore(s.workDir))
	item, err := manager.Get(r.Context(), parts[0], parts[1])
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err := manager.MergeBack(r.Context(), item); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	updated, err := manager.Get(r.Context(), parts[0], parts[1])
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleWorkspaceCleanup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := scheduler.ReclaimStaleWorkspaces(r.Context(), s.workDir); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	items, err := s.listAllWorkspaces(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, WorkspaceListResponse{Items: items})
}

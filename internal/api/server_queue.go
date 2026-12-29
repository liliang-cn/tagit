package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/events"
	"github.com/liliang-cn/tagit/internal/policy"
	"github.com/liliang-cn/tagit/internal/queue"
	"github.com/liliang-cn/tagit/internal/scheduler"
	"github.com/liliang-cn/tagit/internal/store"
	workspacepkg "github.com/liliang-cn/tagit/internal/workspace"
)

func (s *Server) handleQueueList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	items, err := s.queueStore.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, QueueListResponse{Items: items})
}

func (s *Server) handleQueueShow(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/queue/")
	if strings.HasSuffix(id, "/approve") {
		s.handleQueueApproval(w, r, strings.TrimSuffix(id, "/approve"), true)
		return
	}
	if strings.HasSuffix(id, "/cancel") {
		s.handleQueueCancel(w, r, strings.TrimSuffix(id, "/cancel"))
		return
	}
	if strings.HasSuffix(id, "/reject") {
		s.handleQueueApproval(w, r, strings.TrimSuffix(id, "/reject"), false)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	item, err := s.queueStore.Get(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleQueueCancel(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	if s.canceler != nil {
		item, err := s.canceler.CancelQueueJob(r.Context(), id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, item)
		return
	}

	req, err := s.queueStore.Get(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	workDir := s.workDir
	if err := syncWorkspaceMetadata(r.Context(), workDir); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	req.Status = queue.StatusCancelled
	req.Error = "cancelled by user"
	req.PolicyOverride = false
	req.PolicyOverrideActor = ""
	if err := s.queueStore.Update(r.Context(), req); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if req.SessionID != "" {
		_ = s.updateSessionStatus(r.Context(), workDir, req.SessionID, "cancelled")
		eventStore := preferredEventStore(workDir)
		_ = eventStore.AppendEvent(r.Context(), events.Record{
			ID:         "evt_" + req.ID + "_cancelled",
			SessionID:  req.SessionID,
			TaskID:     req.TaskID,
			Type:       events.TypeQueueCancelled,
			ActorType:  events.ActorTypeHuman,
			OccurredAt: time.Now().UTC(),
			ReasonCode: "manual_cancel",
			Payload: map[string]any{
				"job_id": req.ID,
			},
		})
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleQueueApproval(w http.ResponseWriter, r *http.Request, id string, approved bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	req, err := s.queueStore.Get(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	workDir := s.workDir
	if err := syncWorkspaceMetadata(r.Context(), workDir); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	actor := policy.OverrideActor()
	taskStore := preferredTaskStore(workDir)
	eventStore := preferredEventStore(workDir)
	if approved {
		if handled, queueReq, err := s.handleQueueTaskApproval(r.Context(), workDir, req, taskStore, eventStore, true); handled {
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, queueReq)
			return
		}
	} else {
		if handled, queueReq, err := s.handleQueueTaskApproval(r.Context(), workDir, req, taskStore, eventStore, false); handled {
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, queueReq)
			return
		}
	}
	if approved {
		req.PolicyOverride = true
		req.PolicyOverrideActor = actor
		req.Status = queue.StatusPending
		req.Error = ""
	} else {
		req.PolicyOverride = false
		req.PolicyOverrideActor = ""
		req.Status = queue.StatusRejected
		req.Error = "rejected by user"
	}
	if err := s.queueStore.Update(r.Context(), req); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if req.SessionID != "" {
		if approved {
			_ = s.updateSessionStatus(r.Context(), workDir, req.SessionID, "pending")
		} else {
			_ = s.updateSessionStatus(r.Context(), workDir, req.SessionID, "rejected")
		}
		eventStore := preferredEventStore(workDir)
		reason := "human_approved"
		if !approved {
			reason = "human_rejected"
		}
		_ = eventStore.AppendEvent(r.Context(), events.Record{
			ID:         "evt_" + req.ID + "_" + reason,
			SessionID:  req.SessionID,
			TaskID:     req.TaskID,
			Type:       events.TypePolicyDecisionRecorded,
			ActorType:  events.ActorTypeHuman,
			OccurredAt: time.Now().UTC(),
			ReasonCode: reason,
			Payload: map[string]any{
				"job_id":   req.ID,
				"approved": approved,
				"actor":    actor,
			},
		})
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleQueueTaskApproval(ctx context.Context, workDir string, req queue.Request, taskStore store.TaskStore, eventStore store.EventStore, approved bool) (bool, queue.Request, error) {
	if req.SessionID == "" {
		return false, req, nil
	}
	leaseStore, err := scheduler.NewLeaseStore(workDir)
	if err != nil {
		return false, req, nil
	}
	lease, err := leaseStore.Get(ctx, req.SessionID)
	if err != nil || len(lease.PendingApprovalTaskIDs) == 0 {
		return false, req, nil
	}
	lifecycle := scheduler.NewGraphLifecycle(taskStore, eventStore)
	for _, taskID := range lease.PendingApprovalTaskIDs {
		if approved {
			if err := lifecycle.ApproveTask(ctx, taskID); err != nil {
				return true, req, err
			}
		} else {
			if err := lifecycle.RejectTask(ctx, taskID); err != nil {
				return true, req, err
			}
		}
	}
	if err := leaseStore.UpdatePendingApprovalTaskIDs(ctx, req.SessionID, nil); err != nil {
		return true, req, err
	}
	reason := "human_approved"
	if !approved {
		reason = "human_rejected"
	}
	actor := policy.OverrideActor()
	_ = eventStore.AppendEvent(ctx, events.Record{
		ID:         "evt_" + req.ID + "_" + reason,
		SessionID:  req.SessionID,
		TaskID:     req.TaskID,
		Type:       events.TypePolicyDecisionRecorded,
		ActorType:  events.ActorTypeHuman,
		OccurredAt: time.Now().UTC(),
		ReasonCode: reason,
		Payload: map[string]any{
			"job_id":                    req.ID,
			"approved":                  approved,
			"actor":                     actor,
			"pending_approval_task_ids": lease.PendingApprovalTaskIDs,
		},
	})
	_ = eventStore.AppendEvent(ctx, events.Record{
		ID:         "evt_" + req.SessionID + "_lease_" + fmt.Sprintf("%d", time.Now().UTC().UnixNano()),
		SessionID:  req.SessionID,
		Type:       events.TypeSchedulerLeaseRecorded,
		ActorType:  events.ActorTypeScheduler,
		OccurredAt: time.Now().UTC(),
		ReasonCode: string(lease.Status),
		Payload: map[string]any{
			"owner_id":                  lease.OwnerID,
			"status":                    lease.Status,
			"ready_task_ids":            lease.ReadyTaskIDs,
			"workspace_refs":            lease.WorkspaceRefs,
			"pending_approval_task_ids": []string{},
			"completed_task_ids":        lease.CompletedTaskIDs,
		},
	})
	if approved {
		_ = s.updateSessionStatus(ctx, workDir, req.SessionID, "running")
	} else {
		_ = s.updateSessionStatus(ctx, workDir, req.SessionID, "rejected")
	}
	if approved {
		req.Status = queue.StatusPending
		req.Error = ""
	} else {
		req.Status = queue.StatusRejected
		req.Error = "task approval rejected"
	}
	req.PolicyOverride = false
	req.PolicyOverrideActor = ""
	if err := s.queueStore.Update(ctx, req); err != nil {
		return true, req, err
	}
	return true, req, nil
}

func (s *Server) handleQueueInspect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/queue-inspect/")
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	job, err := s.queueStore.Get(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	resp := QueueInspectResponse{Job: job, ApprovalResumeReady: true}
	rawInspect := r.URL.Query().Get("raw") == "1"

	if job.SessionID != "" {
		controlDir := s.workDir
		workspaceDir := job.WorkingDir
		var eventItems []events.Record
		if session, err := s.sessionStore.Get(r.Context(), job.SessionID); err == nil {
			resp.Session = &session
			if session.WorkingDir != "" {
				workspaceDir = session.WorkingDir
			}
		}
		if leaseStore, err := scheduler.NewLeaseStore(controlDir); err == nil {
			if lease, err := leaseStore.Get(r.Context(), job.SessionID); err == nil {
				resp.Lease = &lease
				resp.PendingApprovalTaskIDs = append(resp.PendingApprovalTaskIDs, lease.PendingApprovalTaskIDs...)
				resp.ApprovalResumeReady = len(lease.PendingApprovalTaskIDs) == 0
			}
		}
		taskStore := preferredTaskStore(controlDir)
		if items, err := taskStore.ListTasksBySession(r.Context(), job.SessionID); err == nil {
			resp.Tasks = items
		}
		eventStore := preferredEventStore(controlDir)
		if items, err := eventStore.ListEvents(r.Context(), store.EventFilter{SessionID: job.SessionID}); err == nil {
			eventItems = items
			resp.Events = items
			resp.Plans = summarizePlanActions(items)
		}
		artifactStore := preferredArtifactStore(controlDir)
		if items, err := artifactStore.List(r.Context(), job.SessionID); err == nil {
			resp.ArtifactCount = len(items)
			if rawInspect {
				resp.Artifacts = items
			}
			resp.Curia = summarizeCuriaArtifacts(controlDir, items)
			resp.Semantic = summarizeSemanticArtifacts(items)
			resp.RageReviews = summarizeRageReviewArtifacts(items)
		}
		resp.EventCount = len(resp.Events)
		if !rawInspect {
			resp.Events = nil
		}
		if workspaceDir != "" {
			if items, err := workspacepkg.NewManager(workspaceDir, nil).List(r.Context()); err == nil {
				for _, item := range items {
					if item.SessionID == job.SessionID {
						resp.Workspaces = append(resp.Workspaces, item)
					}
				}
			}
		}
		sessionStatus := string(job.Status)
		if resp.Session != nil && resp.Session.Status != "" {
			sessionStatus = resp.Session.Status
		}
		resp.Live = EnrichRuntimeLive(SummarizeRuntimeLive(sessionStatus, resp.Tasks, eventItems, resp.Workspaces, resp.Lease, job.UpdatedAt), job.StarterAgent, job.Delegates)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleQueueEventStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/queue-events/")
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	job, err := s.queueStore.Get(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if job.SessionID == "" {
		http.Error(w, "job has no session", http.StatusNotFound)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	workDir := s.workDir
	sessionID := job.SessionID
	seen := map[string]struct{}{}
	lastHeartbeat := time.Now()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			eventStore := preferredEventStore(workDir)
			items, err := eventStore.ListEvents(ctx, store.EventFilter{SessionID: sessionID})
			if err != nil {
				return
			}
			for _, item := range items {
				if _, ok := seen[item.ID]; ok {
					continue
				}
				seen[item.ID] = struct{}{}
				raw, err := json.Marshal(item)
				if err != nil {
					continue
				}
				fmt.Fprintf(w, "data: %s\n\n", raw)
			}
			if time.Since(lastHeartbeat) >= 15*time.Second {
				fmt.Fprintf(w, ": heartbeat\n\n")
				lastHeartbeat = time.Now()
			}
			flusher.Flush()
		}
	}
}

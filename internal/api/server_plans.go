package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/events"
	"github.com/liliang-cn/tagit/internal/plans"
	"github.com/liliang-cn/tagit/internal/policy"
	workspacepkg "github.com/liliang-cn/tagit/internal/workspace"
)

func (s *Server) handlePlanShow(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/plans/")
	if strings.HasSuffix(id, "/approve") {
		s.handlePlanDecision(w, r, strings.TrimSuffix(id, "/approve"), true)
		return
	}
	if strings.HasSuffix(id, "/reject") {
		s.handlePlanDecision(w, r, strings.TrimSuffix(id, "/reject"), false)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id == "" {
		http.Error(w, "missing artifact id", http.StatusBadRequest)
		return
	}
	controlDir := s.workDir
	service := plans.NewService(preferredArtifactStore(controlDir), workspacepkg.NewManager(controlDir, preferredEventStore(controlDir)), preferredEventStore(controlDir))
	envelope, _, err := service.Inspect(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, PlanInspectResponse{Artifact: envelope})
}

func (s *Server) handlePlanInbox(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	controlDir := s.workDir
	service := plans.NewService(preferredArtifactStore(controlDir), workspacepkg.NewManager(controlDir, preferredEventStore(controlDir)), preferredEventStore(controlDir))
	items, err := service.Inbox(r.Context(), r.URL.Query().Get("session"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out := make([]PlanInboxEntry, 0, len(items))
	for _, item := range items {
		out = append(out, PlanInboxEntry{
			ArtifactID:            item.ArtifactID,
			SessionID:             item.SessionID,
			TaskID:                item.TaskID,
			Goal:                  item.Goal,
			Status:                item.Status,
			HumanApprovalRequired: item.HumanApprovalRequired,
			ExpectedFiles:         item.ExpectedFiles,
			ForbiddenPaths:        item.ForbiddenPaths,
			LastEventType:         item.LastEventType,
			LastReason:            item.LastReason,
			LastOccurredAt:        item.LastOccurredAt,
			Violations:            item.Violations,
			Conflict:              item.Conflict,
			ConflictKind:          item.ConflictKind,
			ConflictDetail:        item.ConflictDetail,
			ConflictSummary:       item.ConflictSummary,
			ConflictPaths:         item.ConflictPaths,
			ConflictContext:       item.ConflictContext,
			RemediationHint:       item.RemediationHint,
			ResolutionOptions:     item.ResolutionOptions,
			ResolutionSteps:       item.ResolutionSteps,
		})
	}
	writeJSON(w, http.StatusOK, PlanInboxResponse{Items: out})
}

func (s *Server) handlePlanPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req PlanApplyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.ArtifactID == "" {
		http.Error(w, "artifact_id is required", http.StatusBadRequest)
		return
	}
	workspaceDir, err := s.workspaceRootForSession(r.Context(), req.SessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	controlDir := s.workDir
	service := plans.NewService(preferredArtifactStore(controlDir), workspacepkg.NewManager(workspaceDir, preferredEventStore(controlDir)), preferredEventStore(controlDir))
	result, err := service.Preview(r.Context(), req.SessionID, req.TaskID, req.ArtifactID)
	if err != nil {
		writePlanError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handlePlanDecision(w http.ResponseWriter, r *http.Request, artifactID string, approved bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if artifactID == "" {
		http.Error(w, "missing artifact id", http.StatusBadRequest)
		return
	}
	var req PlanDecisionRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Actor == "" {
		req.Actor = policy.OverrideActor()
	}
	controlDir := s.workDir
	service := plans.NewService(preferredArtifactStore(controlDir), workspacepkg.NewManager(controlDir, preferredEventStore(controlDir)), preferredEventStore(controlDir))
	var err error
	if approved {
		err = service.Approve(r.Context(), artifactID, req.Actor)
	} else {
		err = service.Reject(r.Context(), artifactID, req.Actor)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"artifact_id": artifactID,
		"approved":    approved,
		"actor":       req.Actor,
	})
}

func (s *Server) handlePlanApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req PlanApplyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.ArtifactID == "" {
		http.Error(w, "artifact_id is required", http.StatusBadRequest)
		return
	}
	if req.PolicyOverride && req.PolicyOverrideActor == "" {
		req.PolicyOverrideActor = policy.OverrideActor()
	}
	workspaceDir, err := s.workspaceRootForSession(r.Context(), req.SessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	controlDir := s.workDir
	service := plans.NewService(preferredArtifactStore(controlDir), workspacepkg.NewManager(workspaceDir, preferredEventStore(controlDir)), preferredEventStore(controlDir))
	result, err := service.Apply(r.Context(), req.SessionID, req.TaskID, req.ArtifactID, plans.ApplyOptions{
		DryRun:              req.DryRun,
		PolicyOverride:      req.PolicyOverride,
		PolicyOverrideActor: req.PolicyOverrideActor,
	})
	if err != nil {
		writePlanError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handlePlanRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req PlanApplyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.ArtifactID == "" {
		http.Error(w, "artifact_id is required", http.StatusBadRequest)
		return
	}
	workspaceDir, err := s.workspaceRootForSession(r.Context(), req.SessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	controlDir := s.workDir
	service := plans.NewService(preferredArtifactStore(controlDir), workspacepkg.NewManager(workspaceDir, preferredEventStore(controlDir)), preferredEventStore(controlDir))
	result, err := service.Rollback(r.Context(), req.SessionID, req.TaskID, req.ArtifactID)
	if err != nil {
		writePlanError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func writePlanError(w http.ResponseWriter, err error) {
	switch {
	case plans.IsApplyErrorKind(err, plans.ErrorKindApprovalRequired):
		http.Error(w, err.Error(), http.StatusConflict)
	case plans.IsApplyErrorKind(err, plans.ErrorKindOverrideForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case plans.IsApplyErrorKind(err, plans.ErrorKindValidation):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
	case plans.IsApplyErrorKind(err, plans.ErrorKindConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	case plans.IsApplyErrorKind(err, plans.ErrorKindCheckFailed):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func summarizePlanActions(items []events.Record) []PlanActionSummary {
	out := make([]PlanActionSummary, 0)
	for _, item := range items {
		switch item.Type {
		case events.TypePlanApplied, events.TypePlanRolledBack, events.TypePlanApplyRejected:
		default:
			continue
		}
		summary := PlanActionSummary{
			EventType:  string(item.Type),
			TaskID:     item.TaskID,
			Reason:     item.ReasonCode,
			OccurredAt: item.OccurredAt.Format(time.RFC3339),
		}
		if value, ok := item.Payload["artifact_id"].(string); ok {
			summary.ArtifactID = value
		}
		if values, ok := stringSlicePayload(item.Payload, "changed_paths"); ok {
			summary.ChangedPaths = values
		}
		if values, ok := stringSlicePayload(item.Payload, "violations"); ok {
			summary.Violations = values
		}
		if values, ok := stringSlicePayload(item.Payload, "required_checks"); ok {
			summary.RequiredChecks = values
		}
		if value, ok := item.Payload["conflict"].(bool); ok {
			summary.Conflict = value
		}
		if value, ok := item.Payload["conflict_detail"].(string); ok {
			summary.ConflictDetail = value
		}
		if values, ok := stringSlicePayload(item.Payload, "conflict_paths"); ok {
			summary.ConflictPaths = values
		}
		if items, ok := conflictContextPayload(item.Payload, "conflict_context"); ok {
			summary.ConflictContext = items
		}
		out = append(out, summary)
	}
	return out
}

func conflictContextPayload(payload map[string]any, key string) ([]workspacepkg.ConflictSnippet, bool) {
	if payload == nil {
		return nil, false
	}
	value, ok := payload[key]
	if !ok {
		return nil, false
	}
	switch typed := value.(type) {
	case []workspacepkg.ConflictSnippet:
		return append([]workspacepkg.ConflictSnippet(nil), typed...), true
	case []any:
		out := make([]workspacepkg.ConflictSnippet, 0, len(typed))
		for _, item := range typed {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			path, _ := entry["path"].(string)
			snippet, _ := entry["snippet"].(string)
			if path == "" && snippet == "" {
				continue
			}
			out = append(out, workspacepkg.ConflictSnippet{Path: path, Snippet: snippet})
		}
		return out, len(out) > 0
	default:
		return nil, false
	}
}

func stringSlicePayload(payload map[string]any, key string) ([]string, bool) {
	if payload == nil {
		return nil, false
	}
	value, ok := payload[key]
	if !ok {
		return nil, false
	}
	switch typed := value.(type) {
	case []string:
		return typed, true
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			text, ok := item.(string)
			if ok {
				out = append(out, text)
			}
		}
		return out, true
	default:
		return nil, false
	}
}

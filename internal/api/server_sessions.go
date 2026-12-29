package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/liliang-cn/tagit/internal/artifacts"
	"github.com/liliang-cn/tagit/internal/curia"
	"github.com/liliang-cn/tagit/internal/domain"
	"github.com/liliang-cn/tagit/internal/history"
	"github.com/liliang-cn/tagit/internal/scheduler"
	"github.com/liliang-cn/tagit/internal/store"
	workspacepkg "github.com/liliang-cn/tagit/internal/workspace"
)

func summarizeCuriaArtifacts(workDir string, items []domain.ArtifactEnvelope) *CuriaSummary {
	var latestDebate *artifacts.DebateLogPayload
	var latestDecision *artifacts.DecisionPackPayload
	for _, item := range items {
		switch item.Kind {
		case domain.ArtifactKindDebateLog:
			if payload, ok := artifacts.DebateLogFromEnvelope(item); ok {
				value := payload
				latestDebate = &value
			}
		case domain.ArtifactKindDecisionPack:
			if payload, ok := artifacts.DecisionPackFromEnvelope(item); ok {
				value := payload
				latestDecision = &value
			}
		}
	}
	if latestDebate == nil && latestDecision == nil {
		return nil
	}
	out := &CuriaSummary{}
	if latestDebate != nil {
		out.Dispute = latestDebate.DisputeDetected
		out.DisputeClass = latestDebate.DisputeClass
		out.ArbitrationStrategy = latestDebate.ArbitrationStrategy
		out.ArbitrationConfidence = latestDebate.ArbitrationConfidence
		out.ConsensusStrength = latestDebate.ConsensusStrength
		out.CriticalVeto = latestDebate.CriticalVeto
		out.TopScoreGap = latestDebate.TopScoreGap
		out.DisputeReasons = append([]string(nil), latestDebate.DisputeReasons...)
		out.EscalationReasons = append([]string(nil), latestDebate.EscalationReasons...)
		out.CompetingProposalIDs = append([]string(nil), latestDebate.CompetingProposalIDs...)
		for _, item := range latestDebate.Scoreboard {
			out.Scoreboard = append(out.Scoreboard, CuriaScoreSummary{
				ProposalID:    item.ProposalID,
				RawScore:      item.RawScore,
				WeightedScore: item.WeightedScore,
				VetoCount:     item.VetoCount,
				ReviewerCount: item.ReviewerCount,
			})
		}
	}
	if latestDecision != nil {
		out.WinningMode = latestDecision.WinningMode
		out.ArbitrationStrategy = latestDecision.ArbitrationStrategy
		out.ArbitrationConfidence = latestDecision.ArbitrationConfidence
		out.ConsensusStrength = latestDecision.ConsensusStrength
		out.Arbitrated = latestDecision.Arbitrated
		out.ArbitratorID = latestDecision.ArbitratorID
		out.SelectedProposalIDs = append([]string(nil), latestDecision.SelectedProposalIDs...)
		out.CompetingProposalIDs = append([]string(nil), latestDecision.CompetingProposalIDs...)
		out.ApprovalReason = latestDecision.ApprovalReason
		if len(out.EscalationReasons) == 0 {
			out.EscalationReasons = append([]string(nil), latestDecision.EscalationReasons...)
		}
		out.RiskFlags = append([]string(nil), latestDecision.RiskFlags...)
		out.ReviewQuestions = append([]string(nil), latestDecision.ReviewQuestions...)
		out.DissentSummary = append([]string(nil), latestDecision.DissentSummary...)
		out.CandidateSummaries = append([]artifacts.CuriaCandidateSummary(nil), latestDecision.CandidateSummaries...)
		out.ReviewerBreakdown = append([]artifacts.CuriaReviewContribution(nil), latestDecision.ReviewerBreakdown...)
		out.ReviewerWeights = summarizeCuriaReviewerWeights(workDir, latestDecision.ReviewerBreakdown)
		if len(out.Scoreboard) == 0 {
			for _, item := range latestDecision.Scoreboard {
				out.Scoreboard = append(out.Scoreboard, CuriaScoreSummary{
					ProposalID:    item.ProposalID,
					RawScore:      item.RawScore,
					WeightedScore: item.WeightedScore,
					VetoCount:     item.VetoCount,
					ReviewerCount: item.ReviewerCount,
				})
			}
		}
	}
	return out
}

func summarizeSemanticArtifacts(items []domain.ArtifactEnvelope) *SemanticSummary {
	var latest *artifacts.SemanticReportPayload
	var artifactID string
	for _, item := range items {
		if item.Kind != domain.ArtifactKindSemanticReport {
			continue
		}
		if payload, ok := artifacts.SemanticReportFromEnvelope(item); ok {
			value := payload
			latest = &value
			artifactID = item.ID
		}
	}
	if latest == nil {
		return nil
	}
	return &SemanticSummary{
		Intent:           latest.Intent,
		Risk:             latest.Risk,
		NeedsApproval:    latest.NeedsApproval,
		RecommendCuria:   latest.RecommendCuria,
		Summary:          latest.Summary,
		ClassifierAgent:  latest.ClassifierAgentID,
		SourceSignal:     latest.SourceSignal,
		SourceReason:     latest.SourceReason,
		SourceConfidence: latest.SourceConfidence,
		ArtifactID:       artifactID,
	}
}

func summarizeRageReviewArtifacts(items []domain.ArtifactEnvelope) []RageReviewSummary {
	out := make([]RageReviewSummary, 0)
	for _, item := range items {
		payload, ok := artifacts.RageReviewFromEnvelope(item)
		if !ok {
			continue
		}
		out = append(out, RageReviewSummary{
			ArtifactID: item.ID,
			Round:      payload.Round,
			Progress:   payload.Progress,
			Missing:    payload.Missing,
			Next:       payload.Next,
			Files:      payload.Files,
			Verify:     payload.Verify,
			PlanOnly:   payload.PlanOnly,
			Blockers:   payload.Blockers,
		})
	}
	return out
}

func summarizeCuriaReviewerWeights(workDir string, items []artifacts.CuriaReviewContribution) []CuriaReviewerSummary {
	if workDir == "" || len(items) == 0 {
		return nil
	}
	store := curia.NewReputationStore(workDir)
	if store == nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]CuriaReviewerSummary, 0, len(items))
	for _, item := range items {
		if item.ReviewerID == "" {
			continue
		}
		if _, ok := seen[item.ReviewerID]; ok {
			continue
		}
		seen[item.ReviewerID] = struct{}{}
		record, ok, err := store.Get(context.Background(), item.ReviewerID)
		if err != nil {
			continue
		}
		if ok {
			out = append(out, CuriaReviewerSummary{
				ReviewerID:       item.ReviewerID,
				EffectiveWeight:  record.EffectiveWeight,
				ReviewCount:      record.ReviewCount,
				AlignmentCount:   record.AlignmentCount,
				VetoCount:        record.VetoCount,
				ArbitrationCount: record.ArbitrationCount,
			})
			continue
		}
		out = append(out, CuriaReviewerSummary{
			ReviewerID:      item.ReviewerID,
			EffectiveWeight: store.EffectiveWeight(context.Background(), domain.AgentProfile{ID: item.ReviewerID}),
		})
	}
	return out
}

func (s *Server) handleSessionList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	items, err := s.sessionStore.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, SessionListResponse{Items: items})
}

func (s *Server) handleResultShow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/results/")
	if id == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}
	session, _, err := s.resolveSessionRecord(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if session.Status == "running" || session.Status == "pending" || session.Status == "awaiting_approval" {
		writeJSON(w, http.StatusOK, ResultShowResponse{
			Session: session,
			Pending: true,
			Message: fmt.Sprintf("result is not ready yet; session status is %s", session.Status),
		})
		return
	}
	artifactStore := preferredArtifactStore(s.workDir)
	items, err := artifactStore.List(r.Context(), session.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	envelope, err := resolveFinalAnswerEnvelope(r.Context(), artifactStore, session)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, ResultShowResponse{
		Session:     session,
		Artifact:    envelope,
		RageReviews: summarizeRageReviewArtifacts(items),
	})
}

func (s *Server) handleSessionShow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/sessions/")
	if id == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}
	item, _, err := s.resolveSessionRecord(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleSessionInspect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/session-inspect/")
	if id == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}
	session, inspectDir, err := s.resolveSessionRecord(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	resp := SessionInspectResponse{Session: session, ApprovalResumeReady: true}
	if leaseStore, err := scheduler.NewLeaseStore(s.workDir); err == nil {
		if lease, err := leaseStore.Get(r.Context(), id); err == nil {
			resp.Lease = &lease
			resp.PendingApprovalTaskIDs = append(resp.PendingApprovalTaskIDs, lease.PendingApprovalTaskIDs...)
			resp.ApprovalResumeReady = len(lease.PendingApprovalTaskIDs) == 0
		}
	}
	taskStore := preferredTaskStore(s.workDir)
	if items, err := taskStore.ListTasksBySession(r.Context(), id); err == nil {
		resp.Tasks = items
	}
	eventStore := preferredEventStore(s.workDir)
	if items, err := eventStore.ListEvents(r.Context(), store.EventFilter{SessionID: id}); err == nil {
		resp.Events = items
		resp.Plans = summarizePlanActions(items)
	}
	artifactStore := preferredArtifactStore(s.workDir)
	if items, err := artifactStore.List(r.Context(), id); err == nil {
		resp.Artifacts = items
		resp.Curia = summarizeCuriaArtifacts(s.workDir, items)
		resp.Semantic = summarizeSemanticArtifacts(items)
		resp.RageReviews = summarizeRageReviewArtifacts(items)
	}
	if inspectDir != "" {
		if items, err := workspacepkg.NewManager(inspectDir, nil).List(r.Context()); err == nil {
			for _, item := range items {
				if item.SessionID == id {
					resp.Workspaces = append(resp.Workspaces, item)
				}
			}
		}
	}
	resp.Live = EnrichRuntimeLive(SummarizeRuntimeLive(resp.Session.Status, resp.Tasks, resp.Events, resp.Workspaces, resp.Lease, resp.Session.UpdatedAt), resp.Session.Starter, resp.Session.Delegates)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) resolveSessionRecord(ctx context.Context, sessionID string) (history.SessionRecord, string, error) {
	if session, err := s.sessionStore.Get(ctx, sessionID); err == nil {
		inspectDir := s.workDir
		if session.WorkingDir != "" {
			inspectDir = session.WorkingDir
		}
		return session, inspectDir, nil
	}
	items, err := s.queueStore.List(ctx)
	if err != nil {
		return history.SessionRecord{}, "", err
	}
	for _, item := range items {
		if item.SessionID != sessionID || item.WorkingDir == "" {
			continue
		}
		store := preferredHistoryStore(item.WorkingDir)
		session, err := store.Get(ctx, sessionID)
		if err == nil {
			return session, item.WorkingDir, nil
		}
	}
	return history.SessionRecord{}, "", fmt.Errorf("session %s not found", sessionID)
}

func (s *Server) workspaceRootForSession(ctx context.Context, sessionID string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return "", fmt.Errorf("session id is required")
	}
	session, workspaceDir, err := s.resolveSessionRecord(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(session.WorkingDir) != "" {
		return session.WorkingDir, nil
	}
	if strings.TrimSpace(workspaceDir) != "" && workspaceDir != s.workDir {
		return workspaceDir, nil
	}
	return "", fmt.Errorf("session %s has no workspace root", sessionID)
}

func (s *Server) listAllWorkspaces(ctx context.Context) ([]workspacepkg.Prepared, error) {
	sessionStore := s.sessionStore
	if sessionStore == nil {
		sessionStore = preferredHistoryStore(s.workDir)
	}
	sessions, err := sessionStore.List(ctx)
	if err != nil {
		return nil, err
	}
	roots := make([]string, 0)
	seen := make(map[string]struct{})
	for _, session := range sessions {
		root := strings.TrimSpace(session.WorkingDir)
		if root == "" {
			continue
		}
		if _, ok := seen[root]; ok {
			continue
		}
		seen[root] = struct{}{}
		roots = append(roots, root)
	}
	items := make([]workspacepkg.Prepared, 0)
	for _, root := range roots {
		found, err := workspacepkg.NewManager(root, nil).List(ctx)
		if err != nil {
			return nil, err
		}
		items = append(items, found...)
	}
	return items, nil
}

func resolveFinalAnswerEnvelope(ctx context.Context, artifactStore artifacts.Backend, session history.SessionRecord) (domain.ArtifactEnvelope, error) {
	if session.FinalArtifactID != "" {
		return artifactStore.Get(ctx, session.FinalArtifactID)
	}
	items, err := artifactStore.List(ctx, session.ID)
	if err != nil {
		return domain.ArtifactEnvelope{}, err
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == domain.ArtifactKindFinalAnswer {
			return items[i], nil
		}
	}
	if len(items) == 0 {
		return domain.ArtifactEnvelope{}, fmt.Errorf("session %s has no final answer", session.ID)
	}
	return artifacts.NewService().BuildFinalAnswer(ctx, artifacts.BuildFinalAnswerRequest{
		SessionID:    session.ID,
		TaskID:       session.TaskID,
		RunID:        session.TaskID,
		Status:       session.Status,
		Prompt:       session.Prompt,
		StarterAgent: session.Starter,
		Artifacts:    items,
	})
}

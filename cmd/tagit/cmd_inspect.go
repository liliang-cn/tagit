package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/agents"
	"github.com/liliang-cn/tagit/internal/api"
	"github.com/liliang-cn/tagit/internal/artifacts"
	"github.com/liliang-cn/tagit/internal/curia"
	"github.com/liliang-cn/tagit/internal/domain"
	"github.com/liliang-cn/tagit/internal/events"
	"github.com/liliang-cn/tagit/internal/history"
	"github.com/liliang-cn/tagit/internal/plans"
	"github.com/liliang-cn/tagit/internal/policy"
	"github.com/liliang-cn/tagit/internal/queue"
	"github.com/liliang-cn/tagit/internal/replay"
	"github.com/liliang-cn/tagit/internal/scheduler"
	storepkg "github.com/liliang-cn/tagit/internal/store"
	"github.com/liliang-cn/tagit/internal/tagitpath"
	workspacepkg "github.com/liliang-cn/tagit/internal/workspace"
)

func runDebug(ctx context.Context, registry *agents.Registry, args []string) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		printTopicUsage("debug")
		return nil
	}
	if strings.TrimSpace(args[0]) == "help" {
		return fmt.Errorf(`"tagit debug help" has been removed; use "tagit debug --help" or "tagit debug <topic> --help"`)
	}
	switch args[0] {
	case "agent", "agents":
		return runAgents(ctx, registry, args[1:])
	case "artifact", "artifacts":
		return runArtifacts(ctx, args[1:])
	case "curia":
		return runCuria(ctx, args[1:])
	case "event", "events":
		return runEvents(ctx, args[1:])
	case "graph":
		return runGraph(ctx, registry, args[1:])
	case "plan", "plans":
		return runPlans(ctx, args[1:])
	case "policy":
		return runPolicy(ctx, args[1:])
	case "replay":
		return runReplay(ctx, args[1:])
	case "recover":
		return runRecover(ctx, args[1:])
	case "session", "sessions":
		return runSessions(ctx, args[1:])
	case "task", "tasks":
		return runTasks(ctx, args[1:])
	case "workspace", "workspaces":
		return runWorkspaces(ctx, args[1:])
	default:
		return fmt.Errorf("unknown debug topic %q", args[0])
	}
}

func runCuria(ctx context.Context, args []string) error {
	if len(args) > 0 && isHelpArg(args[0]) {
		printTopicUsage("curia")
		return nil
	}
	if len(args) == 0 || args[0] != "reputation" {
		return fmt.Errorf("unknown curia subcommand")
	}
	reviewerID := ""
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--reviewer":
			i++
			if i >= len(args) {
				return fmt.Errorf("--reviewer requires a value")
			}
			reviewerID = args[i]
		case strings.HasPrefix(args[i], "--reviewer="):
			reviewerID = strings.TrimPrefix(args[i], "--reviewer=")
		default:
			return fmt.Errorf("unknown curia reputation argument %q", args[i])
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	client := api.NewClient(wd)
	var items []curia.ReputationRecord
	if client.Available() {
		items, err = client.CuriaReputation(ctx, reviewerID)
		if err != nil {
			return err
		}
	} else {
		store := curia.NewReputationStore(tagitpath.HomeDir())
		items, err = store.List(ctx)
		if err != nil {
			return err
		}
		if reviewerID != "" {
			filtered := make([]curia.ReputationRecord, 0, 1)
			for _, item := range items {
				if item.AgentID == reviewerID {
					filtered = append(filtered, item)
				}
			}
			items = filtered
		}
	}
	raw, err := json.MarshalIndent(api.CuriaReputationResponse{Items: items}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal curia reputation: %w", err)
	}
	fmt.Println(string(raw))
	return nil
}

func runResults(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("result", args); handled {
		return err
	}
	if len(args) < 2 || args[0] != "show" {
		return fmt.Errorf("usage: tagit result show <session_id>")
	}
	sessionID := args[1]
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	client := api.NewClient(wd)
	if client.Available() {
		resp, err := client.ResultShow(ctx, sessionID)
		if err == nil {
			return printResultShow(resp)
		}
	}
	sessionStore := preferredHistoryStore(wd)
	session, err := sessionStore.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	if session.Status == "running" || session.Status == "pending" || session.Status == "awaiting_approval" {
		return printResultShow(api.ResultShowResponse{
			Session: session,
			Pending: true,
			Message: fmt.Sprintf("result is not ready yet; session status is %s", session.Status),
		})
	}
	inspectDir := wd
	if strings.TrimSpace(session.WorkingDir) != "" {
		inspectDir = session.WorkingDir
	}
	artifact, err := resolveFinalAnswerEnvelopeLocal(ctx, preferredArtifactStore(inspectDir), session)
	if err != nil {
		return err
	}
	items, err := preferredArtifactStore(inspectDir).List(ctx, session.ID)
	if err != nil {
		return err
	}
	return printResultShow(api.ResultShowResponse{
		Session:     session,
		Artifact:    artifact,
		RageReviews: summarizeRageReviewArtifactsCLI(items),
	})
}

func printResultShow(resp api.ResultShowResponse) error {
	if resp.Pending {
		fmt.Printf("session=%s\n", resp.Session.ID)
		fmt.Printf("status=%s\n", resp.Session.Status)
		fmt.Println("pending=true")
		if resp.Message != "" {
			fmt.Printf("message=%s\n", resp.Message)
		}
		return nil
	}
	payload, ok := artifacts.FinalAnswerFromEnvelope(resp.Artifact)
	if !ok {
		raw, err := json.MarshalIndent(resp, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal result: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Printf("session=%s\n", resp.Session.ID)
	fmt.Printf("status=%s\n", resp.Session.Status)
	fmt.Printf("outcome=%s\n", payload.OutcomeType)
	fmt.Printf("summary=%s\n", payload.Summary)
	if payload.Answer != "" {
		fmt.Printf("\n%s\n", payload.Answer)
	}
	if len(payload.ChangedFiles) > 0 {
		fmt.Println("\nchanged_files:")
		for _, item := range payload.ChangedFiles {
			fmt.Printf("- %s\n", item)
		}
	}
	if payload.ApprovalRequired {
		fmt.Println("\napproval_required=true")
	}
	if len(payload.NextActions) > 0 {
		fmt.Println("\nnext_actions:")
		for _, item := range payload.NextActions {
			fmt.Printf("- %s\n", item)
		}
	}
	if len(resp.RageReviews) > 0 {
		fmt.Println("\nrage_reviews:")
		for _, item := range resp.RageReviews {
			fmt.Printf("- round=%d progress=%s\n", item.Round, item.Progress)
			if item.Missing != "" {
				fmt.Printf("  missing=%s\n", item.Missing)
			}
			if item.Next != "" {
				fmt.Printf("  next=%s\n", item.Next)
			}
			if item.Files != "" {
				fmt.Printf("  files=%s\n", item.Files)
			}
			if item.Verify != "" {
				fmt.Printf("  verify=%s\n", item.Verify)
			}
			if item.PlanOnly != "" {
				fmt.Printf("  plan_only=%s\n", item.PlanOnly)
			}
			if item.Blockers != "" {
				fmt.Printf("  blockers=%s\n", item.Blockers)
			}
		}
	}
	fmt.Printf("\nartifact=%s\n", resp.Artifact.ID)
	return nil
}

func runArtifacts(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("artifact", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	store := preferredArtifactStore(wd)
	client := api.NewClient(wd)

	if client.Available() && (len(args) == 0 || args[0] == "list") {
		sessionID := ""
		kindFilter := ""
		if len(args) > 2 && args[1] == "--session" {
			sessionID = args[2]
		}
		if len(args) > 2 && args[1] == "--kind" {
			kindFilter = args[2]
		}
		if len(args) > 4 && args[3] == "--kind" {
			kindFilter = args[4]
		}
		envelopes, err := client.ArtifactList(ctx, sessionID)
		if err != nil {
			return err
		}
		envelopes = filterArtifactsByKind(envelopes, kindFilter)
		fmt.Println("ID\tKIND\tSESSION\tTASK\tPRODUCER\tCREATED")
		for _, envelope := range envelopes {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\n",
				envelope.ID,
				envelope.Kind,
				envelope.SessionID,
				envelope.TaskID,
				envelope.Producer.AgentID,
				envelope.CreatedAt.Format("2006-01-02T15:04:05Z"),
			)
		}
		return nil
	}

	if len(args) == 0 || args[0] == "list" {
		sessionID := ""
		kindFilter := ""
		if len(args) > 2 && args[1] == "--session" {
			sessionID = args[2]
		}
		if len(args) > 2 && args[1] == "--kind" {
			kindFilter = args[2]
		}
		if len(args) > 4 && args[3] == "--kind" {
			kindFilter = args[4]
		}
		envelopes, err := store.List(ctx, sessionID)
		if err != nil {
			return err
		}
		envelopes = filterArtifactsByKind(envelopes, kindFilter)
		fmt.Println("ID\tKIND\tSESSION\tTASK\tPRODUCER\tCREATED")
		for _, envelope := range envelopes {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\n",
				envelope.ID,
				envelope.Kind,
				envelope.SessionID,
				envelope.TaskID,
				envelope.Producer.AgentID,
				envelope.CreatedAt.Format("2006-01-02T15:04:05Z"),
			)
		}
		return nil
	}

	if client.Available() && len(args) > 1 && args[0] == "show" {
		envelope, err := client.ArtifactGet(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(envelope, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal artifact: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if args[0] == "show" {
		if len(args) < 2 {
			return fmt.Errorf("tagit artifacts show requires an artifact id")
		}
		envelope, err := store.Get(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(envelope, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal artifact: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	return fmt.Errorf("unknown artifacts subcommand %q", args[0])
}

func resolveFinalAnswerEnvelopeLocal(ctx context.Context, artifactStore artifacts.Backend, session history.SessionRecord) (domain.ArtifactEnvelope, error) {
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

func runSessions(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("session", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	store := preferredHistoryStore(wd)
	client := api.NewClient(wd)

	if client.Available() && (len(args) == 0 || args[0] == "list") {
		records, err := client.SessionList(ctx)
		if err != nil {
			return err
		}
		fmt.Println("ID\tTASK\tSTARTER\tSTATUS\tCREATED")
		for _, record := range records {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\n",
				record.ID,
				record.TaskID,
				record.Starter,
				record.Status,
				record.CreatedAt.Format("2006-01-02T15:04:05Z"),
			)
		}
		return nil
	}

	if client.Available() && len(args) > 1 && args[0] == "show" {
		record, err := client.SessionGet(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal session: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if client.Available() && len(args) > 1 && args[0] == "inspect" {
		record, err := client.SessionInspect(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal session inspect: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if client.Available() && len(args) > 1 && args[0] == "curia" {
		record, err := client.SessionInspect(ctx, args[1])
		if err != nil {
			return err
		}
		printCuriaSummary(record)
		return nil
	}

	if len(args) == 0 || args[0] == "list" {
		records, err := store.List(ctx)
		if err != nil {
			return err
		}
		fmt.Println("ID\tTASK\tSTARTER\tSTATUS\tCREATED")
		for _, record := range records {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\n",
				record.ID,
				record.TaskID,
				record.Starter,
				record.Status,
				record.CreatedAt.Format("2006-01-02T15:04:05Z"),
			)
		}
		return nil
	}

	if args[0] == "show" {
		if len(args) < 2 {
			return fmt.Errorf("tagit sessions show requires a session id")
		}
		record, err := store.Get(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(record, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal session: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if args[0] == "inspect" {
		if len(args) < 2 {
			return fmt.Errorf("tagit sessions inspect requires a session id")
		}
		record, err := store.Get(ctx, args[1])
		if err != nil {
			return err
		}
		controlDir := tagitpath.HomeDir()
		workspaceDir := record.WorkingDir
		resp := api.SessionInspectResponse{Session: record, ApprovalResumeReady: true}
		if leaseStore, err := scheduler.NewLeaseStore(controlDir); err == nil {
			if lease, err := leaseStore.Get(ctx, args[1]); err == nil {
				resp.Lease = &lease
				resp.PendingApprovalTaskIDs = append(resp.PendingApprovalTaskIDs, lease.PendingApprovalTaskIDs...)
				resp.ApprovalResumeReady = len(lease.PendingApprovalTaskIDs) == 0
			}
		}
		taskStore := preferredTaskStore(controlDir)
		if items, err := taskStore.ListTasksBySession(ctx, args[1]); err == nil {
			resp.Tasks = items
		}
		eventStore := preferredEventStore(controlDir)
		if items, err := eventStore.ListEvents(ctx, storepkg.EventFilter{SessionID: args[1]}); err == nil {
			resp.Events = items
			resp.Plans = summarizePlanActions(items)
		}
		artifactStore := preferredArtifactStore(controlDir)
		if items, err := artifactStore.List(ctx, args[1]); err == nil {
			resp.Artifacts = items
			resp.Curia = summarizeCuriaArtifactsCLI(controlDir, items)
			resp.Semantic = summarizeSemanticArtifactsCLI(items)
			resp.RageReviews = summarizeRageReviewArtifactsCLI(items)
		}
		if workspaceDir != "" {
			manager := workspacepkg.NewManager(workspaceDir, nil)
			if items, err := manager.List(ctx); err == nil {
				for _, item := range items {
					if item.SessionID == args[1] {
						resp.Workspaces = append(resp.Workspaces, item)
					}
				}
			}
		}
		resp.Live = api.EnrichRuntimeLive(api.SummarizeRuntimeLive(resp.Session.Status, resp.Tasks, resp.Events, resp.Workspaces, resp.Lease, resp.Session.UpdatedAt), resp.Session.Starter, resp.Session.Delegates)
		raw, err := json.MarshalIndent(resp, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal session inspect: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if args[0] == "curia" {
		if len(args) < 2 {
			return fmt.Errorf("tagit sessions curia requires a session id")
		}
		record, err := store.Get(ctx, args[1])
		if err != nil {
			return err
		}
		controlDir := tagitpath.HomeDir()
		workspaceDir := record.WorkingDir
		resp := api.SessionInspectResponse{Session: record, ApprovalResumeReady: true}
		if leaseStore, err := scheduler.NewLeaseStore(controlDir); err == nil {
			if lease, err := leaseStore.Get(ctx, args[1]); err == nil {
				resp.Lease = &lease
				resp.PendingApprovalTaskIDs = append(resp.PendingApprovalTaskIDs, lease.PendingApprovalTaskIDs...)
				resp.ApprovalResumeReady = len(lease.PendingApprovalTaskIDs) == 0
			}
		}
		taskStore := preferredTaskStore(controlDir)
		if items, err := taskStore.ListTasksBySession(ctx, args[1]); err == nil {
			resp.Tasks = items
		}
		eventStore := preferredEventStore(controlDir)
		if items, err := eventStore.ListEvents(ctx, storepkg.EventFilter{SessionID: args[1]}); err == nil {
			resp.Events = items
			resp.Plans = summarizePlanActions(items)
		}
		artifactStore := preferredArtifactStore(controlDir)
		if items, err := artifactStore.List(ctx, args[1]); err == nil {
			resp.Artifacts = items
			resp.Curia = summarizeCuriaArtifactsCLI(controlDir, items)
			resp.Semantic = summarizeSemanticArtifactsCLI(items)
			resp.RageReviews = summarizeRageReviewArtifactsCLI(items)
		}
		if workspaceDir != "" {
			manager := workspacepkg.NewManager(workspaceDir, nil)
			if items, err := manager.List(ctx); err == nil {
				for _, item := range items {
					if item.SessionID == args[1] {
						resp.Workspaces = append(resp.Workspaces, item)
					}
				}
			}
		}
		resp.Live = api.EnrichRuntimeLive(api.SummarizeRuntimeLive(resp.Session.Status, resp.Tasks, resp.Events, resp.Workspaces, resp.Lease, resp.Session.UpdatedAt), resp.Session.Starter, resp.Session.Delegates)
		printCuriaSummary(resp)
		return nil
	}

	return fmt.Errorf("unknown sessions subcommand %q", args[0])
}

func filterArtifactsByKind(envelopes []domain.ArtifactEnvelope, kind string) []domain.ArtifactEnvelope {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return envelopes
	}
	out := make([]domain.ArtifactEnvelope, 0, len(envelopes))
	for _, envelope := range envelopes {
		if string(envelope.Kind) == kind {
			out = append(out, envelope)
		}
	}
	return out
}

func printCuriaSummary(resp api.SessionInspectResponse) {
	counts := map[domain.ArtifactKind]int{}
	var latestDebate *artifacts.DebateLogPayload
	var latestDecision *artifacts.DecisionPackPayload
	for _, artifact := range resp.Artifacts {
		counts[artifact.Kind]++
		switch artifact.Kind {
		case domain.ArtifactKindDebateLog:
			if payload, ok := artifacts.DebateLogFromEnvelope(artifact); ok {
				item := payload
				latestDebate = &item
			}
		case domain.ArtifactKindDecisionPack:
			if payload, ok := artifacts.DecisionPackFromEnvelope(artifact); ok {
				item := payload
				latestDecision = &item
			}
		}
	}
	fmt.Printf("session=%s\n", resp.Session.ID)
	fmt.Printf("status=%s\n", resp.Session.Status)
	fmt.Printf("approval_resume_ready=%t\n", resp.ApprovalResumeReady)
	fmt.Printf("tasks=%d\n", len(resp.Tasks))
	fmt.Printf("workspaces=%d\n", len(resp.Workspaces))
	fmt.Printf("proposals=%d\n", counts[domain.ArtifactKindProposal])
	fmt.Printf("ballots=%d\n", counts[domain.ArtifactKindBallot])
	fmt.Printf("debate_logs=%d\n", counts[domain.ArtifactKindDebateLog])
	fmt.Printf("decision_packs=%d\n", counts[domain.ArtifactKindDecisionPack])
	fmt.Printf("execution_plans=%d\n", counts[domain.ArtifactKindExecutionPlan])
	for _, artifact := range resp.Artifacts {
		switch artifact.Kind {
		case domain.ArtifactKindDecisionPack, domain.ArtifactKindExecutionPlan:
			fmt.Printf("%s=%s\n", artifact.Kind, artifact.ID)
		}
	}
	if latestDebate != nil {
		fmt.Printf("curia_dispute=%t\n", latestDebate.DisputeDetected)
		if latestDebate.DisputeClass != "" {
			fmt.Printf("curia_dispute_class=%s\n", latestDebate.DisputeClass)
		}
		if latestDebate.ArbitrationStrategy != "" {
			fmt.Printf("curia_arbitration_strategy=%s\n", latestDebate.ArbitrationStrategy)
		}
		if latestDebate.ArbitrationConfidence != "" {
			fmt.Printf("curia_arbitration_confidence=%s\n", latestDebate.ArbitrationConfidence)
		}
		if latestDebate.ConsensusStrength != "" {
			fmt.Printf("curia_consensus_strength=%s\n", latestDebate.ConsensusStrength)
		}
		fmt.Printf("curia_critical_veto=%t\n", latestDebate.CriticalVeto)
		fmt.Printf("curia_top_score_gap=%d\n", latestDebate.TopScoreGap)
		if len(latestDebate.DisputeReasons) > 0 {
			fmt.Printf("curia_dispute_reasons=%s\n", strings.Join(latestDebate.DisputeReasons, " | "))
		}
		if len(latestDebate.EscalationReasons) > 0 {
			fmt.Printf("curia_escalation_reasons=%s\n", strings.Join(latestDebate.EscalationReasons, " | "))
		}
		if len(latestDebate.CompetingProposalIDs) > 0 {
			fmt.Printf("curia_competing=%s\n", strings.Join(latestDebate.CompetingProposalIDs, ","))
		}
		for _, item := range latestDebate.Scoreboard {
			fmt.Printf("scoreboard[%s]=raw:%d weighted:%d veto:%d reviewers:%d\n", item.ProposalID, item.RawScore, item.WeightedScore, item.VetoCount, item.ReviewerCount)
		}
	}
	if latestDecision != nil {
		fmt.Printf("curia_winning_mode=%s\n", latestDecision.WinningMode)
		if latestDecision.ArbitrationStrategy != "" {
			fmt.Printf("curia_arbitration_strategy=%s\n", latestDecision.ArbitrationStrategy)
		}
		if latestDecision.ArbitrationConfidence != "" {
			fmt.Printf("curia_arbitration_confidence=%s\n", latestDecision.ArbitrationConfidence)
		}
		if latestDecision.ConsensusStrength != "" {
			fmt.Printf("curia_consensus_strength=%s\n", latestDecision.ConsensusStrength)
		}
		if latestDecision.Arbitrated {
			fmt.Printf("curia_arbitrated=true\n")
		}
		if latestDecision.ArbitratorID != "" {
			fmt.Printf("curia_arbitrator=%s\n", latestDecision.ArbitratorID)
		}
		if len(latestDecision.SelectedProposalIDs) > 0 {
			fmt.Printf("curia_selected=%s\n", strings.Join(latestDecision.SelectedProposalIDs, ","))
		}
		if len(latestDecision.CompetingProposalIDs) > 0 {
			fmt.Printf("curia_competing=%s\n", strings.Join(latestDecision.CompetingProposalIDs, ","))
		}
		if latestDecision.ApprovalReason != "" {
			fmt.Printf("curia_approval_reason=%s\n", latestDecision.ApprovalReason)
		}
		if len(latestDecision.EscalationReasons) > 0 {
			fmt.Printf("curia_escalation_reasons=%s\n", strings.Join(latestDecision.EscalationReasons, " | "))
		}
		if len(latestDecision.RiskFlags) > 0 {
			fmt.Printf("curia_risk_flags=%s\n", strings.Join(latestDecision.RiskFlags, " | "))
		}
		if len(latestDecision.ReviewQuestions) > 0 {
			fmt.Printf("curia_review_questions=%s\n", strings.Join(latestDecision.ReviewQuestions, " | "))
		}
		if len(latestDecision.DissentSummary) > 0 {
			fmt.Printf("curia_dissent=%s\n", strings.Join(latestDecision.DissentSummary, " | "))
		}
		for _, item := range latestDecision.CandidateSummaries {
			fmt.Printf("candidate[%s]=weighted:%d raw:%d veto:%d summary:%s\n", item.ProposalID, item.WeightedScore, item.RawScore, item.VetoCount, item.Summary)
		}
		for _, item := range latestDecision.ReviewerBreakdown {
			fmt.Printf("reviewer[%s]=proposal:%s raw:%d weight:%d weighted:%d veto:%t\n", item.ReviewerID, item.TargetProposalID, item.RawScore, item.ReviewerWeight, item.WeightedScore, item.Veto)
		}
		weights := []api.CuriaReviewerSummary(nil)
		if resp.Curia != nil {
			weights = resp.Curia.ReviewerWeights
		}
		for _, item := range weights {
			fmt.Printf("reputation[%s]=weight:%d reviews:%d aligned:%d vetoes:%d arbitrations:%d\n", item.ReviewerID, item.EffectiveWeight, item.ReviewCount, item.AlignmentCount, item.VetoCount, item.ArbitrationCount)
		}
	}
}

func summarizeCuriaArtifactsCLI(workDir string, items []domain.ArtifactEnvelope) *api.CuriaSummary {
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
	out := &api.CuriaSummary{}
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
			out.Scoreboard = append(out.Scoreboard, api.CuriaScoreSummary{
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
		out.ReviewerWeights = summarizeCuriaReviewerWeightsCLI(workDir, latestDecision.ReviewerBreakdown)
		if len(out.Scoreboard) == 0 {
			for _, item := range latestDecision.Scoreboard {
				out.Scoreboard = append(out.Scoreboard, api.CuriaScoreSummary{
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

func summarizeSemanticArtifactsCLI(items []domain.ArtifactEnvelope) *api.SemanticSummary {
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
	return &api.SemanticSummary{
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

func summarizeCuriaReviewerWeightsCLI(workDir string, items []artifacts.CuriaReviewContribution) []api.CuriaReviewerSummary {
	if workDir == "" || len(items) == 0 {
		return nil
	}
	store := curia.NewReputationStore(tagitpath.HomeDir())
	if store == nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]api.CuriaReviewerSummary, 0, len(items))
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
			out = append(out, api.CuriaReviewerSummary{
				ReviewerID:       item.ReviewerID,
				EffectiveWeight:  record.EffectiveWeight,
				ReviewCount:      record.ReviewCount,
				AlignmentCount:   record.AlignmentCount,
				VetoCount:        record.VetoCount,
				ArbitrationCount: record.ArbitrationCount,
			})
			continue
		}
		out = append(out, api.CuriaReviewerSummary{
			ReviewerID:      item.ReviewerID,
			EffectiveWeight: store.EffectiveWeight(context.Background(), domain.AgentProfile{ID: item.ReviewerID}),
		})
	}
	return out
}

func summarizePlanActions(items []events.Record) []api.PlanActionSummary {
	out := make([]api.PlanActionSummary, 0)
	for _, item := range items {
		switch item.Type {
		case events.TypePlanApplied, events.TypePlanRolledBack, events.TypePlanApplyRejected:
		default:
			continue
		}
		summary := api.PlanActionSummary{
			EventType:  string(item.Type),
			TaskID:     item.TaskID,
			Reason:     item.ReasonCode,
			OccurredAt: item.OccurredAt.Format(time.RFC3339),
		}
		if value, ok := item.Payload["artifact_id"].(string); ok {
			summary.ArtifactID = value
		}
		if values, ok := payloadStrings(item.Payload, "changed_paths"); ok {
			summary.ChangedPaths = values
		}
		if values, ok := payloadStrings(item.Payload, "violations"); ok {
			summary.Violations = values
		}
		if values, ok := payloadStrings(item.Payload, "required_checks"); ok {
			summary.RequiredChecks = values
		}
		if value, ok := item.Payload["conflict"].(bool); ok {
			summary.Conflict = value
		}
		if value, ok := item.Payload["conflict_detail"].(string); ok {
			summary.ConflictDetail = value
		}
		if values, ok := payloadStrings(item.Payload, "conflict_paths"); ok {
			summary.ConflictPaths = values
		}
		if items, ok := payloadConflictContext(item.Payload, "conflict_context"); ok {
			summary.ConflictContext = items
		}
		out = append(out, summary)
	}
	return out
}

func payloadStrings(payload map[string]any, key string) ([]string, bool) {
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

func payloadConflictContext(payload map[string]any, key string) ([]workspacepkg.ConflictSnippet, bool) {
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

func printPlanInbox(items []api.PlanInboxEntry) error {
	fmt.Println("ARTIFACT\tSESSION\tTASK\tSTATUS\tAPPROVAL\tLAST\tDETAIL")
	for _, item := range items {
		detail := item.LastReason
		if item.ConflictDetail != "" {
			detail = item.ConflictDetail
		} else if item.ConflictSummary != "" {
			detail = item.ConflictSummary
		} else if item.RemediationHint != "" {
			detail = item.RemediationHint
		} else if len(item.Violations) > 0 {
			detail = item.Violations[0]
		}
		if item.ConflictKind != "" {
			detail = item.ConflictKind + ": " + detail
		}
		fmt.Printf(
			"%s\t%s\t%s\t%s\t%t\t%s\t%s\n",
			item.ArtifactID,
			item.SessionID,
			item.TaskID,
			item.Status,
			item.HumanApprovalRequired,
			item.LastEventType,
			detail,
		)
	}
	return nil
}

func listControlPlaneWorkspaces(ctx context.Context, sessionStore history.Backend) ([]workspacepkg.Prepared, error) {
	if sessionStore == nil {
		return nil, nil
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
		manager := workspacepkg.NewManager(root, nil)
		records, err := manager.List(ctx)
		if err != nil {
			continue
		}
		items = append(items, records...)
	}
	return items, nil
}

func runReplay(ctx context.Context, args []string) error {
	if handled, err := handleTopicHelp("replay", args); handled {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("tagit replay requires a session id")
	}

	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	client := api.NewClient(wd)
	eventStore := preferredEventStore(wd)

	var snapshot replay.SessionSnapshot
	if client.Available() {
		items, err := client.EventList(ctx, args[0], "", "")
		if err != nil {
			return err
		}
		snapshot = replay.RebuildSessionSnapshot(args[0], items)
	} else {
		snapshot, err = replay.NewService(eventStore).ReplaySession(ctx, args[0])
		if err != nil {
			return err
		}
	}

	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal replay snapshot: %w", err)
	}
	fmt.Println(string(raw))
	return nil
}

func runRecover(ctx context.Context, args []string) error {
	if handled, err := handleTopicHelp("recover", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	client := api.NewClient(wd)
	var items []scheduler.RecoverySnapshot
	if client.Available() {
		items, err = client.RecoveryList(ctx)
		if err != nil {
			return err
		}
	} else {
		items, err = scheduler.RecoverableSessions(ctx, wd)
		if err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal recovery snapshot: %w", err)
	}
	fmt.Println(string(raw))
	return nil
}

func runPolicy(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("policy", args); handled {
		return err
	}
	if len(args) == 0 || args[0] != "check" {
		return fmt.Errorf("unknown policy subcommand")
	}
	req, err := parseRunArgs(args[1:])
	if err != nil {
		return err
	}
	registry, err := agents.DefaultRegistry()
	if err != nil {
		return fmt.Errorf("load registry: %w", err)
	}
	registry.SetUserConfigPath(agents.DefaultUserConfigPath())
	if err := registry.LoadUserConfig(registry.UserConfigPath()); err != nil {
		return fmt.Errorf("load user agent config: %w", err)
	}
	if req.StarterAgent == "" {
		profile, err := registry.DefaultProfile(ctx)
		if err != nil {
			return err
		}
		req.StarterAgent = profile.ID
	}
	if req.WorkingDir == "" {
		req.WorkingDir, err = os.Getwd()
		if err != nil {
			return fmt.Errorf("get working directory: %w", err)
		}
	}
	decision, err := policy.NewSimpleBroker(nil).Evaluate(ctx, policy.Request{
		SessionID:      "policy_check",
		TaskID:         "policy_check",
		Mode:           "direct",
		Prompt:         req.Prompt,
		WorkingDir:     req.WorkingDir,
		EffectiveDir:   req.WorkingDir,
		StarterAgent:   req.StarterAgent,
		Delegates:      req.Delegates,
		NodeCount:      1 + len(req.Delegates),
		PolicyOverride: req.PolicyOverride,
		OverrideActor:  req.OverrideActor,
	})
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(decision, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal policy decision: %w", err)
	}
	fmt.Println(string(raw))
	return nil
}

func runPlans(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("plan", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	if len(args) == 0 {
		return fmt.Errorf("unknown plans subcommand")
	}
	service := plans.NewService(preferredArtifactStore(wd), workspacepkg.NewManager(wd, preferredEventStore(wd)), preferredEventStore(wd))
	client := api.NewClient(wd)
	switch args[0] {
	case "approve":
		if len(args) < 2 {
			return fmt.Errorf("tagit plans approve requires an artifact id")
		}
		actor := policy.OverrideActor()
		if len(args) > 2 && strings.HasPrefix(args[2], "--actor=") {
			actor = strings.TrimPrefix(args[2], "--actor=")
		}
		if client.Available() {
			return client.PlanApprove(ctx, args[1], actor)
		}
		return service.Approve(ctx, args[1], actor)
	case "reject":
		if len(args) < 2 {
			return fmt.Errorf("tagit plans reject requires an artifact id")
		}
		actor := policy.OverrideActor()
		if len(args) > 2 && strings.HasPrefix(args[2], "--actor=") {
			actor = strings.TrimPrefix(args[2], "--actor=")
		}
		if client.Available() {
			return client.PlanReject(ctx, args[1], actor)
		}
		return service.Reject(ctx, args[1], actor)
	case "inbox":
		sessionID := ""
		if len(args) > 2 && args[1] == "--session" {
			sessionID = args[2]
		}
		if client.Available() {
			items, err := client.PlanInbox(ctx, sessionID)
			if err != nil {
				return err
			}
			return printPlanInbox(items)
		}
		items, err := service.Inbox(ctx, sessionID)
		if err != nil {
			return err
		}
		apiItems := make([]api.PlanInboxEntry, 0, len(items))
		for _, item := range items {
			apiItems = append(apiItems, api.PlanInboxEntry{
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
		return printPlanInbox(apiItems)
	case "inspect":
		if len(args) < 2 {
			return fmt.Errorf("tagit plans inspect requires an artifact id")
		}
		if client.Available() {
			envelope, err := client.PlanInspect(ctx, args[1])
			if err != nil {
				return err
			}
			_, plan, err := service.Inspect(ctx, args[1])
			if err != nil {
				return err
			}
			raw, err := json.MarshalIndent(map[string]any{
				"artifact": envelope,
				"plan":     plan,
			}, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal plan inspect: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		envelope, plan, err := service.Inspect(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(map[string]any{
			"artifact": envelope,
			"plan":     plan,
		}, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal plan inspect: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	case "apply":
		if len(args) < 4 {
			return fmt.Errorf("tagit plans apply requires <session_id> <task_id> <artifact_id>")
		}
		dryRun := false
		policyOverride := false
		overrideActor := ""
		for _, arg := range args[4:] {
			switch {
			case arg == "--dry-run":
				dryRun = true
			case arg == "--policy-override":
				policyOverride = true
			case strings.HasPrefix(arg, "--override-actor="):
				overrideActor = strings.TrimPrefix(arg, "--override-actor=")
			}
		}
		if policyOverride && overrideActor == "" {
			overrideActor = policy.OverrideActor()
		}
		if client.Available() {
			result, err := client.PlanApply(ctx, api.PlanApplyRequest{
				SessionID:           args[1],
				TaskID:              args[2],
				ArtifactID:          args[3],
				DryRun:              dryRun,
				PolicyOverride:      policyOverride,
				PolicyOverrideActor: overrideActor,
			})
			if err != nil {
				return err
			}
			raw, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal plan apply: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		result, err := service.Apply(ctx, args[1], args[2], args[3], plans.ApplyOptions{
			DryRun:              dryRun,
			PolicyOverride:      policyOverride,
			PolicyOverrideActor: overrideActor,
		})
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal plan apply: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	case "preview":
		if len(args) < 4 {
			return fmt.Errorf("tagit plans preview requires <session_id> <task_id> <artifact_id>")
		}
		if client.Available() {
			result, err := client.PlanPreview(ctx, api.PlanApplyRequest{
				SessionID:  args[1],
				TaskID:     args[2],
				ArtifactID: args[3],
			})
			if err != nil {
				return err
			}
			raw, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal plan preview: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		result, err := service.Preview(ctx, args[1], args[2], args[3])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal plan preview: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	case "rollback":
		if len(args) < 4 {
			return fmt.Errorf("tagit plans rollback requires <session_id> <task_id> <artifact_id>")
		}
		if client.Available() {
			result, err := client.PlanRollback(ctx, api.PlanApplyRequest{
				SessionID:  args[1],
				TaskID:     args[2],
				ArtifactID: args[3],
			})
			if err != nil {
				return err
			}
			raw, err := json.MarshalIndent(result, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal plan rollback: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		result, err := service.Rollback(ctx, args[1], args[2], args[3])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal plan rollback: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	default:
		return fmt.Errorf("unknown plans subcommand %q", args[0])
	}
}

func runTasks(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("task", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	taskStore := preferredTaskStore(wd)
	client := api.NewClient(wd)

	if client.Available() && (len(args) == 0 || args[0] == "list") {
		sessionID := ""
		if len(args) > 2 && args[1] == "--session" {
			sessionID = args[2]
		}
		items, err := client.TaskList(ctx, sessionID)
		if err != nil {
			return err
		}
		fmt.Println("ID\tSESSION\tSTATE\tSTRATEGY\tAGENT\tARTIFACT")
		for _, item := range items {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\n",
				item.ID,
				item.SessionID,
				item.State,
				item.Strategy,
				item.AgentID,
				item.ArtifactID,
			)
		}
		return nil
	}

	if client.Available() && len(args) > 1 && args[0] == "show" {
		item, err := client.TaskGet(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal task: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if client.Available() && len(args) > 1 && (args[0] == "approve" || args[0] == "reject") {
		var item domain.TaskRecord
		if args[0] == "approve" {
			item, err = client.TaskApprove(ctx, args[1])
		} else {
			item, err = client.TaskReject(ctx, args[1])
		}
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal task: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if len(args) == 0 || args[0] == "list" {
		sessionID := ""
		if len(args) > 2 && args[1] == "--session" {
			sessionID = args[2]
		}
		items, err := taskStore.ListTasksBySession(ctx, sessionID)
		if err != nil {
			return err
		}
		fmt.Println("ID\tSESSION\tSTATE\tSTRATEGY\tAGENT\tARTIFACT")
		for _, item := range items {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\n",
				item.ID,
				item.SessionID,
				item.State,
				item.Strategy,
				item.AgentID,
				item.ArtifactID,
			)
		}
		return nil
	}

	if args[0] == "show" {
		if len(args) < 2 {
			return fmt.Errorf("tagit tasks show requires a task id")
		}
		item, err := taskStore.GetTask(ctx, args[1])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal task: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if args[0] == "approve" || args[0] == "reject" {
		if len(args) < 2 {
			return fmt.Errorf("tagit tasks %s requires a task id", args[0])
		}
		lifecycle := scheduler.NewGraphLifecycle(taskStore, preferredEventStore(wd))
		if args[0] == "approve" {
			err = lifecycle.ApproveTask(ctx, args[1])
		} else {
			err = lifecycle.RejectTask(ctx, args[1])
		}
		if err != nil {
			return err
		}
		item, err := taskStore.GetTask(ctx, args[1])
		if err != nil {
			return err
		}
		sessionStore := preferredHistoryStore(wd)
		if session, err := sessionStore.Get(ctx, item.SessionID); err == nil {
			if args[0] == "approve" {
				session.Status = "running"
			} else {
				session.Status = "failed"
			}
			session.UpdatedAt = time.Now().UTC()
			_ = sessionStore.Save(ctx, session)
		}
		queueStore := preferredQueueStore(wd)
		if requests, err := queueStore.List(ctx); err == nil {
			for _, req := range requests {
				if req.SessionID != item.SessionID || req.Status != queue.StatusAwaitingApproval {
					continue
				}
				if args[0] == "approve" {
					req.Status = queue.StatusPending
					req.Error = ""
				} else {
					req.Status = queue.StatusRejected
					req.Error = "task approval rejected"
				}
				_ = queueStore.Update(ctx, req)
			}
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal task: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	return fmt.Errorf("unknown tasks subcommand %q", args[0])
}

func runWorkspaces(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("workspace", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	client := api.NewClient(wd)
	manager := workspacepkg.NewManager(wd, preferredEventStore(wd))

	if client.Available() && (len(args) == 0 || args[0] == "list") {
		items, err := client.WorkspaceList(ctx)
		if err != nil {
			return err
		}
		fmt.Println("SESSION\tTASK\tSTATUS\tPROVIDER\tMODE\tDIR")
		for _, item := range items {
			fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\n", item.SessionID, item.TaskID, item.Status, item.Provider, item.Effective, item.EffectiveDir)
		}
		return nil
	}
	if client.Available() && len(args) > 2 && args[0] == "show" {
		item, err := client.WorkspaceGet(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal workspace: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}
	if client.Available() && len(args) > 0 && args[0] == "cleanup" {
		items, err := client.WorkspaceCleanup(ctx)
		if err != nil {
			return err
		}
		fmt.Println("SESSION\tTASK\tSTATUS\tPROVIDER\tMODE\tDIR")
		for _, item := range items {
			fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\n", item.SessionID, item.TaskID, item.Status, item.Provider, item.Effective, item.EffectiveDir)
		}
		return nil
	}
	if client.Available() && len(args) > 2 && args[0] == "merge" {
		item, err := client.WorkspaceMerge(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal workspace: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if len(args) == 0 || args[0] == "list" {
		items, err := manager.List(ctx)
		if err != nil {
			return err
		}
		fmt.Println("SESSION\tTASK\tSTATUS\tPROVIDER\tMODE\tDIR")
		for _, item := range items {
			fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\n", item.SessionID, item.TaskID, item.Status, item.Provider, item.Effective, item.EffectiveDir)
		}
		return nil
	}
	if args[0] == "show" {
		if len(args) < 3 {
			return fmt.Errorf("tagit workspaces show requires a session id and task id")
		}
		item, err := manager.Get(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal workspace: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}
	if args[0] == "cleanup" {
		if err := manager.ReclaimStale(ctx); err != nil {
			return err
		}
		items, err := manager.List(ctx)
		if err != nil {
			return err
		}
		fmt.Println("SESSION\tTASK\tSTATUS\tPROVIDER\tMODE\tDIR")
		for _, item := range items {
			fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\n", item.SessionID, item.TaskID, item.Status, item.Provider, item.Effective, item.EffectiveDir)
		}
		return nil
	}
	if args[0] == "merge" {
		if len(args) < 3 {
			return fmt.Errorf("tagit workspaces merge requires a session id and task id")
		}
		item, err := manager.Get(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		if err := manager.MergeBack(ctx, item); err != nil {
			return err
		}
		updated, err := manager.Get(ctx, args[1], args[2])
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(updated, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal workspace: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}
	return fmt.Errorf("unknown workspaces subcommand %q", args[0])
}

func runEvents(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("event", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)

	eventStore := preferredEventStore(wd)
	client := api.NewClient(wd)
	filter := storepkg.EventFilter{}

	if len(args) == 0 || args[0] == "list" {
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--session":
				i++
				if i >= len(args) {
					return fmt.Errorf("--session requires a value")
				}
				filter.SessionID = args[i]
			case "--task":
				i++
				if i >= len(args) {
					return fmt.Errorf("--task requires a value")
				}
				filter.TaskID = args[i]
			case "--type":
				i++
				if i >= len(args) {
					return fmt.Errorf("--type requires a value")
				}
				filter.Type = events.Type(args[i])
			default:
				return fmt.Errorf("unknown events list argument %q", args[i])
			}
		}

		var records []events.Record
		if client.Available() {
			records, err = client.EventList(ctx, filter.SessionID, filter.TaskID, filter.Type)
		} else {
			records, err = eventStore.ListEvents(ctx, filter)
		}
		if err != nil {
			return err
		}
		fmt.Println("ID\tTYPE\tSESSION\tTASK\tACTOR\tTIME\tREASON")
		for _, record := range records {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				record.ID,
				record.Type,
				record.SessionID,
				record.TaskID,
				record.ActorType,
				record.OccurredAt.Format("2006-01-02T15:04:05Z"),
				record.ReasonCode,
			)
		}
		return nil
	}

	if args[0] == "show" {
		if len(args) < 2 {
			return fmt.Errorf("tagit events show requires an event id")
		}
		if client.Available() {
			record, err := client.EventGet(ctx, args[1])
			if err != nil {
				return err
			}
			raw, err := json.MarshalIndent(record, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal event: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		records, err := eventStore.ListEvents(ctx, storepkg.EventFilter{})
		if err != nil {
			return err
		}
		for _, record := range records {
			if record.ID != args[1] {
				continue
			}
			raw, err := json.MarshalIndent(record, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal event: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		return fmt.Errorf("event %q not found", args[1])
	}

	return fmt.Errorf("unknown events subcommand %q", args[0])
}

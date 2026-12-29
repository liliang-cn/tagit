package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/agents"
	"github.com/liliang-cn/tagit/internal/api"
	"github.com/liliang-cn/tagit/internal/artifacts"
	"github.com/liliang-cn/tagit/internal/domain"
	"github.com/liliang-cn/tagit/internal/events"
	"github.com/liliang-cn/tagit/internal/policy"
	"github.com/liliang-cn/tagit/internal/queue"
	"github.com/liliang-cn/tagit/internal/scheduler"
	storepkg "github.com/liliang-cn/tagit/internal/store"
	"github.com/liliang-cn/tagit/internal/tagitpath"
	workspacepkg "github.com/liliang-cn/tagit/internal/workspace"
)

func runSubmit(ctx context.Context, args []string) error {
	if len(args) > 0 && isHelpArg(args[0]) {
		printTopicUsage("submit")
		return nil
	}
	req, err := parseRunArgs(args)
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
	wd := req.WorkingDir
	if wd == "" {
		wd, err = os.Getwd()
		if err != nil {
			return fmt.Errorf("get working directory: %w", err)
		}
	}

	store := preferredQueueStore(wd)
	client := api.NewClient(wd)
	if client.Available() {
		resp, err := client.Submit(ctx, api.SubmitRequest{
			GraphFile:           "",
			Prompt:              req.Prompt,
			Mode:                req.Mode,
			StarterAgent:        req.StarterAgent,
			Delegates:           req.Delegates,
			WorkingDir:          wd,
			PolicyOverride:      req.PolicyOverride,
			PolicyOverrideActor: req.OverrideActor,
			Continuous:          req.Continuous,
			MaxRounds:           req.MaxRounds,
		})
		if err != nil {
			return err
		}
		fmt.Printf("queued via daemon id=%s agent=%s with=%s\n", resp.JobID, req.StarterAgent, strings.Join(req.Delegates, ","))
		return nil
	}

	id := fmt.Sprintf("job_%d", time.Now().UTC().UnixNano())
	record := queue.Request{
		ID:                  id,
		GraphFile:           "",
		Prompt:              req.Prompt,
		Mode:                req.Mode,
		StarterAgent:        req.StarterAgent,
		Delegates:           req.Delegates,
		WorkingDir:          wd,
		PolicyOverride:      req.PolicyOverride,
		PolicyOverrideActor: req.OverrideActor,
		Continuous:          req.Continuous,
		MaxRounds:           req.MaxRounds,
	}
	if err := store.Enqueue(ctx, record); err != nil {
		return err
	}
	fmt.Printf("queued id=%s agent=%s with=%s\n", id, req.StarterAgent, strings.Join(req.Delegates, ","))
	return nil
}

func runQueue(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("queue", args); handled {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	store := preferredQueueStore(wd)
	client := api.NewClient(wd)
	statusFilter, modeFilter, subcommand, subArg, rawTail, err := parseQueueArgs(args)
	if err != nil {
		return err
	}

	if client.Available() && subcommand == "list" {
		requests, err := client.QueueList(ctx)
		if err != nil {
			return err
		}
		requests = filterQueueRequests(requests, statusFilter, modeFilter)
		fmt.Println("ID\tTARGET\tSTATUS\tSUMMARY\tCREATED\tERROR")
		for _, req := range requests {
			summary := queueNodeSummary(ctx, wd, req)
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\n",
				req.ID,
				queueLabel(req),
				req.Status,
				summary,
				req.CreatedAt.Format("2006-01-02T15:04:05Z"),
				req.Error,
			)
		}
		return nil
	}

	if client.Available() && subcommand == "show" {
		req, err := client.QueueGet(ctx, subArg)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(req, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal queue request: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if client.Available() && subcommand == "inspect" {
		resp, err := client.QueueInspect(ctx, subArg, rawTail)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(resp, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal queue inspect response: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if client.Available() && subcommand == "tail" {
		return runQueueTail(ctx, func(ctx context.Context, id string) (api.QueueInspectResponse, error) {
			return client.QueueInspect(ctx, id, true)
		}, subArg, rawTail)
	}

	if client.Available() && subcommand == "attach" {
		return runQueueTail(ctx, func(ctx context.Context, id string) (api.QueueInspectResponse, error) {
			return client.QueueInspect(ctx, id, true)
		}, subArg, rawTail)
	}

	if client.Available() && subcommand == "cancel" {
		item, err := client.QueueCancel(ctx, subArg)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal queue cancel response: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if subcommand == "list" {
		requests, err := store.List(ctx)
		if err != nil {
			return err
		}
		requests = filterQueueRequests(requests, statusFilter, modeFilter)
		fmt.Println("ID\tTARGET\tSTATUS\tSUMMARY\tCREATED\tERROR")
		for _, req := range requests {
			summary := queueNodeSummary(ctx, wd, req)
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\n",
				req.ID,
				queueLabel(req),
				req.Status,
				summary,
				req.CreatedAt.Format("2006-01-02T15:04:05Z"),
				req.Error,
			)
		}
		return nil
	}

	if subcommand == "show" {
		req, err := store.Get(ctx, subArg)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(req, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal queue request: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if subcommand == "inspect" {
		resp, err := inspectQueueLocal(ctx, wd, subArg, rawTail)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(resp, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal queue inspect response: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	if subcommand == "tail" {
		return runQueueTail(ctx, func(ctx context.Context, id string) (api.QueueInspectResponse, error) {
			return inspectQueueLocal(ctx, wd, id, true)
		}, subArg, rawTail)
	}

	if subcommand == "attach" {
		return runQueueTail(ctx, func(ctx context.Context, id string) (api.QueueInspectResponse, error) {
			return inspectQueueLocal(ctx, wd, id, true)
		}, subArg, rawTail)
	}

	if subcommand == "cancel" {
		return runQueueCancel(ctx, []string{subArg})
	}

	return fmt.Errorf("unknown queue subcommand %q", subcommand)
}

func runCheck(ctx context.Context, args []string) error {
	raw := false
	jobID := ""
	for _, arg := range args {
		switch arg {
		case "--raw":
			raw = true
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("unknown check argument %q", arg)
			}
			if jobID != "" {
				return fmt.Errorf("check accepts at most one job id")
			}
			jobID = arg
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)

	client := api.NewClient(wd)
	if jobID == "" {
		if client.Available() {
			requests, err := client.QueueList(ctx)
			if err != nil {
				return err
			}
			item, ok := latestQueueRequestForDir(requests, wd)
			if !ok {
				return fmt.Errorf("no queued jobs found")
			}
			jobID = item.ID
		} else {
			requests, err := preferredQueueStore(wd).List(ctx)
			if err != nil {
				return err
			}
			item, ok := latestQueueRequestForDir(requests, wd)
			if !ok {
				return fmt.Errorf("no queued jobs found")
			}
			jobID = item.ID
		}
	}

	var finalResp api.QueueInspectResponse
	if client.Available() {
		finalResp, err = followQueueJob(ctx, func(ctx context.Context, id string) (api.QueueInspectResponse, error) {
			return client.QueueInspect(ctx, id, raw)
		}, jobID, raw)
		if err != nil {
			return err
		}
	} else {
		finalResp, err = followQueueJob(ctx, func(ctx context.Context, id string) (api.QueueInspectResponse, error) {
			return inspectQueueLocal(ctx, wd, id, raw)
		}, jobID, raw)
		if err != nil {
			return err
		}
	}

	sessionID := strings.TrimSpace(finalResp.Job.SessionID)
	if sessionID == "" && finalResp.Session != nil {
		sessionID = strings.TrimSpace(finalResp.Session.ID)
	}
	if sessionID != "" {
		return runResults(ctx, []string{"show", sessionID})
	}
	return nil
}

func runQueueDecision(ctx context.Context, approved bool, args []string) error {
	if approved {
		if handled, err := handleTopicHelp("approve", args); handled {
			return err
		}
	}
	if !approved {
		if handled, err := handleTopicHelp("reject", args); handled {
			return err
		}
	}
	if len(args) == 0 {
		if approved {
			return fmt.Errorf("tagit approve requires a job id")
		}
		return fmt.Errorf("tagit reject requires a job id")
	}
	jobID := args[0]
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)

	client := api.NewClient(wd)
	if client.Available() {
		var item queue.Request
		if approved {
			item, err = client.QueueApprove(ctx, jobID)
		} else {
			item, err = client.QueueReject(ctx, jobID)
		}
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal queue decision: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	queueStore := preferredQueueStore(wd)
	item, err := queueStore.Get(ctx, jobID)
	if err != nil {
		return err
	}
	handled := false
	actor := policy.OverrideActor()
	if delegated, updated, err := applyQueueDecisionLocal(ctx, wd, item, approved); delegated {
		if err != nil {
			return err
		}
		handled = true
		item = updated
	} else {
		if approved {
			item.PolicyOverride = true
			item.PolicyOverrideActor = actor
			item.Status = queue.StatusPending
			item.Error = ""
		} else {
			item.PolicyOverride = false
			item.PolicyOverrideActor = ""
			item.Status = queue.StatusRejected
			item.Error = "rejected by user"
		}
		if err := queueStore.Update(ctx, item); err != nil {
			return err
		}
	}
	if !handled && item.SessionID != "" {
		sessionStore := preferredHistoryStore(wd)
		if session, err := sessionStore.Get(ctx, item.SessionID); err == nil {
			if approved {
				session.Status = "pending"
			} else {
				session.Status = "rejected"
			}
			session.UpdatedAt = time.Now().UTC()
			_ = sessionStore.Save(ctx, session)
		}
		eventStore := preferredEventStore(wd)
		reason := "human_approved"
		if !approved {
			reason = "human_rejected"
		}
		_ = eventStore.AppendEvent(ctx, events.Record{
			ID:         "evt_" + item.ID + "_" + reason,
			SessionID:  item.SessionID,
			TaskID:     item.TaskID,
			Type:       events.TypePolicyDecisionRecorded,
			ActorType:  events.ActorTypeHuman,
			OccurredAt: time.Now().UTC(),
			ReasonCode: reason,
			Payload: map[string]any{
				"job_id":   item.ID,
				"approved": approved,
				"actor":    actor,
			},
		})
	}
	raw, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal queue decision: %w", err)
	}
	fmt.Println(string(raw))
	return nil
}

func runQueueTail(ctx context.Context, inspect func(context.Context, string) (api.QueueInspectResponse, error), jobID string, raw bool) error {
	_, err := followQueueJob(ctx, inspect, jobID, raw)
	return err
}

func followQueueJob(ctx context.Context, inspect func(context.Context, string) (api.QueueInspectResponse, error), jobID string, raw bool) (api.QueueInspectResponse, error) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var lastLine string
	var lastHeartbeat string
	seenEvents := map[string]struct{}{}
	for {
		resp, err := inspect(ctx, jobID)
		if err != nil {
			return api.QueueInspectResponse{}, err
		}
		printQueueTailEvents(resp.Events, seenEvents, raw)
		if line := formatQueueHeartbeatLine(resp); line != "" && line != lastHeartbeat {
			fmt.Println(line)
			lastHeartbeat = line
		}
		line := formatQueueTailLine(resp)
		if line != lastLine {
			fmt.Println(line)
			lastLine = line
		}
		if resp.Job.Status != queue.StatusPending && resp.Job.Status != queue.StatusRunning {
			return resp, nil
		}
		select {
		case <-ctx.Done():
			return api.QueueInspectResponse{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func printQueueTailEvents(records []events.Record, seen map[string]struct{}, raw bool) {
	for _, line := range queueTailEventLines(records, seen, raw) {
		fmt.Println(line)
	}
}

func queueTailEventLines(records []events.Record, seen map[string]struct{}, raw bool) []string {
	lines := make([]string, 0)
	for _, record := range records {
		if _, ok := seen[record.ID]; ok {
			continue
		}
		seen[record.ID] = struct{}{}
		prefix := fmt.Sprintf("[%s] time=%s task=%s", queueTailEventLabel(record.Type), record.OccurredAt.Format(time.RFC3339), record.TaskID)
		switch record.Type {
		case events.TypeRelayNodeStarted:
			lines = append(lines, fmt.Sprintf("%s agent=%s", prefix, payloadString(record.Payload, "agent")))
		case events.TypeRelayNodeCompleted:
			lines = append(lines, fmt.Sprintf("%s reason=%s artifact=%s", prefix, record.ReasonCode, payloadString(record.Payload, "artifact_id")))
		case events.TypeWorkspacePrepared:
			lines = append(lines, fmt.Sprintf("%s dir=%s provider=%s", prefix, payloadString(record.Payload, "effective_dir"), payloadString(record.Payload, "provider")))
		case events.TypeRuntimeStarted:
			line := fmt.Sprintf("%s exec=%s agent=%s", prefix, payloadString(record.Payload, "execution_id"), payloadString(record.Payload, "agent"))
			if pid := payloadInt(record.Payload, "pid"); pid > 0 {
				line += " pid=" + strconv.Itoa(pid)
			}
			lines = append(lines, line)
		case events.TypeRuntimeStdoutCaptured:
			chunk := strings.TrimSpace(payloadString(record.Payload, "stdout"))
			if chunk == "" {
				continue
			}
			for _, line := range strings.Split(chunk, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				if raw {
					lines = append(lines, line)
					continue
				}
				lines = append(lines, fmt.Sprintf("%s agent=%s text=%s", prefix, payloadString(record.Payload, "agent"), strconv.Quote(line)))
			}
		case events.TypeRuntimeExited:
			lines = append(lines, fmt.Sprintf("%s exec=%s state=%s", prefix, payloadString(record.Payload, "execution_id"), record.ReasonCode))
		case events.TypeApprovalRequested, events.TypeDangerousCommandDetected, events.TypeHighRiskChangeDetected, events.TypeDelegationRequested, events.TypeExecutionCompletedDetected, events.TypeParseWarning:
			line := fmt.Sprintf("%s confidence=%s reason=%s", prefix, payloadString(record.Payload, "confidence"), record.ReasonCode)
			if text := strings.TrimSpace(payloadString(record.Payload, "text")); text != "" {
				line += " text=" + strconv.Quote(text)
			}
			lines = append(lines, line)
		case events.TypeSemanticReportProduced, events.TypeSemanticApprovalRecommended, events.TypeCuriaPromotionRecommended:
			line := fmt.Sprintf("%s classifier=%s risk=%s", prefix, payloadString(record.Payload, "classifier_agent_id"), payloadString(record.Payload, "risk"))
			if intent := strings.TrimSpace(record.ReasonCode); intent != "" {
				line += " intent=" + intent
			}
			if summary := strings.TrimSpace(payloadString(record.Payload, "summary")); summary != "" {
				line += " summary=" + strconv.Quote(summary)
			}
			lines = append(lines, line)
		case events.TypePlanApplyRejected, events.TypePlanApplied, events.TypePlanRolledBack:
			lines = append(lines, fmt.Sprintf("%s reason=%s artifact=%s", prefix, record.ReasonCode, payloadString(record.Payload, "artifact_id")))
		case events.TypeTaskStateChanged:
			lines = append(lines, fmt.Sprintf("%s state=%s", prefix, record.ReasonCode))
		}
	}
	return lines
}

func formatQueueTailLine(resp api.QueueInspectResponse) string {
	parts := []string{
		fmt.Sprintf("job=%s", resp.Job.ID),
		fmt.Sprintf("status=%s", resp.Job.Status),
	}
	if resp.Live != nil {
		if resp.Live.Phase != "" {
			parts = append(parts, "phase="+resp.Live.Phase)
		}
		if resp.Live.CurrentRound > 0 {
			parts = append(parts, "round="+strconv.Itoa(resp.Live.CurrentRound))
		}
		if resp.Live.ParticipantCount > 1 {
			parts = append(parts, "agents="+strconv.Itoa(resp.Live.ParticipantCount))
		}
		if resp.Live.CurrentTaskID != "" {
			parts = append(parts, "task="+resp.Live.CurrentTaskID)
		}
		if resp.Live.CurrentAgentID != "" {
			parts = append(parts, "agent="+resp.Live.CurrentAgentID)
		}
		if resp.Live.ExecutionID != "" {
			parts = append(parts, "exec="+resp.Live.ExecutionID)
		}
		if resp.Live.ProcessPID > 0 {
			parts = append(parts, "pid="+strconv.Itoa(resp.Live.ProcessPID))
		}
		if resp.Live.WorkspacePath != "" {
			parts = append(parts, "workspace="+resp.Live.WorkspacePath)
		}
		if resp.Live.WorkspaceMode != "" {
			parts = append(parts, "workspace_mode="+resp.Live.WorkspaceMode)
		}
		if resp.Live.LastOutputAt != nil {
			parts = append(parts, "last_output="+resp.Live.LastOutputAt.Format(time.RFC3339))
		}
		if resp.Live.LastOutputPreview != "" {
			parts = append(parts, "output="+strconv.Quote(resp.Live.LastOutputPreview))
		}
	}
	if resp.ArtifactCount > 0 {
		parts = append(parts, "artifacts="+strconv.Itoa(resp.ArtifactCount))
	}
	if resp.EventCount > 0 {
		parts = append(parts, "events="+strconv.Itoa(resp.EventCount))
	}
	return strings.Join(parts, " ")
}

func formatQueueHeartbeatLine(resp api.QueueInspectResponse) string {
	if resp.Live == nil || resp.Live.LastHeartbeatAt == nil {
		return ""
	}
	parts := []string{
		"[heartbeat]",
		"at=" + resp.Live.LastHeartbeatAt.Format(time.RFC3339),
		"job=" + resp.Job.ID,
		"status=" + string(resp.Job.Status),
	}
	if resp.Live.CurrentTaskID != "" {
		parts = append(parts, "task="+resp.Live.CurrentTaskID)
	}
	if resp.Live.CurrentAgentID != "" {
		parts = append(parts, "agent="+resp.Live.CurrentAgentID)
	}
	if resp.Live.ProcessPID > 0 {
		parts = append(parts, "pid="+strconv.Itoa(resp.Live.ProcessPID))
	}
	return strings.Join(parts, " ")
}

func inspectQueueLocal(ctx context.Context, wd, jobID string, raw bool) (api.QueueInspectResponse, error) {
	queueStore := preferredQueueStore(wd)
	req, err := queueStore.Get(ctx, jobID)
	if err != nil {
		return api.QueueInspectResponse{}, err
	}
	resp := api.QueueInspectResponse{Job: req, ApprovalResumeReady: true}
	if req.SessionID == "" {
		return resp, nil
	}

	controlDir := tagitpath.HomeDir()
	workspaceDir := req.WorkingDir
	var eventItems []events.Record
	sessionStore := preferredHistoryStore(controlDir)
	if session, err := sessionStore.Get(ctx, req.SessionID); err == nil {
		resp.Session = &session
		if session.WorkingDir != "" {
			workspaceDir = session.WorkingDir
		}
	}
	if leaseStore, err := scheduler.NewLeaseStore(controlDir); err == nil {
		if lease, err := leaseStore.Get(ctx, req.SessionID); err == nil {
			resp.Lease = &lease
			resp.PendingApprovalTaskIDs = append(resp.PendingApprovalTaskIDs, lease.PendingApprovalTaskIDs...)
			resp.ApprovalResumeReady = len(lease.PendingApprovalTaskIDs) == 0
		}
	}
	taskStore := preferredTaskStore(controlDir)
	if items, err := taskStore.ListTasksBySession(ctx, req.SessionID); err == nil {
		resp.Tasks = items
	}
	artifactStore := preferredArtifactStore(controlDir)
	if items, err := artifactStore.List(ctx, req.SessionID); err == nil {
		resp.ArtifactCount = len(items)
		if raw {
			resp.Artifacts = items
		}
		resp.Curia = summarizeCuriaArtifactsCLI(controlDir, items)
		resp.Semantic = summarizeSemanticArtifactsCLI(items)
		resp.RageReviews = summarizeRageReviewArtifactsCLI(items)
	}
	eventStore := preferredEventStore(controlDir)
	if items, err := eventStore.ListEvents(ctx, storepkg.EventFilter{SessionID: req.SessionID}); err == nil {
		eventItems = items
		resp.EventCount = len(items)
		if raw {
			resp.Events = items
		}
		resp.Plans = summarizePlanActions(items)
	}
	if workspaceDir != "" {
		manager := workspacepkg.NewManager(workspaceDir, nil)
		if items, err := manager.List(ctx); err == nil {
			for _, item := range items {
				if item.SessionID == req.SessionID {
					resp.Workspaces = append(resp.Workspaces, item)
				}
			}
		}
	}
	sessionStatus := string(req.Status)
	if resp.Session != nil && resp.Session.Status != "" {
		sessionStatus = resp.Session.Status
	}
	resp.Live = api.EnrichRuntimeLive(api.SummarizeRuntimeLive(sessionStatus, resp.Tasks, eventItems, resp.Workspaces, resp.Lease, req.UpdatedAt), req.StarterAgent, req.Delegates)
	return resp, nil
}

func summarizeRageReviewArtifactsCLI(items []domain.ArtifactEnvelope) []api.RageReviewSummary {
	out := make([]api.RageReviewSummary, 0)
	for _, item := range items {
		payload, ok := artifacts.RageReviewFromEnvelope(item)
		if !ok {
			continue
		}
		out = append(out, api.RageReviewSummary{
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

func runQueueCancel(ctx context.Context, args []string) error {
	if handled, err := handleTopicHelp("cancel", args); handled {
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("tagit cancel requires a job id")
	}
	jobID := args[0]
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)

	clientRoot := resolveQueueClientRoot(ctx, wd, jobID)

	client := api.NewClient(clientRoot)
	if client.Available() {
		item, err := client.QueueCancel(ctx, jobID)
		if err == nil {
			raw, err := json.MarshalIndent(item, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal queue cancel response: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		item, err = cancelQueueLocal(ctx, wd, jobID)
		if err == nil {
			raw, err := json.MarshalIndent(item, "", "  ")
			if err != nil {
				return fmt.Errorf("marshal queue cancel response: %w", err)
			}
			fmt.Println(string(raw))
			return nil
		}
		return err
	}

	item, err := cancelQueueLocal(ctx, clientRoot, jobID)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal queue cancel: %w", err)
	}
	fmt.Println(string(raw))
	return nil
}

func cancelQueueLocal(ctx context.Context, wd, jobID string) (queue.Request, error) {
	item, queueRoot, err := findQueueRequestAcrossRoots(ctx, wd, jobID)
	if err != nil {
		return queue.Request{}, err
	}
	queueStore := preferredQueueStore(queueRoot)
	item.Status = queue.StatusCancelled
	item.Error = "cancelled by user"
	item.PolicyOverride = false
	item.PolicyOverrideActor = ""
	if err := queueStore.Update(ctx, item); err != nil {
		return queue.Request{}, err
	}
	executionRoot := queueRoot
	if strings.TrimSpace(item.WorkingDir) != "" {
		executionRoot = item.WorkingDir
	}
	if item.SessionID != "" {
		sessionStore := preferredHistoryStore(executionRoot)
		if session, err := sessionStore.Get(ctx, item.SessionID); err == nil {
			session.Status = "cancelled"
			session.UpdatedAt = time.Now().UTC()
			_ = sessionStore.Save(ctx, session)
		}
		taskStore := preferredTaskStore(executionRoot)
		if tasks, err := taskStore.ListTasksBySession(ctx, item.SessionID); err == nil {
			for _, task := range tasks {
				switch task.State {
				case domain.TaskStateSucceeded, domain.TaskStateFailedRecoverable, domain.TaskStateFailedTerminal, domain.TaskStateCancelled:
					continue
				default:
					_ = taskStore.UpdateTaskState(ctx, storepkg.TaskStateUpdate{
						TaskID: task.ID,
						State:  domain.TaskStateCancelled,
					})
				}
			}
		}
		eventStore := preferredEventStore(executionRoot)
		_ = eventStore.AppendEvent(ctx, events.Record{
			ID:         "evt_" + item.ID + "_cancelled",
			SessionID:  item.SessionID,
			TaskID:     item.TaskID,
			Type:       events.TypeQueueCancelled,
			ActorType:  events.ActorTypeHuman,
			OccurredAt: time.Now().UTC(),
			ReasonCode: "manual_cancel",
			Payload: map[string]any{
				"job_id": item.ID,
			},
		})
	}
	return item, nil
}

func resolveQueueClientRoot(ctx context.Context, wd, jobID string) string {
	if _, queueRoot, err := findQueueRequestAcrossRoots(ctx, wd, jobID); err == nil && strings.TrimSpace(queueRoot) != "" {
		return queueRoot
	}
	return wd
}

func findQueueRequestAcrossRoots(ctx context.Context, wd, jobID string) (queue.Request, string, error) {
	var lastErr error
	for _, root := range candidateQueueRoots(wd) {
		item, err := preferredQueueStore(root).Get(ctx, jobID)
		if err == nil {
			return item, root, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("queue request %s not found", jobID)
	}
	return queue.Request{}, "", lastErr
}

func candidateQueueRoots(wd string) []string {
	_ = wd
	return []string{filepath.Clean(tagitpath.HomeDir())}
}

func latestQueueRequestForDir(requests []queue.Request, wd string) (queue.Request, bool) {
	if len(requests) == 0 {
		return queue.Request{}, false
	}
	wd = filepath.Clean(strings.TrimSpace(wd))
	bestIdx := -1
	bestMatch := false
	for i, item := range requests {
		match := filepath.Clean(strings.TrimSpace(item.WorkingDir)) == wd
		if bestIdx == -1 {
			bestIdx = i
			bestMatch = match
			continue
		}
		if match && !bestMatch {
			bestIdx = i
			bestMatch = true
			continue
		}
		if match != bestMatch {
			continue
		}
		if item.CreatedAt.After(requests[bestIdx].CreatedAt) {
			bestIdx = i
		}
	}
	if bestIdx == -1 {
		return queue.Request{}, false
	}
	return requests[bestIdx], true
}

func applyQueueDecisionLocal(ctx context.Context, wd string, item queue.Request, approved bool) (bool, queue.Request, error) {
	if item.SessionID == "" {
		return false, item, nil
	}
	leaseStore, err := scheduler.NewLeaseStore(wd)
	if err != nil {
		return false, item, nil
	}
	lease, err := leaseStore.Get(ctx, item.SessionID)
	if err != nil || len(lease.PendingApprovalTaskIDs) == 0 {
		return false, item, nil
	}
	eventStore := preferredEventStore(wd)
	taskStore := preferredTaskStore(wd)
	lifecycle := scheduler.NewGraphLifecycle(taskStore, eventStore)
	for _, taskID := range lease.PendingApprovalTaskIDs {
		if approved {
			if err := lifecycle.ApproveTask(ctx, taskID); err != nil {
				return true, item, err
			}
		} else {
			if err := lifecycle.RejectTask(ctx, taskID); err != nil {
				return true, item, err
			}
		}
	}
	if err := leaseStore.UpdatePendingApprovalTaskIDs(ctx, item.SessionID, nil); err != nil {
		return true, item, err
	}
	reason := "human_approved"
	if !approved {
		reason = "human_rejected"
	}
	actor := policy.OverrideActor()
	_ = eventStore.AppendEvent(ctx, events.Record{
		ID:         "evt_" + item.ID + "_" + reason,
		SessionID:  item.SessionID,
		TaskID:     item.TaskID,
		Type:       events.TypePolicyDecisionRecorded,
		ActorType:  events.ActorTypeHuman,
		OccurredAt: time.Now().UTC(),
		ReasonCode: reason,
		Payload: map[string]any{
			"job_id":                    item.ID,
			"approved":                  approved,
			"actor":                     actor,
			"pending_approval_task_ids": lease.PendingApprovalTaskIDs,
		},
	})
	_ = eventStore.AppendEvent(ctx, events.Record{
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
			"pending_approval_task_ids": []string{},
			"completed_task_ids":        lease.CompletedTaskIDs,
		},
	})
	sessionStore := preferredHistoryStore(wd)
	if session, err := sessionStore.Get(ctx, item.SessionID); err == nil {
		if approved {
			session.Status = "running"
		} else {
			session.Status = "rejected"
		}
		session.UpdatedAt = time.Now().UTC()
		_ = sessionStore.Save(ctx, session)
	}
	if approved {
		item.Status = queue.StatusPending
		item.Error = ""
	} else {
		item.Status = queue.StatusRejected
		item.Error = "task approval rejected"
	}
	item.PolicyOverride = false
	item.PolicyOverrideActor = ""
	if err := preferredQueueStore(wd).Update(ctx, item); err != nil {
		return true, item, err
	}
	return true, item, nil
}

func queueLabel(req queue.Request) string {
	if req.GraphFile != "" || req.Graph != nil {
		return "graph"
	}
	if req.StarterAgent == "" {
		return "direct"
	}
	return req.StarterAgent
}

func queueNodeSummary(ctx context.Context, wd string, req queue.Request) string {
	if req.SessionID == "" {
		return "-"
	}
	controlDir := tagitpath.HomeDir()
	workspaceDir := req.WorkingDir
	sessionStore := preferredHistoryStore(controlDir)
	if session, err := sessionStore.Get(ctx, req.SessionID); err == nil && session.WorkingDir != "" {
		workspaceDir = session.WorkingDir
	}
	taskStore := preferredTaskStore(controlDir)
	items, err := taskStore.ListTasksBySession(ctx, req.SessionID)
	if err != nil || len(items) == 0 {
		return "-"
	}
	total := len(items)
	succeeded := 0
	running := 0
	waiting := 0
	failed := 0
	for _, item := range items {
		switch item.State {
		case domain.TaskStateSucceeded:
			succeeded++
		case domain.TaskStateRunning, domain.TaskStateReady:
			running++
		case domain.TaskStateAwaitingApproval:
			waiting++
		case domain.TaskStateFailedRecoverable, domain.TaskStateFailedTerminal, domain.TaskStateCancelled:
			failed++
		}
	}
	summary := fmt.Sprintf("nodes=%d ok=%d run=%d wait=%d fail=%d", total, succeeded, running, waiting, failed)
	eventStore := preferredEventStore(controlDir)
	var eventItems []events.Record
	if items, err := eventStore.ListEvents(ctx, storepkg.EventFilter{SessionID: req.SessionID}); err == nil {
		eventItems = items
	}
	var workspaceItems []workspacepkg.Prepared
	if workspaceDir != "" {
		manager := workspacepkg.NewManager(workspaceDir, nil)
		if items, err := manager.List(ctx); err == nil {
			for _, item := range items {
				if item.SessionID == req.SessionID {
					workspaceItems = append(workspaceItems, item)
				}
			}
		}
	}
	var lease *scheduler.LeaseRecord
	if leaseStore, err := scheduler.NewLeaseStore(controlDir); err == nil {
		if item, err := leaseStore.Get(ctx, req.SessionID); err == nil {
			lease = &item
		}
	}
	if live := api.EnrichRuntimeLive(api.SummarizeRuntimeLive(string(req.Status), items, eventItems, workspaceItems, lease, req.UpdatedAt), req.StarterAgent, req.Delegates); live != nil && req.Status == queue.StatusRunning {
		if live.CurrentTaskID != "" {
			summary += " current=" + live.CurrentTaskID
		}
		if live.CurrentAgentID != "" {
			summary += " agent=" + live.CurrentAgentID
		}
		if live.ProcessPID > 0 {
			summary += " pid=" + strconv.Itoa(live.ProcessPID)
		}
		if live.Phase != "" {
			summary += " phase=" + live.Phase
		}
		if live.CurrentRound > 0 {
			summary += " round=" + strconv.Itoa(live.CurrentRound)
		}
		if live.ParticipantCount > 1 {
			summary += " agents=" + strconv.Itoa(live.ParticipantCount)
		}
	}
	artifactStore := preferredArtifactStore(controlDir)
	artifactsForSession, err := artifactStore.List(ctx, req.SessionID)
	if err != nil || len(artifactsForSession) == 0 {
		return summary
	}
	if curia := queueCuriaSuffix(artifactsForSession); curia != "" {
		return summary + " " + curia
	}
	return summary
}

func queueCuriaSuffix(items []domain.ArtifactEnvelope) string {
	var latestDebate *artifacts.DebateLogPayload
	var latestDecision *artifacts.DecisionPackPayload
	for _, envelope := range items {
		switch envelope.Kind {
		case domain.ArtifactKindDebateLog:
			if payload, ok := artifacts.DebateLogFromEnvelope(envelope); ok {
				value := payload
				latestDebate = &value
			}
		case domain.ArtifactKindDecisionPack:
			if payload, ok := artifacts.DecisionPackFromEnvelope(envelope); ok {
				value := payload
				latestDecision = &value
			}
		}
	}
	if latestDebate == nil && latestDecision == nil {
		return ""
	}
	parts := []string{"curia"}
	if latestDecision != nil && latestDecision.WinningMode != "" {
		parts = append(parts, "mode="+latestDecision.WinningMode)
	}
	if latestDecision != nil && latestDecision.Arbitrated {
		if latestDecision.ArbitratorID != "" {
			parts = append(parts, "arbitrated="+latestDecision.ArbitratorID)
		} else {
			parts = append(parts, "arbitrated=true")
		}
	}
	if latestDebate != nil && latestDebate.DisputeClass != "" && latestDebate.DisputeClass != "none" {
		parts = append(parts, "dispute="+latestDebate.DisputeClass)
	}
	return strings.Join(parts, " ")
}

func parseQueueArgs(args []string) (statusFilter string, modeFilter string, subcommand string, subArg string, raw bool, err error) {
	subcommand = "list"
	expectJobID := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "list":
			subcommand = "list"
			expectJobID = false
		case "show", "inspect", "cancel", "tail", "attach":
			subcommand = args[i]
			expectJobID = true
		case "--status":
			i++
			if i >= len(args) {
				return "", "", "", "", false, fmt.Errorf("--status requires a value")
			}
			statusFilter = args[i]
		case "--mode":
			i++
			if i >= len(args) {
				return "", "", "", "", false, fmt.Errorf("--mode requires a value")
			}
			modeFilter = args[i]
		case "--raw":
			raw = true
		default:
			if expectJobID && subArg == "" {
				subArg = args[i]
				expectJobID = false
				continue
			}
			return "", "", "", "", false, fmt.Errorf("unknown queue argument %q", args[i])
		}
	}
	if expectJobID || ((subcommand == "show" || subcommand == "inspect" || subcommand == "cancel" || subcommand == "tail" || subcommand == "attach") && subArg == "") {
		return "", "", "", "", false, fmt.Errorf("tagit queue %s requires a job id", subcommand)
	}
	return statusFilter, modeFilter, subcommand, subArg, raw, nil
}

func filterQueueRequests(requests []queue.Request, statusFilter, modeFilter string) []queue.Request {
	if statusFilter == "" && modeFilter == "" {
		return requests
	}
	filtered := make([]queue.Request, 0, len(requests))
	for _, req := range requests {
		if statusFilter != "" && string(req.Status) != statusFilter {
			continue
		}
		if modeFilter != "" {
			mode := "direct"
			if req.GraphFile != "" || req.Graph != nil {
				mode = "graph"
			}
			if mode != modeFilter {
				continue
			}
		}
		filtered = append(filtered, req)
	}
	return filtered
}

func queueTailEventLabel(typ events.Type) string {
	switch typ {
	case events.TypeRelayNodeStarted:
		return "node-start"
	case events.TypeRelayNodeCompleted:
		return "node-done"
	case events.TypeWorkspacePrepared:
		return "workspace"
	case events.TypeRuntimeStarted:
		return "runtime-start"
	case events.TypeRuntimeStdoutCaptured:
		return "output"
	case events.TypeRuntimeExited:
		return "runtime-exit"
	case events.TypeApprovalRequested:
		return "approval"
	case events.TypeDangerousCommandDetected:
		return "dangerous"
	case events.TypeHighRiskChangeDetected:
		return "high-risk"
	case events.TypeDelegationRequested:
		return "delegate"
	case events.TypeExecutionCompletedDetected:
		return "done"
	case events.TypeParseWarning:
		return "parse-warning"
	case events.TypeSemanticReportProduced:
		return "semantic"
	case events.TypeSemanticApprovalRecommended:
		return "approval-recommend"
	case events.TypeCuriaPromotionRecommended:
		return "curia-recommend"
	case events.TypePlanApplyRejected, events.TypePlanApplied, events.TypePlanRolledBack:
		return "plan"
	case events.TypeTaskStateChanged:
		return "task"
	default:
		return string(typ)
	}
}

func payloadString(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	value, ok := payload[key]
	if !ok {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}

func payloadInt(payload map[string]any, key string) int {
	if payload == nil {
		return 0
	}
	value, ok := payload[key]
	if !ok {
		return 0
	}
	switch typed := value.(type) {
	case int:
		return typed
	case int32:
		return int(typed)
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		n, _ := typed.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(typed))
		return n
	default:
		return 0
	}
}

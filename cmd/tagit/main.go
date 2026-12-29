package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/liliang-cn/tagit/internal/agents"
	"github.com/liliang-cn/tagit/internal/api"
	"github.com/liliang-cn/tagit/internal/artifacts"
	"github.com/liliang-cn/tagit/internal/domain"
	"github.com/liliang-cn/tagit/internal/history"
	"github.com/liliang-cn/tagit/internal/policy"
	"github.com/liliang-cn/tagit/internal/queue"
	runsvc "github.com/liliang-cn/tagit/internal/run"
	"github.com/liliang-cn/tagit/internal/scheduler"
	"github.com/liliang-cn/tagit/internal/sqliteutil"
	storepkg "github.com/liliang-cn/tagit/internal/store"
	"github.com/liliang-cn/tagit/internal/syncdb"
	"github.com/liliang-cn/tagit/internal/tagitpath"
	"github.com/liliang-cn/tagit/internal/taskstore"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}

	registry, err := agents.DefaultRegistry()
	if err != nil {
		return fmt.Errorf("load default agent registry: %w", err)
	}
	registry.SetUserConfigPath(agents.DefaultUserConfigPath())
	if err := registry.LoadUserConfig(registry.UserConfigPath()); err != nil {
		return fmt.Errorf("load user agent config: %w", err)
	}

	switch args[0] {
	case "-h", "--help":
		if len(args) > 2 && strings.EqualFold(strings.TrimSpace(args[1]), "debug") {
			printTopicUsage("debug " + args[2])
			return nil
		}
		if len(args) > 1 {
			printTopicUsage(args[1])
			return nil
		}
		printUsage()
		return nil
	case "help":
		return fmt.Errorf(`"tagit help" has been removed; use "tagit --help" or "tagit <command> --help"`)
	case "approve":
		if handled, err := handleTopicHelp("approve", args[1:]); handled {
			return err
		}
		return runQueueDecision(ctx, true, args[1:])
	case "cancel":
		if handled, err := handleTopicHelp("cancel", args[1:]); handled {
			return err
		}
		return runQueueCancel(ctx, args[1:])
	case "check":
		if handled, err := handleTopicHelp("check", args[1:]); handled {
			return err
		}
		return runCheck(ctx, args[1:])
	case "debug":
		return runDebug(ctx, registry, args[1:])
	case "agent", "agents":
		return runAgents(ctx, registry, args[1:])
	case "artifact", "artifacts":
		return runArtifacts(ctx, args[1:])
	case "curia":
		return runCuria(ctx, args[1:])
	case "graph":
		return runGraph(ctx, registry, args[1:])
	case "event", "events":
		return runEvents(ctx, args[1:])
	case "policy":
		return runPolicy(ctx, args[1:])
	case "plan", "plans":
		return runPlans(ctx, args[1:])
	case "queue":
		return runQueue(ctx, args[1:])
	case "result", "results":
		return runResults(ctx, args[1:])
	case "replay":
		if handled, err := handleTopicHelp("replay", args[1:]); handled {
			return err
		}
		return runReplay(ctx, args[1:])
	case "recover":
		if handled, err := handleTopicHelp("recover", args[1:]); handled {
			return err
		}
		return runRecover(ctx, args[1:])
	case "reject":
		if handled, err := handleTopicHelp("reject", args[1:]); handled {
			return err
		}
		return runQueueDecision(ctx, false, args[1:])
	case "acp":
		return runAcp(ctx, args[1:])
	case "mcp":
		if handled, err := handleTopicHelp("mcp", args[1:]); handled {
			return err
		}
		return runMCP(ctx, args[1:])
	case "start":
		if handled, err := handleTopicHelp("start", args[1:]); handled {
			return err
		}
		return runStart(args[1:])
	case "stop":
		if handled, err := handleTopicHelp("stop", args[1:]); handled {
			return err
		}
		return runStop()
	case "status":
		if handled, err := handleTopicHelp("status", args[1:]); handled {
			return err
		}
		return runStatus(ctx)
	case "ui":
		return runUI(ctx, args[1:])
	case "submit", "tell", "ask":
		return fmt.Errorf("%q has been removed; use \"tagit run\" instead", args[0])
	case "session", "sessions":
		return runSessions(ctx, args[1:])
	case "task", "tasks":
		return runTasks(ctx, args[1:])
	case "workspace", "workspaces":
		return runWorkspaces(ctx, args[1:])
	case "run":
		return runPrompt(ctx, registry, args[1:])
	default:
		return runPrompt(ctx, registry, args)
	}
}

func runPrompt(ctx context.Context, registry *agents.Registry, args []string) error {
	if len(args) > 0 && isHelpArg(args[0]) {
		printTopicUsage("run")
		return nil
	}
	req, err := parseRunArgs(args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(req.PromptFile) != "" {
		req.Prompt, err = readPromptFile(req.PromptFile)
		if err != nil {
			return err
		}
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

	if err := ensureDaemonAvailable(
		func() bool { return api.NewClient(req.WorkingDir).Available() },
		func() bool {
			running, _ := daemonStatus()
			return running
		},
		runStop,
		func() error { return runStart(nil) },
		5*time.Second,
		100*time.Millisecond,
	); err != nil {
		return err
	}

	resp, err := api.NewClient(req.WorkingDir).Submit(ctx, api.SubmitRequest{
		GraphFile:           "",
		Prompt:              req.Prompt,
		Mode:                req.Mode,
		StarterAgent:        req.StarterAgent,
		Delegates:           req.Delegates,
		WorkingDir:          req.WorkingDir,
		PolicyOverride:      req.PolicyOverride,
		PolicyOverrideActor: req.OverrideActor,
		Continuous:          req.Continuous,
		MaxRounds:           req.MaxRounds,
	})
	if err != nil {
		return err
	}
	if req.Detach {
		fmt.Printf("submitted to daemon id=%s agent=%s with=%s\n", resp.JobID, req.StarterAgent, strings.Join(req.Delegates, ","))
		return nil
	}
	fmt.Printf("job=%s agent=%s with=%s\n", resp.JobID, req.StarterAgent, strings.Join(req.Delegates, ","))
	finalResp, err := followRunJob(ctx, api.NewClient(req.WorkingDir), resp.JobID, req.Verbose)
	if err != nil {
		return err
	}
	sessionID := strings.TrimSpace(finalResp.Job.SessionID)
	if sessionID == "" && finalResp.Session != nil {
		sessionID = strings.TrimSpace(finalResp.Session.ID)
	}
	if sessionID != "" {
		resultResp, err := api.NewClient(req.WorkingDir).ResultShow(ctx, sessionID)
		if err == nil {
			return printResultShow(resultResp)
		}
	}
	return nil
}

func ensureDaemonAvailable(check func() bool, isRunning func() bool, stop func() error, start func() error, timeout, interval time.Duration) error {
	if check() {
		return nil
	}
	if isRunning != nil && isRunning() {
		if stop != nil {
			if err := stop(); err != nil {
				return err
			}
		}
	}
	if err := start(); err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return nil
		}
		time.Sleep(interval)
	}
	return fmt.Errorf("tagitd did not become ready within %s", timeout)
}

func followRunJob(ctx context.Context, client *api.Client, jobID string, raw bool) (api.QueueInspectResponse, error) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var lastLine string
	var lastHeartbeat string
	seenEvents := map[string]struct{}{}
	for {
		resp, err := client.QueueInspect(ctx, jobID, raw)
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

func runGraph(ctx context.Context, registry *agents.Registry, args []string) error {
	if handled, err := handleSubtopicHelp("graph", args); handled {
		return err
	}
	if len(args) == 0 || args[0] != "run" {
		return fmt.Errorf("unknown graph subcommand")
	}
	var filePath string
	var workingDir string
	var continuous bool
	var maxRounds int
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--file":
			i++
			if i >= len(args) {
				return fmt.Errorf("--file requires a value")
			}
			filePath = args[i]
		case "--cwd":
			i++
			if i >= len(args) {
				return fmt.Errorf("--cwd requires a value")
			}
			workingDir = args[i]
		case "--continuous":
			continuous = true
		case "--max-rounds":
			i++
			if i >= len(args) {
				return fmt.Errorf("--max-rounds requires a value")
			}
			n, convErr := strconv.Atoi(args[i])
			if convErr != nil || n <= 0 {
				return fmt.Errorf("--max-rounds requires a positive integer")
			}
			maxRounds = n
		default:
			return fmt.Errorf("unknown graph run argument %q", args[i])
		}
	}
	if filePath == "" {
		return fmt.Errorf("graph file is required")
	}
	graphReq, err := runsvc.LoadGraphRequest(filePath)
	if err != nil {
		return err
	}
	if workingDir != "" {
		graphReq.WorkingDir = workingDir
	}
	graphReq.Continuous = continuous
	graphReq.MaxRounds = maxRounds
	if graphReq.WorkingDir == "" {
		graphReq.WorkingDir, err = os.Getwd()
		if err != nil {
			return fmt.Errorf("get working directory: %w", err)
		}
	}

	client := api.NewClient(graphReq.WorkingDir)
	if client.Available() {
		nodes := make([]api.GraphSubmitNode, 0, len(graphReq.Nodes))
		for _, node := range graphReq.Nodes {
			nodes = append(nodes, api.GraphSubmitNode{
				ID:              node.ID,
				Title:           node.Title,
				Agent:           node.Agent,
				Strategy:        string(node.Strategy),
				Dependencies:    node.Dependencies,
				Senators:        node.Senators,
				Quorum:          node.Quorum,
				ArbitrationMode: node.ArbitrationMode,
				Arbitrator:      node.Arbitrator,
			})
		}
		resp, err := client.Submit(ctx, api.SubmitRequest{
			GraphFile: "",
			Graph: &api.GraphSubmitRequest{
				Prompt: graphReq.Prompt,
				Nodes:  nodes,
			},
			Prompt:     graphReq.Prompt,
			WorkingDir: graphReq.WorkingDir,
			Continuous: graphReq.Continuous,
			MaxRounds:  graphReq.MaxRounds,
		})
		if err != nil {
			return err
		}
		fmt.Printf("submitted graph to daemon id=%s nodes=%d\n", resp.JobID, len(nodes))
		return nil
	}

	svc := runsvc.NewService(registry)
	svc.SetControlDir(tagitpath.HomeDir())
	return svc.RunGraph(ctx, graphReq, os.Stdout)
}

func runAcp(ctx context.Context, args []string) error {
	if handled, err := handleSubtopicHelp("acp", args); handled {
		return err
	}
	if len(args) < 1 || args[0] != "status" {
		return fmt.Errorf("usage: tagit acp status")
	}

	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}

	client := api.NewClient(wd)
	if !client.Available() {
		// Daemon not running, so ACP is not enabled.
		fmt.Println(`{"enabled": false, "port": 0}`)
		return nil
	}

	status, err := client.AcpStatus(ctx)
	if err != nil {
		return fmt.Errorf("get acp status: %w", err)
	}

	raw, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal acp status: %w", err)
	}

	fmt.Println(string(raw))
	return nil
}

func runStatus(ctx context.Context) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	_ = syncWorkspace(ctx, wd)
	controlDir := tagitpath.HomeDir()

	client := api.NewClient(wd)
	queueStore := preferredQueueStore(controlDir)
	sessionStore := preferredHistoryStore(controlDir)
	artifactStore := preferredArtifactStore(controlDir)
	eventStore := preferredEventStore(controlDir)

	daemonMode := "control-plane-local"
	queueCount := 0
	sessionCount := 0
	artifactCount := 0
	rageReviewCount := 0
	eventCount := 0
	activeLeaseCount := 0
	releasedLeaseCount := 0
	recoveredLeaseCount := 0
	pendingApprovalCount := 0
	recoverableSessionCount := 0
	preparedWorkspaceCount := 0
	releasedWorkspaceCount := 0
	reclaimedWorkspaceCount := 0
	mergedWorkspaceCount := 0
	sqlitePath := sqliteutil.DBPath(controlDir)
	sqliteBytes := int64(0)
	sqliteEnabled := false
	uiURL := ""
	memoryMode := ""
	memoryTarget := ""

	if client.Available() {
		daemonMode = "daemon-api"
		if status, err := client.Status(ctx); err == nil {
			queueCount = status.QueueItems
			sessionCount = status.Sessions
			artifactCount = status.Artifacts
			rageReviewCount = status.RageReviews
			eventCount = status.Events
			activeLeaseCount = status.ActiveLeases
			releasedLeaseCount = status.ReleasedLeases
			recoveredLeaseCount = status.RecoveredLeases
			pendingApprovalCount = status.PendingApprovalTasks
			recoverableSessionCount = status.RecoverableSessions
			preparedWorkspaceCount = status.PreparedWorkspaces
			releasedWorkspaceCount = status.ReleasedWorkspaces
			reclaimedWorkspaceCount = status.ReclaimedWorkspaces
			mergedWorkspaceCount = status.MergedWorkspaces
			sqliteEnabled = status.SQLiteEnabled
			sqlitePath = status.SQLitePath
			sqliteBytes = status.SQLiteBytes
			uiURL = status.UIURL
			if status.MemoryBackend != nil {
				memoryMode = status.MemoryBackend.Mode
				memoryTarget = status.MemoryBackend.Target
			}
		}
	} else {
		if items, err := queueStore.List(ctx); err == nil {
			queueCount = len(items)
		}
		if items, err := sessionStore.List(ctx); err == nil {
			sessionCount = len(items)
		}
		if items, err := artifactStore.List(ctx, ""); err == nil {
			artifactCount = len(items)
			for _, item := range items {
				if item.Kind == domain.ArtifactKindRageReview {
					rageReviewCount++
				}
			}
		}
	}
	if !client.Available() {
		if items, err := eventStore.ListEvents(ctx, storepkg.EventFilter{}); err == nil {
			eventCount = len(items)
		}
		if info, err := os.Stat(sqlitePath); err == nil {
			sqliteEnabled = true
			sqliteBytes = info.Size()
		}
		if leaseStore, err := scheduler.NewLeaseStore(controlDir); err == nil {
			if items, err := leaseStore.ListByStatus(ctx, scheduler.LeaseStatusActive); err == nil {
				activeLeaseCount = len(items)
				for _, item := range items {
					pendingApprovalCount += len(item.PendingApprovalTaskIDs)
				}
			}
			if items, err := leaseStore.ListByStatus(ctx, scheduler.LeaseStatusReleased); err == nil {
				releasedLeaseCount = len(items)
			}
			if items, err := leaseStore.ListByStatus(ctx, scheduler.LeaseStatusRecovered); err == nil {
				recoveredLeaseCount = len(items)
				for _, item := range items {
					pendingApprovalCount += len(item.PendingApprovalTaskIDs)
				}
			}
		}
		if items, err := listControlPlaneWorkspaces(ctx, sessionStore); err == nil {
			for _, item := range items {
				switch item.Status {
				case "prepared":
					preparedWorkspaceCount++
				case "released":
					releasedWorkspaceCount++
				case "reclaimed":
					reclaimedWorkspaceCount++
				case "merged":
					mergedWorkspaceCount++
				}
			}
		}
		if items, err := scheduler.RecoverableSessions(ctx, controlDir); err == nil {
			recoverableSessionCount = len(items)
		}
	}

	daemonRunning, daemonPID := daemonStatus()
	fmt.Printf("daemon_running=%t\n", daemonRunning)
	fmt.Printf("daemon_pid=%d\n", daemonPID)
	fmt.Printf("mode=%s\n", daemonMode)
	fmt.Printf("queue_items=%d\n", queueCount)
	fmt.Printf("sessions=%d\n", sessionCount)
	fmt.Printf("artifacts=%d\n", artifactCount)
	fmt.Printf("rage_reviews=%d\n", rageReviewCount)
	fmt.Printf("events=%d\n", eventCount)
	fmt.Printf("active_leases=%d\n", activeLeaseCount)
	fmt.Printf("released_leases=%d\n", releasedLeaseCount)
	fmt.Printf("recovered_leases=%d\n", recoveredLeaseCount)
	fmt.Printf("pending_approval_tasks=%d\n", pendingApprovalCount)
	fmt.Printf("recoverable_sessions=%d\n", recoverableSessionCount)
	fmt.Printf("prepared_workspaces=%d\n", preparedWorkspaceCount)
	fmt.Printf("released_workspaces=%d\n", releasedWorkspaceCount)
	fmt.Printf("reclaimed_workspaces=%d\n", reclaimedWorkspaceCount)
	fmt.Printf("merged_workspaces=%d\n", mergedWorkspaceCount)
	fmt.Printf("sqlite_enabled=%t\n", sqliteEnabled)
	fmt.Printf("sqlite_path=%s\n", filepath.Clean(sqlitePath))
	fmt.Printf("sqlite_bytes=%d\n", sqliteBytes)
	if uiURL != "" {
		fmt.Printf("ui_url=%s\n", uiURL)
	}
	if memoryMode != "" {
		fmt.Printf("memory_mode=%s\n", memoryMode)
		if memoryTarget != "" {
			fmt.Printf("memory_target=%s\n", memoryTarget)
		}
	}
	return nil
}

func preferredHistoryStore(workDir string) history.Backend {
	controlDir := tagitpath.HomeDir()
	sqliteStore, err := history.NewSQLiteStore(controlDir)
	if err == nil {
		return sqliteStore
	}
	return history.NewStore(controlDir)
}

func preferredEventStore(workDir string) storepkg.EventStore {
	controlDir := tagitpath.HomeDir()
	sqliteStore, err := storepkg.NewSQLiteEventStore(controlDir)
	if err == nil {
		return sqliteStore
	}
	return storepkg.NewFileEventStore(controlDir)
}

func preferredTaskStore(workDir string) storepkg.TaskStore {
	controlDir := tagitpath.HomeDir()
	sqliteStore, err := taskstore.NewSQLiteStore(controlDir)
	if err == nil {
		return sqliteStore
	}
	return taskstore.NewStore(controlDir)
}

func preferredArtifactStore(workDir string) artifacts.Backend {
	controlDir := tagitpath.HomeDir()
	sqliteStore, err := artifacts.NewSQLiteStore(controlDir)
	if err == nil {
		return sqliteStore
	}
	return artifacts.NewFileStore(controlDir)
}

func preferredQueueStore(workDir string) queue.Backend {
	controlDir := tagitpath.HomeDir()
	fileStore := queue.NewStore(controlDir)
	sqliteStore, err := queue.NewSQLiteStore(controlDir)
	if err == nil {
		return queue.NewMirrorStore(sqliteStore, fileStore)
	}
	return fileStore
}

func syncWorkspace(ctx context.Context, workDir string) error {
	_ = workDir
	return syncdb.NewWorkspace(tagitpath.HomeDir()).Run(ctx)
}

func parseRunArgs(args []string) (runsvc.Request, error) {
	req := runsvc.Request{}
	var promptFlagSet bool
	var promptFileFlagSet bool

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--agent":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("--agent requires a value")
			}
			req.StarterAgent = args[i]
		case "--cwd":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("--cwd requires a value")
			}
			req.WorkingDir = args[i]
		case "--with", "--delegate":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("%s requires a value", args[i-1])
			}
			for _, part := range strings.Split(args[i], ",") {
				part = strings.TrimSpace(part)
				if part != "" {
					req.Delegates = append(req.Delegates, part)
				}
			}
		case "--continuous":
			req.Continuous = true
		case "--mode":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("--mode requires a value")
			}
			req.Mode = runsvc.NormalizeMode(args[i])
			if req.Mode != "" && req.Mode != runsvc.RunModeCollab && req.Mode != runsvc.RunModeSenate && req.Mode != runsvc.RunModeRage {
				return runsvc.Request{}, fmt.Errorf("unsupported run mode %q", args[i])
			}
		case "--detach", "-d":
			req.Detach = true
		case "--follow", "-f":
			req.Detach = false
		case "--verbose":
			req.Verbose = true
		case "--policy-override":
			req.PolicyOverride = true
		case "--override-actor":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("--override-actor requires a value")
			}
			req.OverrideActor = args[i]
		case "--prompt":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("--prompt requires a value")
			}
			req.Prompt = args[i]
			promptFlagSet = true
		case "--prompt-file":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("--prompt-file requires a value")
			}
			req.PromptFile = strings.TrimSpace(args[i])
			if req.PromptFile == "" {
				return runsvc.Request{}, fmt.Errorf("--prompt-file requires a non-empty path")
			}
			promptFileFlagSet = true
		case "--max-rounds":
			i++
			if i >= len(args) {
				return runsvc.Request{}, fmt.Errorf("--max-rounds requires a value")
			}
			n, convErr := strconv.Atoi(args[i])
			if convErr != nil || n <= 0 {
				return runsvc.Request{}, fmt.Errorf("--max-rounds requires a positive integer")
			}
			req.MaxRounds = n
		default:
			return runsvc.Request{}, fmt.Errorf("unexpected positional argument %q; use --prompt or --prompt-file", args[i])
		}
	}

	if promptFlagSet && promptFileFlagSet {
		return runsvc.Request{}, fmt.Errorf("provide only one of --prompt or --prompt-file")
	}
	if !promptFlagSet && !promptFileFlagSet {
		return runsvc.Request{}, fmt.Errorf("one of --prompt or --prompt-file is required")
	}
	if promptFlagSet && strings.TrimSpace(req.Prompt) == "" {
		return runsvc.Request{}, fmt.Errorf("--prompt requires a non-empty value")
	}
	if req.PolicyOverride && req.OverrideActor == "" {
		req.OverrideActor = policy.OverrideActor()
	}
	return req, nil
}

func readPromptFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read prompt file %q: %w", path, err)
	}
	prompt := string(data)
	if strings.TrimSpace(prompt) == "" {
		return "", fmt.Errorf("prompt file %q is empty", path)
	}
	return prompt, nil
}

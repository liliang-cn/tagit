package main

import (
	"fmt"
	"strings"
)

func handleTopicHelp(topic string, args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	if strings.TrimSpace(args[0]) == "help" {
		return true, fmt.Errorf(`"tagit %s help" has been removed; use "tagit %s --help"`, topic, topic)
	}
	if isHelpArg(args[0]) {
		printTopicUsage(topic)
		return true, nil
	}
	return false, nil
}

func handleSubtopicHelp(topic string, args []string) (bool, error) {
	if len(args) > 0 {
		if strings.TrimSpace(args[0]) == "help" {
			return true, fmt.Errorf(`"tagit %s help" has been removed; use "tagit %s --help"`, topic, topic)
		}
		if isHelpArg(args[0]) {
			printTopicUsage(topic)
			return true, nil
		}
	}
	if len(args) > 1 {
		if strings.TrimSpace(args[1]) == "help" {
			return true, fmt.Errorf(`"tagit %s %s help" has been removed; use "tagit %s %s --help"`, topic, args[0], topic, args[0])
		}
		if isHelpArg(args[1]) {
			printTopicUsage(topic + " " + args[0])
			return true, nil
		}
	}
	return false, nil
}

func printUsage() {
	fmt.Println("tagit usage:")
	fmt.Println("  tagit <command> [subcommand] [flags]")
	fmt.Println("")
	fmt.Println("Core:")
	fmt.Println("  tagit --help")
	fmt.Println("  tagit check [job_id] [--raw]")
	fmt.Println(`  tagit run (--prompt "<prompt>" | --prompt-file <path>) [--mode <collab|senate|rage>] [--agent <id>] [--with <id,...>] [--cwd <dir>] [--continuous] [--max-rounds <n>] [-d] [-f] [--verbose] [--policy-override] [--override-actor <id>]`)
	fmt.Println("  tagit status")
	fmt.Println("  tagit result show <session_id>")
	fmt.Println("  tagit <command> --help")
	fmt.Println("")
	fmt.Println("Daemon Control:")
	fmt.Println("  tagit start [--acp-port <port>] [--ui-addr <addr>]")
	fmt.Println("  tagit stop")
	fmt.Println("  tagit ui [--no-open]")
	fmt.Println("  tagit acp status")
	fmt.Println("  tagit mcp [--cwd <dir>] [--read-only] [--no-memory] [--http <addr>]")
	fmt.Println("")
	fmt.Println("Management:")
	fmt.Println("  agent       manage coding-agent profiles")
	fmt.Println("  queue       inspect and control daemon jobs")
	fmt.Println("  artifact    inspect stored artifacts")
	fmt.Println("  debug       inspect sessions, tasks, artifacts, events, plans, and workspaces")
	fmt.Println("")
	fmt.Println("Debug:")
	fmt.Println("  graph                    run multi-agent graph")
	fmt.Println("  replay                   replay a session")
	fmt.Println("  recover                  recover a session")
	fmt.Println("")
	fmt.Println("Shortcuts:")
	fmt.Println("  tagit approve <job_id>")
	fmt.Println("  tagit reject <job_id>")
	fmt.Println("")
	fmt.Println("Examples:")
	fmt.Println("  tagit")
	fmt.Println("  tagit check")
	fmt.Println("  tagit queue --help")
	fmt.Println("  tagit agent --help")
	fmt.Println(`  tagit agent add my-codex "My Codex" /usr/bin/codex --arg exec --arg --full-auto --arg {prompt} --pty`)
	fmt.Println(`  tagit run --prompt "build a feature" --agent my-codex --with my-gemini,my-copilot`)
	fmt.Println(`  tagit run --prompt-file ./prompt.txt --agent my-codex`)
	fmt.Println(`  tagit run --mode collab --prompt "build a feature" --agent my-codex --with my-gemini,my-copilot`)
	fmt.Println(`  tagit run --mode senate --prompt "build a feature" --agent my-codex --with my-gemini,my-copilot`)
	fmt.Println(`  tagit run --mode rage --prompt "keep going until the feature is actually complete" --agent my-codex`)
	fmt.Println(`  tagit run --prompt "build a feature" --agent my-codex --with my-gemini,my-copilot -d`)
	fmt.Println(`  tagit run --prompt "build a feature" --agent my-codex --with my-gemini,my-copilot --verbose`)
}

func printTopicUsage(topic string) {
	switch strings.ToLower(strings.TrimSpace(topic)) {
	case "acp":
		fmt.Println("tagit acp usage:")
		fmt.Println("  tagit acp status")
	case "acp status":
		fmt.Println("tagit acp status usage:")
		fmt.Println("  tagit acp status")
	case "mcp":
		fmt.Println("tagit mcp usage:")
		fmt.Println("  tagit mcp [--cwd <dir>] [--read-only] [--no-memory]")
		fmt.Println("  tagit mcp --http <addr> [--token <token>] [--cwd <dir>] [--read-only]")
		fmt.Println("")
		fmt.Println("Serves TagIt over the Model Context Protocol so any MCP client")
		fmt.Println("(OpenClaw, Claude Code, Codex, ...) can submit and watch runs as tools.")
		fmt.Println("Requires a running daemon (tagit start).")
		fmt.Println("")
		fmt.Println("  --cwd <dir>     default repository for calls that omit one")
		fmt.Println("  --read-only     expose only inspection tools (no submit/cancel/note)")
		fmt.Println("  --no-memory     do not expose the cross-agent memory tools")
		fmt.Println("  --http <addr>   serve streamable HTTP on <addr> instead of stdio, for")
		fmt.Println("                  clients on another host that cannot spawn this process")
		fmt.Println("  --token <tok>   bearer token for --http; prefer $TAGIT_MCP_TOKEN, since a")
		fmt.Println("                  token on the command line is visible in ps. Required:")
		fmt.Println("                  these tools run coding agents on this machine.")
	case "agent", "agents":
		fmt.Println("tagit agent usage:")
		fmt.Println("  tagit agent list")
		fmt.Println("  tagit agent detect [--add] [--prune]")
		fmt.Println("  tagit agent add <id> <name> <path> [--arg <arg>] [--alias <a1,a2>] [--pty] [--mcp] [--json]")
		fmt.Println("  tagit agent remove <id>")
		fmt.Println("  tagit agent inspect <id>")
	case "agent add":
		fmt.Println("tagit agent add usage:")
		fmt.Println("  tagit agent add <id> <name> <path> [--arg <arg>] [--alias <a1,a2>] [--pty] [--mcp] [--json]")
	case "agent remove":
		fmt.Println("tagit agent remove usage:")
		fmt.Println("  tagit agent remove <id>")
	case "agent inspect":
		fmt.Println("tagit agent inspect usage:")
		fmt.Println("  tagit agent inspect <id>")
	case "artifact", "artifacts":
		fmt.Println("tagit artifact usage:")
		fmt.Println("  tagit artifact list [--session <session_id>] [--kind <kind>]")
		fmt.Println("  tagit artifact show <artifact_id>")
	case "artifact list":
		fmt.Println("tagit artifact list usage:")
		fmt.Println("  tagit artifact list [--session <session_id>] [--kind <kind>]")
	case "artifact show":
		fmt.Println("tagit artifact show usage:")
		fmt.Println("  tagit artifact show <artifact_id>")
	case "event", "events":
		fmt.Println("tagit event usage:")
		fmt.Println("  tagit event list [--session <session_id>] [--task <task_id>] [--type <event_type>]")
		fmt.Println("  tagit event show <event_id>")
	case "event list":
		fmt.Println("tagit event list usage:")
		fmt.Println("  tagit event list [--session <session_id>] [--task <task_id>] [--type <event_type>]")
	case "event show":
		fmt.Println("tagit event show usage:")
		fmt.Println("  tagit event show <event_id>")
	case "plan", "plans":
		fmt.Println("tagit plan usage:")
		fmt.Println("  tagit plan inbox [--session <session_id>]")
		fmt.Println("  tagit plan inspect <artifact_id>")
		fmt.Println("  tagit plan preview <session_id> <task_id> <artifact_id>")
		fmt.Println("  tagit plan apply <session_id> <task_id> <artifact_id> [--dry-run] [--policy-override] [--override-actor <name>]")
		fmt.Println("  tagit plan rollback <session_id> <task_id> <artifact_id>")
		fmt.Println("  tagit plan approve <artifact_id>")
		fmt.Println("  tagit plan reject <artifact_id>")
	case "plan inbox":
		fmt.Println("tagit plan inbox usage:")
		fmt.Println("  tagit plan inbox [--session <session_id>]")
	case "plan inspect":
		fmt.Println("tagit plan inspect usage:")
		fmt.Println("  tagit plan inspect <artifact_id>")
	case "plan preview":
		fmt.Println("tagit plan preview usage:")
		fmt.Println("  tagit plan preview <session_id> <task_id> <artifact_id>")
	case "plan apply":
		fmt.Println("tagit plan apply usage:")
		fmt.Println("  tagit plan apply <session_id> <task_id> <artifact_id> [--dry-run] [--policy-override] [--override-actor <name>]")
	case "plan rollback":
		fmt.Println("tagit plan rollback usage:")
		fmt.Println("  tagit plan rollback <session_id> <task_id> <artifact_id>")
	case "plan approve":
		fmt.Println("tagit plan approve usage:")
		fmt.Println("  tagit plan approve <artifact_id>")
	case "plan reject":
		fmt.Println("tagit plan reject usage:")
		fmt.Println("  tagit plan reject <artifact_id>")
	case "queue":
		fmt.Println("tagit queue usage:")
		fmt.Println("  tagit queue list [--status <status>] [--mode <direct|graph>]")
		fmt.Println("  tagit queue show <job_id>")
		fmt.Println("  tagit queue inspect <job_id>")
		fmt.Println("  tagit queue attach <job_id> [--raw]")
		fmt.Println("  tagit queue tail <job_id> [--raw]")
		fmt.Println("  tagit queue cancel <job_id>")
	case "queue list":
		fmt.Println("tagit queue list usage:")
		fmt.Println("  tagit queue list [--status <status>] [--mode <direct|graph>]")
	case "queue show":
		fmt.Println("tagit queue show usage:")
		fmt.Println("  tagit queue show <job_id>")
	case "queue inspect":
		fmt.Println("tagit queue inspect usage:")
		fmt.Println("  tagit queue inspect <job_id>")
	case "queue attach":
		fmt.Println("tagit queue attach usage:")
		fmt.Println("  tagit queue attach <job_id> [--raw]")
	case "queue tail":
		fmt.Println("tagit queue tail usage:")
		fmt.Println("  tagit queue tail <job_id> [--raw]")
	case "queue cancel":
		fmt.Println("tagit queue cancel usage:")
		fmt.Println("  tagit queue cancel <job_id>")
	case "result", "results":
		fmt.Println("tagit result usage:")
		fmt.Println("  tagit result show <session_id>")
	case "result show":
		fmt.Println("tagit result show usage:")
		fmt.Println("  tagit result show <session_id>")
	case "debug":
		fmt.Println("tagit debug usage:")
		fmt.Println("  tagit debug session <subcommand>")
		fmt.Println("  tagit debug task <subcommand>")
		fmt.Println("  tagit debug artifact <subcommand>")
		fmt.Println("  tagit debug event <subcommand>")
		fmt.Println("  tagit debug plan <subcommand>")
		fmt.Println("  tagit debug workspace <subcommand>")
		fmt.Println("  tagit debug graph run --file <graph.json>")
		fmt.Println("  tagit debug curia reputation [--reviewer <agent_id>]")
		fmt.Println(`  tagit debug policy check --agent <id> --prompt "<prompt>"`)
		fmt.Println("  tagit debug replay <session_id>")
		fmt.Println("  tagit debug recover")
	case "debug session":
		printTopicUsage("session")
	case "debug task":
		printTopicUsage("task")
	case "debug artifact":
		printTopicUsage("artifact")
	case "debug event":
		printTopicUsage("event")
	case "debug plan":
		printTopicUsage("plan")
	case "debug workspace":
		printTopicUsage("workspace")
	case "debug graph":
		printTopicUsage("graph")
	case "debug curia":
		printTopicUsage("curia")
	case "debug policy":
		printTopicUsage("policy")
	case "debug replay":
		printTopicUsage("replay")
	case "debug recover":
		printTopicUsage("recover")
	case "session", "sessions":
		fmt.Println("tagit session usage:")
		fmt.Println("  tagit session list")
		fmt.Println("  tagit session show <session_id>")
		fmt.Println("  tagit session inspect <session_id>")
		fmt.Println("  tagit session curia <session_id>")
	case "session list":
		fmt.Println("tagit session list usage:")
		fmt.Println("  tagit session list")
	case "session show":
		fmt.Println("tagit session show usage:")
		fmt.Println("  tagit session show <session_id>")
	case "session inspect":
		fmt.Println("tagit session inspect usage:")
		fmt.Println("  tagit session inspect <session_id>")
	case "session curia":
		fmt.Println("tagit session curia usage:")
		fmt.Println("  tagit session curia <session_id>")
	case "task", "tasks":
		fmt.Println("tagit task usage:")
		fmt.Println("  tagit task list [--session <session_id>]")
		fmt.Println("  tagit task show <task_id>")
		fmt.Println("  tagit task approve <task_id>")
		fmt.Println("  tagit task reject <task_id>")
	case "task list":
		fmt.Println("tagit task list usage:")
		fmt.Println("  tagit task list [--session <session_id>]")
	case "task show":
		fmt.Println("tagit task show usage:")
		fmt.Println("  tagit task show <task_id>")
	case "task approve":
		fmt.Println("tagit task approve usage:")
		fmt.Println("  tagit task approve <task_id>")
	case "task reject":
		fmt.Println("tagit task reject usage:")
		fmt.Println("  tagit task reject <task_id>")
	case "workspace", "workspaces":
		fmt.Println("tagit workspace usage:")
		fmt.Println("  tagit workspace list")
		fmt.Println("  tagit workspace show <session_id> <task_id>")
		fmt.Println("  tagit workspace cleanup")
		fmt.Println("  tagit workspace merge <session_id> <task_id>")
	case "workspace list":
		fmt.Println("tagit workspace list usage:")
		fmt.Println("  tagit workspace list")
	case "workspace show":
		fmt.Println("tagit workspace show usage:")
		fmt.Println("  tagit workspace show <session_id> <task_id>")
	case "workspace cleanup":
		fmt.Println("tagit workspace cleanup usage:")
		fmt.Println("  tagit workspace cleanup")
	case "workspace merge":
		fmt.Println("tagit workspace merge usage:")
		fmt.Println("  tagit workspace merge <session_id> <task_id>")
	case "graph":
		fmt.Println("tagit graph usage:")
		fmt.Println("  tagit debug graph run --file <graph.json> [--cwd <dir>] [--continuous] [--max-rounds <n>]")
	case "graph run":
		fmt.Println("tagit graph run usage:")
		fmt.Println("  tagit debug graph run --file <graph.json> [--cwd <dir>] [--continuous] [--max-rounds <n>]")
	case "curia":
		fmt.Println("tagit curia usage:")
		fmt.Println("  tagit debug curia reputation [--reviewer <agent_id>]")
	case "policy":
		fmt.Println("tagit policy usage:")
		fmt.Println(`  tagit policy check --agent <id> --prompt "<prompt>" [--with <id,...>] [--cwd <dir>]`)
	case "policy check":
		fmt.Println("tagit policy check usage:")
		fmt.Println(`  tagit policy check --agent <id> --prompt "<prompt>" [--with <id,...>] [--cwd <dir>]`)
	case "run":
		fmt.Println("tagit run usage:")
		fmt.Println(`  tagit run (--prompt "<prompt>" | --prompt-file <path>) [--mode <collab|senate|rage>] [--agent <id>] [--with <id,...>] [--cwd <dir>] [--continuous] [--max-rounds <n>] [-d] [-f] [--verbose] [--policy-override] [--override-actor <name>]`)
		fmt.Println("")
		fmt.Println("Flags:")
		fmt.Println("  --prompt <text>      task prompt")
		fmt.Println("  --prompt-file <path> read task prompt from a file")
		fmt.Println("  --mode <name>        orchestration mode: collab, senate, or rage")
		fmt.Println("  --agent <id>         starter agent ID (default: first available)")
		fmt.Println("  --with <id,...>      delegate agent IDs (comma-separated)")
		fmt.Println("  --cwd <dir>          working directory (default: current directory)")
		fmt.Println("  --continuous         run until completion or max rounds")
		fmt.Println("  --max-rounds <n>     maximum number of refinement rounds")
		fmt.Println("  -d, --detach         submit in background and return immediately")
		fmt.Println("  -f, --follow         follow output until terminal status (default)")
		fmt.Println("  --verbose            print per-node execution output")
		fmt.Println("  --policy-override    override safety policies")
		fmt.Println("  --override-actor <n> name of the actor performing the override")
		fmt.Println("")
		fmt.Println("default mode selection:")
		fmt.Println("  one agent -> rage")
		fmt.Println("  multiple agents -> senate")
		fmt.Println("")
		fmt.Println("collab mode:")
		fmt.Println("  Caesar/starter scopes work, delegates implement in separate worktrees, and Caesar reviews and merges.")
		fmt.Println("")
		fmt.Println("rage mode:")
		fmt.Println("  Single-agent only.")
		fmt.Println("  Runs as worker stop -> foreman inspect -> worker resume.")
		fmt.Println("  Defaults to 10000 rounds unless --max-rounds is set.")
	case "submit", "tell", "ask":
		fmt.Println(`  "submit", "tell", and "ask" were removed.`)
		fmt.Println(`  Use: tagit run --help`)
	case "replay":
		fmt.Println("tagit replay usage:")
		fmt.Println("  tagit replay <session_id>")
	case "recover":
		fmt.Println("tagit recover usage:")
		fmt.Println("  tagit recover")
	case "approve":
		fmt.Println("tagit approve usage:")
		fmt.Println("  tagit approve <job_id>")
	case "reject":
		fmt.Println("tagit reject usage:")
		fmt.Println("  tagit reject <job_id>")
	case "cancel":
		fmt.Println("tagit cancel usage:")
		fmt.Println("  tagit cancel <job_id>")
	case "check":
		fmt.Println("tagit check usage:")
		fmt.Println("  tagit check [job_id] [--raw]")
	case "start":
		fmt.Println("tagit start usage:")
		fmt.Println("  tagit start [--acp-port <port>]")
	case "stop":
		fmt.Println("tagit stop usage:")
		fmt.Println("  tagit stop")
	case "status":
		fmt.Println("tagit status usage:")
		fmt.Println("  tagit status")
	default:
		printUsage()
	}
}

func isHelpArg(value string) bool {
	switch strings.TrimSpace(value) {
	case "-h", "--help":
		return true
	default:
		return false
	}
}

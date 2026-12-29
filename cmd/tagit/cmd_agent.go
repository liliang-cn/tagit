package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/liliang-cn/tagit/internal/agents"
	"github.com/liliang-cn/tagit/internal/domain"
)

func runAgents(ctx context.Context, registry *agents.Registry, args []string) error {
	if handled, err := handleSubtopicHelp("agent", args); handled {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		profiles := registry.WithResolvedAvailability(ctx)
		fmt.Println("ID\tNAME\tCOMMAND\tAVAILABILITY\tCAPABILITIES")
		for _, profile := range profiles {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\n",
				profile.ID,
				profile.DisplayName,
				profile.Command,
				profile.Availability,
				strings.Join(profile.Capabilities, ","),
			)
		}
		return nil
	}

	switch args[0] {
	case "detect":
		addMissing := false
		pruneMissing := false
		for _, flagArg := range args[1:] {
			switch flagArg {
			case "--add", "--sync":
				addMissing = true
			case "--prune":
				pruneMissing = true
			default:
				return fmt.Errorf("unknown flag for agent detect: %s (use --add, --prune)", flagArg)
			}
		}
		report, err := agents.DetectAndSync(ctx, registry, addMissing, pruneMissing)
		if err != nil {
			return err
		}
		fmt.Println("ID\tNAME\tPATH\tAVAILABILITY\tREGISTERED")
		for _, d := range report.Detected {
			fmt.Printf("%s\t%s\t%s\t%s\t%t\n", d.ID, d.DisplayName, d.Path, d.Available, d.Registered)
		}
		if len(report.Added) > 0 {
			fmt.Printf("added: %s\n", strings.Join(report.Added, ", "))
		}
		if len(report.Pruned) > 0 {
			fmt.Printf("pruned: %s\n", strings.Join(report.Pruned, ", "))
		}
		return nil

	case "add":
		if len(args) < 4 {
			return fmt.Errorf("usage: tagit agent add <id> <display_name> <path> [--arg <arg>] [--alias <alias>] [--pty] [--mcp] [--json]")
		}
		profile := domain.AgentProfile{
			ID:                 args[1],
			DisplayName:        args[2],
			Command:            args[3],
			Availability:       domain.AgentAvailabilityPlanned,
			SupportsMCP:        false,
			SupportsJSONOutput: false,
		}
		for i := 4; i < len(args); i++ {
			switch args[i] {
			case "--arg":
				i++
				if i >= len(args) {
					return fmt.Errorf("--arg requires a value")
				}
				profile.Args = append(profile.Args, args[i])
			case "--alias":
				i++
				if i >= len(args) {
					return fmt.Errorf("--alias requires a value")
				}
				profile.Aliases = strings.Split(args[i], ",")
			case "--pty":
				profile.UsePTY = true
			case "--mcp":
				profile.SupportsMCP = true
			case "--json":
				profile.SupportsJSONOutput = true
			default:
				return fmt.Errorf("unknown argument %q", args[i])
			}
		}
		if err := registry.AddUserProfile(profile); err != nil {
			return err
		}
		fmt.Printf("agent %s added to %s\n", profile.ID, registry.UserConfigPath())
		return nil

	case "remove":
		if len(args) < 2 {
			return fmt.Errorf("usage: tagit agent remove <id>")
		}
		if err := registry.RemoveUserProfile(args[1]); err != nil {
			return err
		}
		fmt.Printf("agent %s removed from %s\n", args[1], registry.UserConfigPath())
		return nil

	case "inspect":
		if len(args) < 2 {
			return fmt.Errorf("usage: tagit agent inspect <id>")
		}
		profile, ok := registry.Get(args[1])
		if !ok {
			return fmt.Errorf("agent %s not found", args[1])
		}
		payload := map[string]any{
			"profile":     profile,
			"config_path": registry.UserConfigPath(),
			"builtin":     registry.IsBuiltin(profile.ID),
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}

	return fmt.Errorf("unknown agent subcommand %q", args[0])
}
